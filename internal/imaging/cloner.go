package imaging

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// cloner ist ein Klonvorgang. Mehrere Leser und Schreiber arbeiten gleichzeitig; dazwischen gibt eine
// einzige Schleife (copy) die Blöcke streng der Reihe nach in die Prüfsumme und an die Schreiber. Nur sie
// verändert die Felder unter „Ablauf“.
type cloner struct {
	src, dst  disk.Device
	o         Options
	bs, size  int64
	tableLast bool // Block 0 (Partitionstabelle) erst ganz am Ende schreiben
	res       *Result
	hash      hash.Hash
	state     *cloneState // unveränderlicher Teil des Fortsetzungsstands
	bad       badList
	oldErrs   int64
	zeroSum   [sha256.Size]byte // Prüfsumme eines Blocks aus Nullen
	total     string            // Prüfsumme der Quelle, zum Vergleich mit dem Ziel
	start     int64             // Offset, ab dem kopiert wird (> 0 beim Fortsetzen)

	readers, writers int
	free             chan []byte // Puffer
	reads            chan cloneBlock
	writes, done     chan cloneBlock
	quit             chan struct{} // geschlossen: Leser hören auf
	wg               sync.WaitGroup

	// Ablauf
	blocks   int64 // Anzahl
	next     int64 // nächster Block für Prüfsumme und Schreiber
	pending  map[int64]cloneBlock
	inFlight int
	written  map[int64]bool
	durable  int64         // alle Blöcke davor sind geschrieben
	first    []byte        // Block 0, wenn tableLast
	stands   []*cloneState // Kandidaten für den Fortsetzungsstand, aufsteigend nach Offset
	lastCand int64
	lastNote time.Time
	err      error
}

type cloneBlock struct {
	idx  int64
	b    []byte
	skip bool              // im Dateisystem unbelegt, nicht gelesen
	sum  [sha256.Size]byte // nur mit BlockSums
	err  error
}

// Clone kopiert src → dst (Gerät oder Image-Datei, roh).
func Clone(src, dst disk.Device, o Options) (*Result, error) {
	c, err := newCloner(src, dst, o)
	if err != nil {
		return nil, err
	}
	t0 := time.Now()
	c.resume()
	if c.tableLast && c.start == 0 {
		// alte Partitionstabelle des Ziels sofort entfernen: Das System soll während des Kopierens
		// keine Partitionen auf dem Ziel sehen (Windows bindet sonst neue Volumes ein und sperrt sie)
		if err := writeBlock(dst, disk.AlignedBuf(tableArea), 0); err != nil {
			return nil, fmt.Errorf("Schreibfehler am Anfang des Ziels: %v", err)
		}
	}
	if err := c.copy(); err != nil {
		return nil, err // der letzte gesicherte Stand bleibt in der Statusdatei für die Fortsetzung
	}
	if err := c.finish(); err != nil {
		return nil, err
	}
	if o.Verify {
		if err := c.verify(); err != nil {
			return c.res, err
		}
	}
	c.res.Elapsed = time.Since(t0)
	return c.res, nil
}

func newCloner(src, dst disk.Device, o Options) (*cloner, error) {
	if o.BlockSize <= 0 {
		o.BlockSize = defaultCloneBlock
	}
	size := src.Size()
	if o.Size > 0 && o.Size < size {
		size = o.Size
	}
	if dst.IsFile() {
		if err := disk.Grow(dst, size); err != nil {
			return nil, err
		}
	} else if dst.Size() < size {
		return nil, fmt.Errorf("Ziel %s (%s) ist kleiner als die Quelle (%s) – mit --size begrenzen oder größeres Ziel wählen",
			dst.Path(), ui.SI(dst.Size()), ui.SI(size))
	}
	bs := int64(o.BlockSize)
	c := &cloner{src: src, dst: dst, o: o, bs: bs, size: size, res: &Result{}, hash: sha256.New(),
		tableLast: o.TableLast && !dst.IsFile() && size > bs,
		blocks:    (size + bs - 1) / bs, pending: map[int64]cloneBlock{}, written: map[int64]bool{}}
	if o.Log != nil && o.SkipErrors {
		c.bad.note = func() {
			o.Log(ui.T("Die Quelle hat defekte Stellen. Geht es um wichtige Daten, ist „Defektes Laufwerk sichern“ (fpt rescue) besser: Das liest zuerst alles Gesunde und schont das Laufwerk."))
		}
	}
	c.state = &cloneState{Version: 1, SrcID: o.SrcID, DstID: o.DstID, Size: size, BlockSize: o.BlockSize, UnusedSum: unusedSum(o.Unused), TableLast: c.tableLast, BlockSums: o.BlockSums}
	return c, nil
}

// ---------- Fortsetzen ----------

// resume übernimmt den Stand eines abgebrochenen Laufs, wenn er genau zu diesem Auftrag gehört.
func (c *cloner) resume() {
	if c.o.StateFile == "" {
		return
	}
	old, st := loadCloneState(c.o.StateFile, c.o.StateKey), c.state
	if old == nil || old.SrcID != st.SrcID || old.DstID != st.DstID || old.Size != st.Size || old.BlockSize != st.BlockSize ||
		old.UnusedSum != st.UnusedSum || old.TableLast != st.TableLast ||
		old.Offset <= 0 || old.Offset >= c.size || old.Offset%c.bs != 0 {
		return
	}
	if u, ok := c.hash.(encoding.BinaryUnmarshaler); !ok || u.UnmarshalBinary(old.Hash) != nil {
		c.hash = sha256.New()
		return
	}
	c.start, c.res.Skipped, st.FirstSum = old.Offset, old.Skipped, old.FirstSum
	c.o.BlockSums, st.BlockSums = old.BlockSums, old.BlockSums // weiter, wie begonnen (Stände bis 2.15.0: eine Prüfsumme über alles)
	c.bad.rs, c.oldErrs = old.Bad, 0
	if len(old.Bad) == 0 {
		c.oldErrs = old.ReadErrors // Stand einer älteren Version: nur die Anzahl ist bekannt
	}
	if c.o.Log != nil {
		c.o.Log(fmt.Sprintf(ui.T("Setze den abgebrochenen Klonvorgang bei %s fort (%.0f %%)."), ui.SI(c.start), float64(c.start)*100/float64(c.size)))
	}
	if c.o.Progress != nil {
		c.o.Progress.Resume(c.start)
	}
}

// noteState merkt sich den Stand vor dem Block bei off, bevor dieser in die Prüfsumme eingeht.
func (c *cloner) noteState(off int64) {
	if c.o.StateFile == "" || off-c.lastCand < CheckpointEvery && (off == c.lastCand || time.Since(c.lastNote) < CheckpointTime) {
		return
	}
	c.note(off)
}

func (c *cloner) note(off int64) {
	c.lastNote = time.Now()
	m, ok := c.hash.(encoding.BinaryMarshaler)
	if !ok {
		return
	}
	if hb, err := m.MarshalBinary(); err == nil {
		s := *c.state
		s.Offset, s.Hash, s.Skipped = off, hb, c.res.Skipped
		c.stands, c.lastCand = append(c.stands, &s), off
	}
}

// saveState sichert den neuesten Kandidaten, bis zu dem alles geschrieben ist. Liest die
// Quelle schneller als das Ziel schreibt, liegen mehrere Kandidaten an – gesichert wird der
// späteste erreichte, ältere entfallen.
func (c *cloner) saveState() {
	n := 0
	for n < len(c.stands) && c.stands[n].Offset <= c.durable*c.bs {
		n++
	}
	if n == 0 {
		return
	}
	s := c.stands[n-1]
	c.stands = c.stands[n:]
	if c.dst.Sync() == nil {
		s.Bad = c.bad.ranges(s.Offset)
		s.ReadErrors = c.errCount(s.Bad)
		_ = saveCloneState(c.o.StateFile, s, c.o.StateKey)
	}
}

// ---------- Kopieren ----------

func (c *cloner) blockLen(i int64) int64 {
	if rest := c.size - i*c.bs; rest < c.bs {
		return rest
	}
	return c.bs
}

func (c *cloner) startWorkers() {
	c.readers, c.writers = cloneWorkers(c.o)
	nbuf := c.readers + c.writers + 2
	c.free = make(chan []byte, nbuf)
	for i := 0; i < nbuf; i++ {
		c.free <- disk.AlignedBuf(int(c.bs))
	}
	c.reads, c.writes, c.done = make(chan cloneBlock, nbuf), make(chan cloneBlock, nbuf), make(chan cloneBlock, nbuf)
	c.quit = make(chan struct{})
	numbers := make(chan int64)
	go func(i int64) { // Blocknummern streng der Reihe nach
		defer close(numbers)
		for ; i < c.blocks; i++ {
			select {
			case numbers <- i:
			case <-c.quit:
				return
			}
		}
	}(c.next)
	for r := 0; r < c.readers; r++ {
		c.wg.Add(1)
		go c.reader(numbers)
	}
	for w := 0; w < c.writers; w++ {
		go func() {
			for b := range c.writes {
				b.err = writeBlock(c.dst, b.b, b.idx*c.bs)
				c.done <- b
			}
		}()
	}
}

func (c *cloner) reader(numbers <-chan int64) {
	defer c.wg.Done()
	for {
		var buf []byte
		select { // erst Puffer, dann Nummer: der nächste fällige Block hat immer einen Puffer
		case buf = <-c.free:
		case <-c.quit:
			return
		}
		i, ok := <-numbers
		if !ok {
			c.free <- buf
			return
		}
		b := cloneBlock{idx: i, b: buf[:c.blockLen(i)]}
		c.fill(&b)
		select {
		case c.reads <- b:
		case <-c.quit:
			return
		}
	}
}

// fill liest einen Block und bildet seine Prüfsumme; freier Platz zählt als Nullen.
func (c *cloner) fill(b *cloneBlock) {
	off := b.idx * c.bs
	if covered(c.o.Unused, off, int64(len(b.b))) {
		b.skip = true
		if c.o.BlockSums && !c.o.ZeroFill && int64(len(b.b)) == c.bs {
			b.sum = c.zeroSum // die Nullen selbst braucht niemand: Der Block wird nicht geschrieben
			return
		}
		clearBytes(b.b)
	} else {
		b.err = c.blockReader().read(b.b, off)
	}
	if c.o.BlockSums {
		b.sum = sha256.Sum256(b.b)
	}
}

func (c *cloner) blockReader() *blockReader {
	return &blockReader{src: c.src, skip: c.o.SkipErrors, unused: c.o.Unused, stop: c.o.Stop, bad: &c.bad}
}

// errCount zählt unlesbare Sektoren.
func (c *cloner) errCount(bad [][2]int64) int64 {
	return c.oldErrs + rangeBytes(bad)/int64(c.src.SectorSize())
}

func (c *cloner) release(b []byte) { c.free <- b[:cap(b)] }

func (c *cloner) fail(err error) {
	if c.err == nil {
		c.err = err
		close(c.quit)
	}
}

// copy kopiert alle Blöcke ab start. Bei einem Fehler wartet es noch auf laufende Schreibaufträge.
func (c *cloner) copy() error {
	c.next = c.start / c.bs
	if c.o.BlockSums {
		c.zeroSum = sha256.Sum256(make([]byte, c.bs))
	}
	c.durable, c.lastCand, c.lastNote = c.next, c.start, time.Now()
	c.startWorkers()
	tick := time.NewTicker(200 * time.Millisecond) // damit „Stopp“ auch bei hängendem Laufwerk ankommt
	defer tick.Stop()
	for c.inFlight > 0 || c.err == nil && c.next < c.blocks {
		if stopped(c.o.Stop) {
			c.fail(ErrStopped)
		}
		select {
		case b := <-c.reads:
			if c.err != nil {
				c.release(b.b)
				continue
			}
			c.pending[b.idx] = b
			c.passOn()
			c.saveState()
		case b := <-c.done:
			c.inFlight--
			c.release(b.b)
			if b.err != nil {
				c.fail(fmt.Errorf("Schreibfehler bei %d: %v", b.idx*c.bs, b.err))
				continue
			}
			c.markWritten(b.idx)
			c.saveState()
		case <-tick.C:
		}
	}
	close(c.writes)
	if c.err == nil {
		close(c.quit)
	}
	c.wg.Wait()
	if off := c.next * c.bs; c.err != nil && c.o.StateFile != "" && c.durable == c.next && off > c.start && off < c.size {
		c.stands = nil
		c.note(off) // auch beim Abbruch: Alles bis hierher muss niemand noch einmal kopieren
		c.saveState()
	}
	return c.err
}

// passOn gibt alle fälligen Blöcke in Reihenfolge in die Prüfsumme und an die Schreiber.
func (c *cloner) passOn() {
	for {
		b, ok := c.pending[c.next]
		if !ok {
			return
		}
		delete(c.pending, c.next)
		off := b.idx * c.bs
		if b.err != nil {
			c.release(b.b)
			if deviceGone(b.err) {
				c.fail(lostErr(off, b.err))
			} else if b.err == ErrStopped {
				c.fail(ErrStopped)
			} else {
				off, b.err = readErrorAt(b.err, off)
				c.fail(fmt.Errorf("Lesefehler bei %d: %v (Tipp: „Lesefehler überspringen“ bzw. --skip-errors, für defekte Laufwerke besser „fpt rescue“)", off, b.err))
			}
			return
		}
		c.noteState(off)
		if c.o.BlockSums {
			c.hash.Write(b.sum[:])
		} else {
			c.hash.Write(b.b)
		}
		c.next++
		if c.mustWrite(b) {
			c.inFlight++
			c.writes <- b
		} else {
			c.release(b.b)
			c.markWritten(b.idx)
		}
	}
}

// mustWrite: Muss der Block jetzt geschrieben werden? Nein bei unbelegten Bereichen, Nullen in dünn
// belegten Images und der Partitionstabelle, die zuletzt kommt.
func (c *cloner) mustWrite(b cloneBlock) bool {
	switch {
	case b.skip:
		c.res.Skipped += int64(len(b.b))
		return c.o.ZeroFill
	case c.o.Sparse && c.dst.IsFile() && isZero(b.b):
		return false
	case c.tableLast && b.idx == 0:
		c.first = append(disk.AlignedBuf(len(b.b))[:0], b.b...)
		s := sha256.Sum256(c.first)
		c.state.FirstSum = hex.EncodeToString(s[:])
		return false
	}
	return true
}

func (c *cloner) markWritten(i int64) {
	c.written[i] = true
	for c.written[c.durable] {
		delete(c.written, c.durable)
		c.durable++
	}
	if c.o.Progress != nil { // erst was wirklich geschrieben ist, zählt
		done := c.durable * c.bs
		if done > c.size {
			done = c.size
		}
		c.o.Progress.Set(done)
	}
}

// ---------- Abschluss ----------

func (c *cloner) finish() error {
	if c.tableLast {
		if err := c.writeTable(); err != nil {
			return err
		}
	}
	if err := c.dst.Sync(); err != nil {
		return err
	}
	if c.o.StateFile != "" {
		_ = os.Remove(c.o.StateFile)
	}
	if c.o.Progress != nil {
		c.o.Progress.Finish()
	}
	c.res.Bad = c.bad.ranges(c.size)
	c.res.ReadErrors = c.errCount(c.res.Bad)
	c.res.Bytes = c.size
	c.total = hex.EncodeToString(c.hash.Sum(nil))
	if !c.o.BlockSums {
		c.res.SHA256 = c.total
	}
	return nil
}

// writeTable schreibt den Anfang mit der Partitionstabelle. Nach dem Fortsetzen wird er neu gelesen und
// muss noch derselbe sein.
func (c *cloner) writeTable() error {
	if c.first == nil && c.start > 0 {
		b := disk.AlignedBuf(int(c.blockLen(0)))
		if err := c.blockReader().read(b, 0); err != nil {
			return fmt.Errorf("Lesefehler bei 0: %v", err)
		}
		if s := sha256.Sum256(b); c.state.FirstSum != "" && hex.EncodeToString(s[:]) != c.state.FirstSum {
			return fmt.Errorf("Der Anfang der Quelle hat sich seit dem abgebrochenen Lauf verändert – bitte neu klonen (--resume=false)")
		}
		c.first = b
	}
	if c.first != nil {
		if err := writeBlock(c.dst, c.first, 0); err != nil {
			return fmt.Errorf("Schreibfehler bei 0: %v", err)
		}
	}
	return nil
}

// verify liest das Ziel zurück und vergleicht die Prüfsumme.
func (c *cloner) verify() error {
	if err := disk.FlushCache(c.dst); err != nil {
		return fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
	}
	if c.o.Progress != nil {
		c.o.Progress.Reset("Verifikation", c.size)
	}
	sum := hashDeviceN
	if c.o.BlockSums {
		sum = blockSumsN
	}
	vh, err := sum(c.dst, c.size, int(c.bs), c.readers, c.o.Progress, c.o.Unused, c.o.Stop)
	if err != nil {
		return fmt.Errorf("Verifikation: %v", err)
	}
	if !c.o.BlockSums {
		c.res.VerifyHash = vh
	}
	c.res.Verified = vh == c.total
	if !c.res.Verified {
		return fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN: Quelle %s ≠ Ziel %s", c.total, vh)
	}
	return nil
}
