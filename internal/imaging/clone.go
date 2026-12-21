package imaging

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Klonen: mehrere Lese- und Schreibaufträge gleichzeitig (SSD/NVMe brauchen Warteschlangentiefe), große
// Blöcke, Prüfsumme streng in Reihenfolge. Vorübergehende Fehler (USB-Aussetzer) werden wiederholt; der
// erste Block mit der Partitionstabelle wird zuletzt geschrieben, damit das Betriebssystem während des
// Kopierens keine halbfertigen Partitionen einbindet; ein abgebrochener Lauf lässt sich fortsetzen.

const (
	defaultCloneBlock = 8 << 20
	tableArea         = 1 << 20 // MBR/GPT liegen im ersten MiB
)

var checkpointEvery int64 = 1 << 30 // Fortsetzungsstand höchstens alle 1 GiB

// ErrStopped: vom Benutzer abgebrochen.
var ErrStopped = errors.New("abgebrochen")

// cloneState ist der Fortsetzungsstand eines Klonvorgangs.
type cloneState struct {
	Version    int    `json:"version"`
	SrcID      string `json:"src"`
	DstID      string `json:"dst"`
	Size       int64  `json:"size"`
	BlockSize  int    `json:"block_size"`
	UnusedSum  string `json:"unused"`
	TableLast  bool   `json:"table_last"`
	Offset     int64  `json:"offset"` // bis hierhin geschrieben, gesichert und gehasht
	Hash       []byte `json:"hash"`   // Zwischenstand SHA-256 bei Offset
	FirstSum   string `json:"first,omitempty"`
	ReadErrors int64  `json:"read_errors"`
	Skipped    int64  `json:"skipped"`
	Updated    string `json:"updated"`
	MAC        string `json:"mac,omitempty"`
}

func (st *cloneState) mac(key []byte) string {
	c := *st
	c.MAC = ""
	b, _ := json.Marshal(&c)
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

func saveCloneState(path string, st *cloneState, key []byte) error {
	st.Updated = time.Now().UTC().Format(time.RFC3339)
	st.MAC = ""
	if len(key) > 0 {
		st.MAC = st.mac(key)
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadCloneState(path string, key []byte) *cloneState {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var st cloneState
	if json.Unmarshal(b, &st) != nil || st.Version != 1 {
		return nil
	}
	if len(key) > 0 && !hmac.Equal([]byte(st.MAC), []byte(st.mac(key))) {
		return nil
	}
	return &st
}

func unusedSum(rs [][2]int64) string {
	h := sha256.New()
	for _, r := range rs {
		fmt.Fprintf(h, "%d+%d;", r[0], r[1])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// deviceGone: Fehler, nach denen Wiederholen nichts bringt (Laufwerk abgesteckt, Gerät verschwunden).
func deviceGone(err error) bool {
	var en syscall.Errno
	if errors.As(err, &en) && (en == syscall.ENODEV || en == syscall.ENXIO) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no such device") || strings.Contains(s, "device not configured") ||
		strings.Contains(s, "file already closed") || strings.Contains(s, "device does not exist") || strings.Contains(s, "device is not connected")
}

var retryDelay = 500 * time.Millisecond

// readBlock liest einen Block. Fehler werden (USB-Aussetzer) wiederholt; bleibt es dabei und ist
// skip erlaubt, wird sektorweise gelesen und Unlesbares mit Nullen gefüllt.
func readBlock(src disk.Device, b []byte, off int64, skip bool, errs *int64) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * retryDelay)
		}
		if err = disk.ReadFull(src, b, off); err == nil || deviceGone(err) {
			break
		}
	}
	if err == nil || !skip || deviceGone(err) {
		return err
	}
	ss := src.SectorSize()
	for s := 0; s < len(b); s += ss {
		e := s + ss
		if e > len(b) {
			e = len(b)
		}
		if disk.ReadFull(src, b[s:e], off+int64(s)) != nil {
			for i := s; i < e; i++ {
				b[i] = 0
			}
			*errs++
		}
	}
	return nil
}

// writeBlock schreibt mit Wiederholung bei vorübergehenden Fehlern.
func writeBlock(dst disk.Device, b []byte, off int64) error {
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * 2 * retryDelay)
		}
		if _, err = dst.WriteAt(b, off); err == nil || deviceGone(err) {
			return err
		}
	}
	return err
}

func cloneWorkers(o Options) (r, w int) {
	switch {
	case o.Workers > 0:
		return o.Workers, o.Workers
	case o.Rotational:
		return 2, 2
	}
	return 4, 4
}

// Clone kopiert src → dst (Gerät oder Image-Datei, roh).
func Clone(src, dst disk.Device, o Options) (*Result, error) {
	bs := o.BlockSize
	if bs <= 0 {
		bs = defaultCloneBlock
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
	tableLast := o.TableLast && !dst.IsFile() && size > int64(bs)
	t0 := time.Now()
	res := &Result{}
	h := sha256.New()
	var errs int64
	start := int64(0)

	// ---- Fortsetzen ----
	st := &cloneState{Version: 1, SrcID: o.SrcID, DstID: o.DstID, Size: size, BlockSize: bs, UnusedSum: unusedSum(o.Unused), TableLast: tableLast}
	if o.StateFile != "" {
		if old := loadCloneState(o.StateFile, o.StateKey); old != nil && old.SrcID == st.SrcID && old.DstID == st.DstID &&
			old.Size == st.Size && old.BlockSize == bs && old.UnusedSum == st.UnusedSum && old.TableLast == tableLast &&
			old.Offset > 0 && old.Offset < size && old.Offset%int64(bs) == 0 {
			if u, ok := h.(encoding.BinaryUnmarshaler); ok && u.UnmarshalBinary(old.Hash) == nil {
				start, errs, res.Skipped = old.Offset, old.ReadErrors, old.Skipped
				st.FirstSum = old.FirstSum
				if o.Log != nil {
					o.Log(fmt.Sprintf(ui.T("Setze den abgebrochenen Klonvorgang bei %s fort (%.0f %%)."), ui.SI(start), float64(start)*100/float64(size)))
				}
			} else {
				h = sha256.New()
			}
		}
	}
	if tableLast && start == 0 {
		// alte Partitionstabelle des Ziels sofort entfernen: Das System soll während des Kopierens
		// keine Partitionen auf dem Ziel sehen (Windows bindet sonst neue Volumes ein und sperrt sie)
		if err := writeBlock(dst, disk.AlignedBuf(tableArea), 0); err != nil {
			return nil, fmt.Errorf("Schreibfehler am Anfang des Ziels: %v", err)
		}
	}
	if o.Progress != nil && start > 0 {
		o.Progress.Resume(start)
	}

	nr, nw := cloneWorkers(o)
	nbuf := nr + nw + 2
	free := make(chan []byte, nbuf)
	for i := 0; i < nbuf; i++ {
		free <- disk.AlignedBuf(bs)
	}
	type rblk struct {
		idx  int64
		b    []byte
		err  error
		skip bool
	}
	type wjob struct {
		idx int64
		b   []byte
	}
	type wdone struct {
		idx int64
		b   []byte
		err error
	}
	quit := make(chan struct{})
	idxCh := make(chan int64)
	readCh := make(chan rblk, nbuf)
	writeCh := make(chan wjob, nbuf)
	doneCh := make(chan wdone, nbuf)
	nblocks := (size + int64(bs) - 1) / int64(bs)
	first := start / int64(bs)
	go func() { // Blocknummern streng der Reihe nach
		defer close(idxCh)
		for i := first; i < nblocks; i++ {
			select {
			case idxCh <- i:
			case <-quit:
				return
			}
		}
	}()
	blockLen := func(i int64) int64 {
		off := i * int64(bs)
		if size-off < int64(bs) {
			return size - off
		}
		return int64(bs)
	}
	var rerr atomic.Int64 // Lesefehler (Sektoren) aller Leser
	readersDone := make(chan struct{}, nr)
	for r := 0; r < nr; r++ {
		go func() {
			defer func() { readersDone <- struct{}{} }()
			for {
				var b []byte
				select { // erst Puffer, dann Nummer: der nächste fällige Block hat immer einen Puffer
				case b = <-free:
				case <-quit:
					return
				}
				i, ok := <-idxCh
				if !ok {
					free <- b
					return
				}
				off, n := i*int64(bs), blockLen(i)
				b = b[:n]
				var k rblk
				if covered(o.Unused, off, n) {
					for j := range b {
						b[j] = 0
					}
					k = rblk{idx: i, b: b, skip: true}
				} else {
					var e int64
					err := readBlock(src, b, off, o.SkipErrors, &e)
					rerr.Add(e)
					k = rblk{idx: i, b: b, err: err}
				}
				select {
				case readCh <- k:
				case <-quit:
					return
				}
			}
		}()
	}
	for w := 0; w < nw; w++ {
		go func() {
			for j := range writeCh {
				err := writeBlock(dst, j.b, j.idx*int64(bs))
				doneCh <- wdone{idx: j.idx, b: j.b, err: err}
			}
		}()
	}

	var (
		pending  = map[int64]rblk{}
		next     = first
		inFlight = 0
		written  = map[int64]bool{}
		durable  = first       // alle Blöcke < durable sind geschrieben
		firstBlk []byte        // Block 0 (Partitionstabelle) – wird zuletzt geschrieben
		cps      []*cloneState // Kandidaten für den Fortsetzungsstand, aufsteigend nach Offset
		lastCP   = start
		firstErr error
	)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
			close(quit)
		}
	}
	// checkpoint sichert den neuesten Kandidaten, bis zu dem alles geschrieben ist. Liest die
	// Quelle schneller als das Ziel schreibt, liegen mehrere Kandidaten an – gesichert wird der
	// späteste erreichte, ältere entfallen.
	checkpoint := func() {
		if o.StateFile == "" {
			return
		}
		i := -1
		for j, c := range cps {
			if c.Offset <= durable*int64(bs) {
				i = j
			}
		}
		if i < 0 {
			return
		}
		cp := cps[i]
		cps = cps[i+1:]
		if dst.Sync() == nil {
			cp.ReadErrors = errs + rerr.Load()
			_ = saveCloneState(o.StateFile, cp, o.StateKey)
		}
	}
	for next < nblocks || inFlight > 0 {
		if firstErr != nil && inFlight == 0 {
			break
		}
		if stopped(o.Stop) {
			fail(ErrStopped)
		}
		select {
		case k := <-readCh:
			if firstErr != nil {
				free <- k.b[:cap(k.b)]
				continue
			}
			pending[k.idx] = k
		case d := <-doneCh:
			inFlight--
			free <- d.b[:cap(d.b)]
			if d.err != nil {
				fail(fmt.Errorf("Schreibfehler bei %d: %v", d.idx*int64(bs), d.err))
				continue
			}
			written[d.idx] = true
			for written[durable] {
				delete(written, durable)
				durable++
			}
			checkpoint()
			continue
		case <-tick.C:
			continue
		}
		// in Reihenfolge hashen und an die Schreiber geben
		for firstErr == nil {
			k, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			off := k.idx * int64(bs)
			if k.err != nil {
				free <- k.b[:cap(k.b)]
				if deviceGone(k.err) {
					fail(fmt.Errorf("Quelle nicht mehr erreichbar bei %d: %v (abgesteckt? USB-Kabel/Strom prüfen)", off, k.err))
				} else {
					fail(fmt.Errorf("Lesefehler bei %d: %v (Tipp: „Lesefehler überspringen“ bzw. --skip-errors, für defekte Laufwerke besser „fpt rescue“)", off, k.err))
				}
				break
			}
			// Zwischenstand für die Fortsetzung, bevor dieser Block in die Prüfsumme eingeht
			if o.StateFile != "" && off-lastCP >= checkpointEvery {
				if m, ok := h.(encoding.BinaryMarshaler); ok {
					if hb, err := m.MarshalBinary(); err == nil {
						c := *st
						c.Offset, c.Hash, c.Skipped = off, hb, res.Skipped
						cps, lastCP = append(cps, &c), off
					}
				}
			}
			h.Write(k.b)
			res.Bytes = off + int64(len(k.b))
			if o.Progress != nil {
				o.Progress.Set(res.Bytes)
			}
			write := true
			switch {
			case k.skip && !o.ZeroFill:
				res.Skipped += int64(len(k.b))
				write = false
			case k.skip:
				res.Skipped += int64(len(k.b))
			case o.Sparse && dst.IsFile() && isZero(k.b):
				write = false
			case tableLast && k.idx == 0:
				firstBlk = append(disk.AlignedBuf(len(k.b))[:0], k.b...)
				s := sha256.Sum256(firstBlk)
				st.FirstSum = hex.EncodeToString(s[:])
				write = false
			}
			next++
			if write {
				inFlight++
				writeCh <- wjob{idx: k.idx, b: k.b}
			} else {
				free <- k.b[:cap(k.b)]
				written[k.idx] = true
				for written[durable] {
					delete(written, durable)
					durable++
				}
			}
		}
		checkpoint()
	}
	close(writeCh)
	if firstErr == nil {
		close(quit)
	}
	for r := 0; r < nr; r++ {
		<-readersDone
	}
	errs += rerr.Load()
	if firstErr != nil {
		return nil, firstErr // der letzte gesicherte Stand bleibt in der Statusdatei für die Fortsetzung
	}
	// Partitionstabelle zuletzt
	if tableLast {
		if firstBlk == nil && start > 0 {
			b := disk.AlignedBuf(int(blockLen(0)))
			if err := readBlock(src, b, 0, o.SkipErrors, &errs); err != nil {
				return nil, fmt.Errorf("Lesefehler bei 0: %v", err)
			}
			if s := sha256.Sum256(b); st.FirstSum != "" && hex.EncodeToString(s[:]) != st.FirstSum {
				return nil, fmt.Errorf("Der Anfang der Quelle hat sich seit dem abgebrochenen Lauf verändert – bitte neu klonen (--resume=false)")
			}
			firstBlk = b
		}
		if firstBlk != nil {
			if err := writeBlock(dst, firstBlk, 0); err != nil {
				return nil, fmt.Errorf("Schreibfehler bei 0: %v", err)
			}
		}
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if o.StateFile != "" {
		_ = os.Remove(o.StateFile)
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.ReadErrors = errs
	res.Bytes = size
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	if o.Verify {
		if err := disk.FlushCache(dst); err != nil {
			return res, fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
		}
		if o.Progress != nil {
			o.Progress.Reset("Verifikation", size)
		}
		vh, err := hashDeviceN(dst, size, bs, nr, o.Progress, o.Unused, o.Stop)
		if err != nil {
			return res, fmt.Errorf("Verifikation: %v", err)
		}
		res.VerifyHash = vh
		res.Verified = vh == res.SHA256
		if !res.Verified {
			return res, fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN: Quelle %s ≠ Ziel %s", res.SHA256, vh)
		}
	}
	res.Elapsed = time.Since(t0)
	return res, nil
}

// HashDevice berechnet SHA-256 über die ersten size Bytes.
func HashDevice(d disk.Device, size int64, bs int, p *ui.Progress) (string, error) {
	return hashDeviceN(d, size, bs, 4, p, nil, nil)
}

// hashDeviceN liest mit mehreren gleichzeitigen Aufträgen und hasht streng in Reihenfolge; Blöcke ganz
// in freien Bereichen zählen als Nullen. Lesefehler werden wie beim Klonen wiederholt.
func hashDeviceN(d disk.Device, size int64, bs, workers int, p *ui.Progress, unused [][2]int64, stop *int32) (string, error) {
	if bs <= 0 {
		bs = defaultCloneBlock
	}
	if workers < 1 {
		workers = 1
	}
	type blk struct {
		idx int64
		b   []byte
		err error
	}
	nbuf := workers + 2
	free := make(chan []byte, nbuf)
	for i := 0; i < nbuf; i++ {
		free <- disk.AlignedBuf(bs)
	}
	quit := make(chan struct{})
	defer close(quit)
	idxCh := make(chan int64)
	out := make(chan blk, nbuf)
	nblocks := (size + int64(bs) - 1) / int64(bs)
	go func() {
		defer close(idxCh)
		for i := int64(0); i < nblocks; i++ {
			select {
			case idxCh <- i:
			case <-quit:
				return
			}
		}
	}()
	for w := 0; w < workers; w++ {
		go func() {
			for {
				var b []byte
				select {
				case b = <-free:
				case <-quit:
					return
				}
				i, ok := <-idxCh
				if !ok {
					return
				}
				off := i * int64(bs)
				n := int64(bs)
				if size-off < n {
					n = size - off
				}
				b = b[:n]
				var err error
				if covered(unused, off, n) {
					for j := range b {
						b[j] = 0
					}
				} else {
					var e int64
					err = readBlock(d, b, off, false, &e)
				}
				select {
				case out <- blk{idx: i, b: b, err: err}:
				case <-quit:
					return
				}
			}
		}()
	}
	var h hash.Hash = sha256.New()
	pending := map[int64]blk{}
	var next int64
	for next < nblocks {
		if stopped(stop) {
			return "", ErrStopped
		}
		k := <-out
		if k.err != nil {
			return "", k.err
		}
		pending[k.idx] = k
		for {
			x, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			h.Write(x.b)
			next++
			if p != nil {
				p.Set(next*int64(bs) - int64(bs) + int64(len(x.b)))
			}
			free <- x.b[:cap(x.b)]
		}
	}
	if p != nil {
		p.Finish()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
