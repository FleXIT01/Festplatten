package fde

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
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
	b, err := json.MarshalIndent(j.st, "", " ")
	if err != nil {
		return err
	}
	f, _, _, _ := ipFiles(j.base)
	if err := j.step("stand"); err != nil {
		return err
	}
	return writeFileSync(f, b)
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
	_, fHead, _, fSums := ipFiles(j.base)
	b, err := os.ReadFile(fHead)
	if err != nil {
		return fmt.Errorf("Journal lesen: %w", err)
	}
	n, ext, err := decodeExtents(b)
	if err != nil || n < 1 || n > int64(len(ext)) {
		return fmt.Errorf("Journal %s ist beschädigt", fHead)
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
	// Schlüssel für die Prüfsummen: aus dem Laufwerksschlüssel, so verraten sie nichts über den Inhalt
	k := make([]byte, 512)
	j.v.c.EncryptSector(k, 1<<40)
	m := sha256.Sum256(append([]byte("fpt-inplace"), k...))
	j.mac = m[:]
	if j.sums, err = os.OpenFile(fSums, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return err
	}
	defer j.sums.Close()

	if j.st.Phase == 1 {
		if err := j.mark(fresh); err != nil {
			return err
		}
		if err := j.convert(); err != nil {
			return err
		}
		j.st.Phase = 2
		if err := j.save(); err != nil {
			return err
		}
	}
	if j.st.Phase == 2 {
		if id, err := ReadInPlaceMarker(j.d, 0); err != nil {
			return err
		} else if id != j.st.ID {
			return errIPForeign
		}
		if err := j.verify(pw); err != nil {
			return err
		}
		j.st.Phase = 3
		if err := j.save(); err != nil {
			return err
		}
	}
	if j.st.Phase == 3 {
		if err := j.finish(pw); err != nil {
			return err
		}
		j.st.Phase = 4
		if err := j.save(); err != nil {
			return err
		}
	}
	j.sums.Close()
	RemoveInPlaceJournal(j.base)
	return nil
}

// mark ersetzt den Anfang des Dateisystems durch die Kennung. Der erste Sektor kommt zuerst: Fehlt die Kennung, ist
// sicher noch nichts verändert.
func (j *ipJob) mark(fresh bool) error {
	id, err := ReadInPlaceMarker(j.d, 0)
	if err != nil {
		return err
	}
	if id != j.st.ID {
		if j.st.Done > 0 {
			return errIPForeign
		}
		if !fresh {
			return ErrInPlaceUntouched
		}
		s := disk.AlignedBuf(j.st.Sector)
		copy(s, ipMagic+j.st.ID+"\n\nEncryption by fpt (Festplatten-Toolkit) was interrupted here. Your files are still there.\n"+
			"DO NOT FORMAT! Continue on the same computer: fpt encrypt DEVICE --resume\n\n"+
			"Verschluesselung mit fpt unterbrochen, die Dateien sind noch da.\nNICHT FORMATIEREN! Am selben Rechner weitermachen.\n")
		if err := j.write("kennung", []extent{{0, s}}); err != nil {
			return err
		}
	}
	if j.st.Done == 0 {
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
	return nil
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
			return fmt.Errorf("Schreiben bei Byte %d: %w", e.off, err)
		}
	}
	if err := j.step(what + "-sync"); err != nil {
		return err
	}
	return j.d.Sync()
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

func (j *ipJob) convert() error {
	_, _, fChunk, _ := ipFiles(j.base)
	var cf *os.File
	if j.st.Overlap {
		var err error
		if cf, err = os.OpenFile(fChunk, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
			return err
		}
		defer cf.Close()
	}
	if j.opt.Progress != nil {
		n := j.st.Done * j.st.Chunk
		if n > j.st.VolSize {
			n = j.st.VolSize
		}
		j.opt.Progress("verschlüsseln", n, j.st.VolSize)
	}
	advance := func(k int64) error {
		j.st.Done = k + 1
		if err := j.save(); err != nil {
			return err
		}
		if j.opt.Progress != nil {
			off, _ := j.at(k)
			j.opt.Progress("verschlüsseln", j.st.VolSize-off, j.st.VolSize)
		}
		return nil
	}
	// Ein vollständig gesichertes Stück, das vielleicht nur halb am Laufwerk steht, zuerst fertig schreiben
	if k, ext, err := j.loadChunk(); err == nil && j.st.Overlap && k == j.st.Done && k < j.st.Chunks {
		if err := j.write("stueck", ext); err != nil {
			return err
		}
		if err := advance(k); err != nil {
			return err
		}
	}
	like := newOverlay(j.d)
	buf := disk.AlignedBuf(int(j.st.Chunk))
	for k := j.st.Done; k < j.st.Chunks; k++ {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		off, n := j.at(k)
		p := buf[:n]
		if err := j.readSource(p, off); err != nil {
			return err
		}
		if off < ipHead {
			copy(p, j.head[off:])
		}
		h := j.sum(p, off)
		ext, err := j.v.encryptChunk(like, p, off)
		if err != nil {
			return err
		}
		if err := j.step("summen"); err != nil {
			return err
		}
		if _, err := j.sums.WriteAt(h, 32*k); err != nil {
			return fmt.Errorf("Journal schreiben: %w", err)
		}
		if err := j.sums.Sync(); err != nil {
			return fmt.Errorf("Journal schreiben: %w", err)
		}
		if cf != nil {
			b := encodeExtents(k, ext)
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
		}
		if err := j.write("stueck", ext); err != nil {
			return err
		}
		if err := advance(k); err != nil {
			return err
		}
	}
	return nil
}

// ipReadWait: Pausen vor einem neuen Leseversuch.
var ipReadWait = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}

func (j *ipJob) readSource(p []byte, off int64) error {
	if disk.ReadFull(j.d, p, off) == nil {
		return nil
	}
	// USB-Sticks setzen manchmal kurz aus. Erst warten, dann in kleinen Stücken lesen.
	for _, wait := range ipReadWait {
		time.Sleep(wait)
		if disk.ReadFull(j.d, p, off) == nil {
			return nil
		}
	}
	if _, err := ReadInPlaceMarker(j.d, 0); err != nil { // nicht nur eine Stelle: Das Laufwerk antwortet gar nicht mehr
		return fmt.Errorf("%w (Byte %d: %v)", ErrInPlaceGone, off, err)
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
			return fmt.Errorf("Lesen bei Byte %d: %w", off+int64(i), e)
		}
		if e != nil {
			// Setzt das Laufwerk nur aus, kämen Nullen über heile Daten
			if _, err := ReadInPlaceMarker(j.d, 0); err != nil {
				return fmt.Errorf("%w (Byte %d: %v)", ErrInPlaceGone, off+int64(i), e)
			}
			for x := range s {
				s[x] = 0
			}
			if len(j.st.BadBytes) < 10000 {
				j.st.BadBytes = append(j.st.BadBytes, off+int64(i))
			}
		}
	}
	return nil
}

// verify liest alles zurück und entschlüsselt es mit dem Kennwort, so wie später jedes andere Programm.
func (j *ipJob) verify(pw string) error {
	if err := disk.FlushCache(j.d); err != nil {
		return err
	}
	o := newOverlay(j.d)
	o.base, o.ext = j.d, append([]extent(nil), j.hdr...)
	v, err := j.open(o, pw)
	if err != nil {
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	p := make([]byte, j.st.Chunk)
	raw := disk.AlignedBuf(int(j.st.Chunk))
	want := make([]byte, 32)
	hdr := o.ext
	if j.opt.Progress != nil {
		j.opt.Progress("prüfen", 0, j.st.VolSize)
	}
	for k := int64(0); k < j.st.Chunks; k++ {
		if j.opt.Stop != nil && j.opt.Stop() {
			return ErrInPlacePaused
		}
		off, n := j.at(k)
		if err := disk.ReadFull(j.d, raw[:n], v.off+off); err != nil {
			return fmt.Errorf("Prüflesen bei Byte %d: %w", v.off+off, err)
		}
		o.ext = append([]extent{{v.off + off, raw[:n]}}, hdr...) // einmal am Stück lesen, auf allen Kernen entschlüsseln
		parts := splitWork(int(n))
		errs := make([]error, len(parts))
		var wg sync.WaitGroup
		for i, q := range parts {
			wg.Add(1)
			go func(i, a, b int) {
				defer wg.Done()
				errs[i] = disk.ReadFull(v.on(o), p[a:b], off+int64(a))
			}(i, q[0], q[1])
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return fmt.Errorf("Prüflesen bei Byte %d: %w", off, err)
			}
		}
		if _, err := j.sums.ReadAt(want, 32*k); err != nil {
			return fmt.Errorf("Journal lesen: %w", err)
		}
		if !hmac.Equal(want, j.sum(p[:n], off)) {
			return fmt.Errorf("Prüfung: Die Daten bei Byte %d stimmen nicht mit dem Original überein. Das Laufwerk schreibt vermutlich fehlerhaft", v.off+off)
		}
		if j.opt.Progress != nil {
			j.opt.Progress("prüfen", j.st.VolSize-off, j.st.VolSize)
		}
	}
	return nil
}

// finish schreibt die Schlüsselbereiche und öffnet das fertige Laufwerk zur Probe.
func (j *ipJob) finish(pw string) error {
	first := j.hdr[len(j.hdr)-1].data
	if InPlaceMarker(j.d, 0) != j.st.ID {
		cur, err := disk.ReadSectors(j.d, 0, j.st.Sector)
		if err != nil {
			return err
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
		return fmt.Errorf("Gegenprobe: lässt sich mit dem Kennwort nicht öffnen: %w", err)
	}
	b := make([]byte, ipHead)
	if err := disk.ReadFull(v, b, 0); err != nil {
		return fmt.Errorf("Gegenprobe: %w", err)
	}
	if !bytes.Equal(j.sum(b, 0), j.sum(append([]byte(nil), j.head...), 0)) {
		return errors.New("Gegenprobe: Der Anfang des Dateisystems stimmt nicht")
	}
	return nil
}
