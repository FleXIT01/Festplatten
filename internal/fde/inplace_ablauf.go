package fde

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Der eigentliche Ablauf in vier Phasen. Welche Reihenfolge warum gilt, steht in docs/AUFBAU.md.

type ipJob struct {
	d    disk.Device
	base string
	st   *InPlaceState
	opt  InPlaceOptions
	hdr  []extent // neue Schlüsselbereiche; der Laufwerksanfang ist der letzte
	head []byte   // Klartext der ersten ipHead Bytes des Dateisystems
	v    *Volume
	mac  []byte
	sums *os.File
}

func (j *ipJob) step(name string) error {
	if j.opt.hook != nil {
		return j.opt.hook(name)
	}
	return nil
}

func (j *ipJob) save() error {
	j.st.Check = j.st.check()
	b, err := json.MarshalIndent(j.st, "", " ")
	if err != nil {
		return err
	}
	f, _, _, _ := ipFiles(j.base)
	if err := j.step("stand"); err != nil {
		return err
	}
	return writeTwice(f, b)
}

func (j *ipJob) open(d disk.Device, pw string) (*Volume, error) {
	switch j.st.Kind {
	case "luks":
		return OpenLUKS(d, 0, []byte(pw))
	case "veracrypt":
		c := j.st.Cipher
		if c == "" {
			c = "AES"
		}
		return OpenVeraCryptOpts(d, 0, []byte(pw), false, VeraCryptOptions{Hash: "sha512", Cipher: c})
	case "bitlocker":
		return OpenBitLocker(d, 0, Credentials{Password: pw})
	}
	return nil, fmt.Errorf("Journal: Verfahren %q unbekannt", j.st.Kind)
}

func (j *ipJob) run(pw string, fresh bool) error {
	_, _, _, fSums := ipFiles(j.base)
	n, ext, err := readHead(j.base)
	if err != nil {
		return err
	}
	j.hdr = ext[:n]
	o := newOverlay(j.d)
	o.ext = ext
	if j.v, err = j.open(o, pw); err != nil {
		return fmt.Errorf("%w (%v)", ErrInPlacePassword, err)
	}
	j.v.size = j.st.VolSize
	j.head = make([]byte, ipHead)
	if err := disk.ReadFull(j.v, j.head, 0); err != nil {
		return err
	}
	j.setMAC()
	if j.sums, err = os.OpenFile(fSums, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return err
	}
	defer j.sums.Close()

	return j.phases([3]func() error{
		func() error {
			if err := j.mark(fresh); err != nil {
				return err
			}
			return j.convert()
		}, func() error { return j.verify(pw) }, func() error { return j.finish(pw) }})
}

// phases führt aus, was vom Stand im Journal weg noch fehlt.
func (j *ipJob) phases(do [3]func() error) error {
	for j.st.Phase <= 3 {
		if j.st.Phase == 2 {
			if id, err := ReadInPlaceMarker(j.d, 0); err != nil {
				return j.lost(err)
			} else if id != j.st.ID {
				return errIPForeign
			}
		}
		if err := do[j.st.Phase-1](); err != nil {
			return err
		}
		j.st.Phase++
		if err := j.save(); err != nil {
			return err
		}
	}
	j.sums.Close()
	RemoveInPlaceJournal(j.base)
	return nil
}

// lost erkennt, ob das ganze Laufwerk weg ist und nicht nur eine Stelle nicht will.
func (j *ipJob) lost(err error) error {
	if errors.Is(err, ErrInPlaceGone) {
		return err
	}
	if _, e := ReadInPlaceMarker(j.d, 0); e != nil {
		return fmt.Errorf("%w (%w)", ErrInPlaceGone, err)
	}
	return err
}

// sign ersetzt den ersten Sektor durch die Kennung. Er kommt zuerst: Fehlt die Kennung, ist sicher noch nichts verändert.
func (j *ipJob) sign(fresh bool, en, de, again string) error {
	id, err := ReadInPlaceMarker(j.d, 0)
	if err != nil {
		return j.lost(err)
	}
	if id == j.st.ID {
		return nil
	}
	if j.st.Done > 0 {
		return errIPForeign
	}
	if !fresh {
		return ErrInPlaceUntouched
	}
	s := disk.AlignedBuf(j.st.Sector)
	copy(s, ipMagic+j.st.ID+"\n\n"+en+" by fpt (Festplatten-Toolkit) was interrupted here. Your files are still there.\n"+
		"DO NOT FORMAT! Continue on the same computer: fpt "+again+"\n\n"+
		de+" mit fpt unterbrochen, die Dateien sind noch da.\nNICHT FORMATIEREN! Am selben Rechner weitermachen.\n")
	return j.write("kennung", []extent{{0, s}})
}

// mark ersetzt den Anfang des Dateisystems durch die Kennung.
func (j *ipJob) mark(fresh bool) error {
	if err := j.sign(fresh, "Encryption", "Verschluesselung", "encrypt DEVICE --resume"); err != nil || j.st.Done > 0 {
		return err
	}
	if _, ext, err := j.loadChunk(); err == nil && ext != nil {
		return nil // das erste Stück war schon unterwegs, der Anfang ist längst ersetzt
	}
	ext := []extent{{int64(j.st.Sector), make([]byte, ipHead-j.st.Sector)}}
	for _, r := range j.st.Prep { // das angepasste Dateisystem
		b := make([]byte, r[1])
		if err := disk.ReadFull(j.v, b, r[0]); err != nil {
			return err
		}
		ext = append(ext, extent{r[0], b})
	}
	return j.write("anfang", ext)
}

// write schreibt und wartet, bis es sicher auf dem Laufwerk steht.
func (j *ipJob) write(what string, ext []extent) error {
	for _, e := range ext {
		if err := j.step(what); err != nil {
			return err
		}
		b := disk.AlignedBuf(len(e.data)) // direkter Zugriff verlangt ausgerichteten Speicher
		copy(b, e.data)
		if err := disk.WriteSectors(j.d, e.off, b); err != nil {
			return j.lost(fmt.Errorf("Schreiben bei Byte %d: %w", e.off, err))
		}
	}
	if err := j.step(what + "-sync"); err != nil {
		return err
	}
	if err := j.d.Sync(); err != nil {
		return j.lost(err)
	}
	return nil
}

func (j *ipJob) at(k int64) (off, n int64) { // von hinten nach vorn
	end := j.st.VolSize - k*j.st.Chunk
	off = end - j.st.Chunk
	if off < 0 {
		off = 0
	}
	return off, end - off
}

func (j *ipJob) loadChunk() (int64, []extent, error) {
	_, _, f, _ := ipFiles(j.base)
	b, err := os.ReadFile(f)
	if err != nil {
		return 0, nil, err
	}
	return decodeExtents(b)
}

func (j *ipJob) sum(plain []byte, off int64) []byte {
	for _, h := range j.v.holes { // gehört BitLocker und liest sich später als Nullen
		a, b := h[0]-off, h[1]-off
		if a < 0 {
			a = 0
		}
		if b > int64(len(plain)) {
			b = int64(len(plain))
		}
		for i := a; i < b; i++ {
			plain[i] = 0
		}
	}
	m := hmac.New(sha256.New, j.mac)
	m.Write(plain)
	return m.Sum(nil)
}

// ipItem ist ein fertig vorbereitetes Stück.
type ipItem struct {
	k            int64
	sum          []byte
	ext, journal []extent // was ans Laufwerk kommt; was vorher ins Journal muss
	bad          []int64
	err          error
}

// ipStage beschreibt eine Umwandlung Stück für Stück.
type ipStage struct {
	name    string
	prepare func(k int64) (ipItem, error)
	pos     func(k int64) int64                               // so viel ist nach Stück k geschafft
	replay  func(k int64, journal []extent) ([]extent, error) // was laut Journal ans Laufwerk gehört
}

func (j *ipJob) prepare(k int64) (it ipItem, err error) {
	off, n := j.at(k)
	p := disk.AlignedBuf(int(n))
	if it.bad, err = j.readSource(p, off); err != nil {
		return it, err
	}
	if off < ipHead {
		copy(p, j.head[off:])
	}
	it.sum = j.sum(p, off)
	it.ext, err = j.v.encryptChunk(newOverlay(j.d), p, off)
	it.journal = it.ext
	return it, err
}

func (j *ipJob) convert() error {
	return j.pump(ipStage{name: "verschlüsseln", prepare: j.prepare, pos: func(k int64) int64 { off, _ := j.at(k); return j.st.VolSize - off },
		replay: func(_ int64, ext []extent) ([]extent, error) { return ext, nil }})
}

// ahead bereitet Stücke im Voraus vor, während das vorige noch geschrieben wird. Das ist gefahrlos: Ein Stück überschreibt
// höchstens seine eigene Quelle, nie die eines späteren. stop beendet und wartet, bis niemand mehr am Laufwerk liest.
func (j *ipJob) ahead(from int64, prepare func(k int64) (ipItem, error)) (items <-chan ipItem, stop func()) {
	out, quit, gone := make(chan ipItem, 1), make(chan struct{}), make(chan struct{})
	total := j.st.Chunks
	go func() {
		defer close(gone)
		for k := from; k < total; k++ {
			select {
			case <-quit:
				return
			default:
			}
			it, err := prepare(k)
			it.k, it.err = k, err
			select {
			case out <- it:
			case <-quit:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return out, func() { close(quit); <-gone }
}

func (j *ipJob) pump(s ipStage) error {
	_, _, fChunk, _ := ipFiles(j.base)
	var cf *os.File
	if j.st.Overlap {
		var err error
		if cf, err = os.OpenFile(fChunk, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
			return err
		}
		defer cf.Close()
	}
	progress := func() {
		if j.opt.Progress == nil {
			return
		}
		n := int64(0)
		if j.st.Done > 0 {
			n = s.pos(j.st.Done - 1)
		}
		j.opt.Progress(s.name, n, j.st.VolSize)
	}
	progress()
	advance := func(k int64) error {
		j.st.Done = k + 1
		if err := j.save(); err != nil {
			return err
		}
		progress()
		return nil
	}
	// Ein vollständig gesichertes Stück, das vielleicht nur halb am Laufwerk steht, zuerst fertig schreiben
	if k, src, err := j.loadChunk(); err == nil && j.st.Overlap && k == j.st.Done && k < j.st.Chunks {
		ext, err := s.replay(k, src)
		if err != nil {
			return err
		}
		if err := j.write("stueck", ext); err != nil {
			return err
		}
		if err := advance(k); err != nil {
			return err
		}
	}
	items, stop := j.ahead(j.st.Done, s.prepare)
	defer stop()
	for j.st.Done < j.st.Chunks {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		it := <-items
		if it.err != nil {
			return it.err
		}
		for _, b := range it.bad {
			if len(j.st.BadBytes) < 10000 {
				j.st.BadBytes = append(j.st.BadBytes, b)
			}
		}
		if err := j.keep(cf, it); err != nil {
			return err
		}
		if err := j.write("stueck", it.ext); err != nil {
			return err
		}
		if err := advance(it.k); err != nil {
			return err
		}
	}
	return nil
}

// keep sichert Prüfsumme und, wenn nötig, das Stück im Journal, bevor am Laufwerk etwas passiert.
func (j *ipJob) keep(cf *os.File, it ipItem) error {
	if err := j.step("summen"); err != nil {
		return err
	}
	if _, err := j.sums.WriteAt(it.sum, 32*it.k); err != nil {
		return fmt.Errorf("Journal schreiben: %w", err)
	}
	if err := j.sums.Sync(); err != nil {
		return fmt.Errorf("Journal schreiben: %w", err)
	}
	if cf == nil {
		return nil
	}
	b := encodeExtents(it.k, it.journal)
	err := j.step("journal")
	if err != nil { // Test: Abbruch mitten im Schreiben des Journals
		_, _ = cf.WriteAt(b[:len(b)/2], 0)
		return err
	}
	if _, err = cf.WriteAt(b, 0); err == nil {
		err = cf.Truncate(int64(len(b)))
	}
	if err == nil {
		err = cf.Sync()
	}
	if err != nil {
		return fmt.Errorf("Journal schreiben: %w", err)
	}
	return nil
}

// ipReadWait: Pausen vor einem neuen Leseversuch.
var ipReadWait = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}

func (j *ipJob) readSource(p []byte, off int64) (bad []int64, err error) {
	if disk.ReadFull(j.d, p, off) == nil {
		return nil, nil
	}
	// USB-Sticks setzen manchmal kurz aus. Erst warten, dann in kleinen Stücken lesen.
	for _, wait := range ipReadWait {
		time.Sleep(wait)
		if disk.ReadFull(j.d, p, off) == nil {
			return nil, nil
		}
	}
	if _, err := ReadInPlaceMarker(j.d, 0); err != nil { // nicht nur eine Stelle: Das Laufwerk antwortet gar nicht mehr
		return nil, fmt.Errorf("%w (Byte %d: %w)", ErrInPlaceGone, off, err)
	}
	ss := j.st.Sector
	for i := 0; i < len(p); i += ss {
		s := p[i : i+ss]
		var e error
		for try := 0; try < 3; try++ {
			if e = disk.ReadFull(j.d, s, off+int64(i)); e == nil {
				break
			}
		}
		if e != nil && !j.opt.SkipBad {
			return nil, fmt.Errorf("Lesen bei Byte %d: %w", off+int64(i), e)
		}
		if e != nil {
			// Setzt das Laufwerk nur aus, kämen Nullen über heile Daten
			if _, err := ReadInPlaceMarker(j.d, 0); err != nil {
				return nil, fmt.Errorf("%w (Byte %d: %w)", ErrInPlaceGone, off+int64(i), e)
			}
			for x := range s {
				s[x] = 0
			}
			bad = append(bad, off+int64(i))
		}
	}
	return bad, nil
}

// verify liest alles zurück und entschlüsselt es mit dem Kennwort, so wie später jedes andere Programm.
func (j *ipJob) verify(pw string) error {
	if err := disk.FlushCache(j.d); err != nil {
		return j.lost(err)
	}
	o := newOverlay(j.d)
	o.base, o.ext = j.d, append([]extent(nil), j.hdr...)
	v, err := j.open(o, pw)
	if err != nil {
		return j.lost(fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err))
	}
	hdr := o.ext
	return j.compare(j.at, v.off, func(p, raw []byte, off int64) error {
		o.ext = append([]extent{{v.off + off, raw}}, hdr...) // einmal am Stück lesen, auf allen Kernen entschlüsseln
		w := v.on(o)
		return inParallel(len(p), func(a, b int) error { return disk.ReadFull(w, p[a:b], off+int64(a)) })
	})
}

// compare liest alles zurück und vergleicht es mit den Prüfsummen. Gelesen wird schon das nächste Stück, während das vorige
// geprüft wird.
func (j *ipJob) compare(at func(k int64) (off, n int64), shift int64, plain func(p, raw []byte, off int64) error) error {
	want := make([]byte, 32)
	p := make([]byte, j.st.Chunk)
	done := int64(0)
	progress := func() {
		if j.opt.Progress != nil {
			j.opt.Progress("prüfen", done, j.st.VolSize)
		}
	}
	progress()
	items, stop := j.ahead(0, func(k int64) (it ipItem, err error) {
		off, n := at(k)
		raw := disk.AlignedBuf(int(n))
		if err := disk.ReadFull(j.d, raw, shift+off); err != nil {
			return it, j.lost(fmt.Errorf("Prüflesen bei Byte %d: %w", shift+off, err))
		}
		it.ext = []extent{{off, raw}}
		return it, nil
	})
	defer stop()
	for k := int64(0); k < j.st.Chunks; k++ {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		it := <-items
		if it.err != nil {
			return it.err
		}
		off, raw := it.ext[0].off, it.ext[0].data
		if err := plain(p[:len(raw)], raw, off); err != nil {
			return fmt.Errorf("Prüflesen bei Byte %d: %w", off, err)
		}
		if _, err := j.sums.ReadAt(want, 32*k); err != nil {
			return fmt.Errorf("Journal lesen: %w", err)
		}
		if !hmac.Equal(want, j.sum(p[:len(raw)], off)) {
			return fmt.Errorf("Prüfung: Die Daten bei Byte %d stimmen nicht mit dem Original überein. Das Laufwerk schreibt vermutlich fehlerhaft", shift+off)
		}
		done += int64(len(raw))
		progress()
	}
	return nil
}

// finish schreibt die Schlüsselbereiche und öffnet das fertige Laufwerk zur Probe.
func (j *ipJob) finish(pw string) error {
	first := j.hdr[len(j.hdr)-1].data
	if InPlaceMarker(j.d, 0) != j.st.ID {
		cur, err := disk.ReadSectors(j.d, 0, j.st.Sector)
		if err != nil {
			return j.lost(err)
		}
		if !bytes.Equal(cur, first[:len(cur)]) {
			return errIPForeign
		}
	}
	for _, e := range j.hdr {
		if err := j.write("kopf", []extent{e}); err != nil {
			return err
		}
	}
	v, err := j.open(j.d, pw)
	if err != nil {
		return j.lost(fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err))
	}
	b := make([]byte, ipHead)
	if err := disk.ReadFull(v, b, 0); err != nil {
		return j.lost(fmt.Errorf("Gegenprobe: %w", err))
	}
	if !bytes.Equal(j.sum(b, 0), j.sum(append([]byte(nil), j.head...), 0)) {
		return errors.New("Gegenprobe: Der Anfang des Dateisystems stimmt nicht")
	}
	return nil
}
