package fde

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Entschlüsseln an Ort und Stelle (LUKS, VeraCrypt): Das Dateisystem rückt um den Schlüsselbereich nach vorn, die Dateien
// bleiben. Journal, Kennung und Phasen sind dieselben wie beim Verschlüsseln, nur läuft es von vorn nach hinten:
//
//	NAME.kopf     der alte Schlüsselbereich und der Anfang der Daten, so verschlüsselt, wie er am Laufwerk stand
//	NAME.stueck   die verschlüsselte Quelle des Stücks, das gerade geschrieben wird, wenn es sie überschreibt
//
// Im Journal steht also nie Klartext. Zum Fortsetzen braucht es wieder das Kennwort. Der erste Sektor kommt zuletzt.

// DecryptSpec beschreibt, was entschlüsselt wird.
type DecryptSpec struct {
	Kind, FS, Name, ID string
	Open               func(d disk.Device) (*Volume, error) // öffnet mit dem Kennwort
}

type unJob struct {
	ipJob
	open func(d disk.Device) (*Volume, error)
}

// StartDecryptInPlace entschlüsselt d (ein ganzes Volume, ab Byte 0) dauerhaft.
func StartDecryptInPlace(d disk.Device, spec DecryptSpec, base string, opt InPlaceOptions) error {
	if old, err := ReadInPlaceState(base); err == nil && old.Phase < 4 {
		return fmt.Errorf("im Journal %s steht noch eine unterbrochene Arbeit", base)
	}
	v, err := spec.Open(d)
	if err != nil {
		return err
	}
	ss := int64(newOverlay(d).ss)
	switch {
	case v.Hidden:
		return errors.New("ein verstecktes VeraCrypt-Volume lässt sich nicht an Ort und Stelle entschlüsseln – die Dateien herausholen (fpt unlock --files)")
	case v.mapSector != nil || v.off < ss || v.off%ss != 0:
		return fmt.Errorf("%s lässt sich nicht an Ort und Stelle entschlüsseln", InPlaceKindName(spec.Kind))
	}
	vol := v.size
	if max := d.Size() - v.off; vol > max {
		vol = max
	}
	g := v.granule(ss)
	vol = vol / g * g
	if vol < 8<<20 {
		return fmt.Errorf("Laufwerk zu klein (%d Bytes)", d.Size())
	}
	st := &InPlaceState{Version: 2, ID: spec.ID, Kind: spec.Kind, FS: spec.FS, Name: spec.Name, Size: d.Size(), Sector: int(ss), VolSize: vol,
		Chunk: ipChunk, Phase: 1}
	if st.ID == "" {
		st.ID = NewInPlaceID()
	}
	if opt.chunk > 0 {
		st.Chunk = opt.chunk
	} else if n := v.off &^ (1<<20 - 1); n >= 4<<20 && n < st.Chunk {
		st.Chunk = n // so passt jedes Stück in die Lücke, und es geht ohne Umweg über das Journal
	}
	st.Overlap = v.off < st.Chunk
	st.Chunks = (vol + st.Chunk - 1) / st.Chunk
	keep := v.off
	if keep > 64<<20 {
		keep = 64 << 20
	}
	var ext []extent
	for _, r := range [][2]int64{{0, keep}, {v.off, ipHead}} {
		b := disk.AlignedBuf(int(r[1]))
		if err := disk.ReadFull(d, b, r[0]); err != nil {
			return fmt.Errorf("Anfang des Laufwerks nicht lesbar: %w", err)
		}
		ext = append(ext, extent{r[0], b})
	}
	RemoveInPlaceJournal(base)
	_, fHead, fChunk, _ := ipFiles(base)
	j := &unJob{ipJob{d: d, base: base, st: st, opt: opt}, spec.Open}
	err = writeTwice(fHead, encodeExtents(1, ext))
	if err == nil && st.Overlap { // Platz gleich belegen
		err = writeFileSync(fChunk, make([]byte, st.Chunk+1<<20))
	}
	if err == nil {
		err = j.save()
	}
	if err != nil {
		RemoveInPlaceJournal(base)
		return err
	}
	return j.run(true)
}

// ResumeDecryptInPlace setzt eine unterbrochene Entschlüsselung fort.
func ResumeDecryptInPlace(d disk.Device, base string, open func(d disk.Device) (*Volume, error), opt InPlaceOptions) error {
	st, err := ReadInPlaceState(base)
	if err != nil {
		return err
	}
	if !st.Decrypting() {
		return errors.New("in diesem Journal steht eine Verschlüsselung, keine Entschlüsselung")
	}
	done, err := resumable(d, base, st)
	if err != nil || done {
		return err
	}
	return (&unJob{ipJob{d: d, base: base, st: st, opt: opt}, open}).run(false)
}

// Decrypting: Das Journal gehört zu einer Entschlüsselung.
func (st *InPlaceState) Decrypting() bool { return st.Version == 2 }

func (v *Volume) granule(ss int64) int64 {
	if v.sectorSize > ss {
		return v.sectorSize
	}
	return ss
}

func (j *unJob) at(k int64) (off, n int64) { // von vorn nach hinten
	off = k * j.st.Chunk
	n = j.st.Chunk
	if off+n > j.st.VolSize {
		n = j.st.VolSize - off
	}
	return off, n
}

func (j *unJob) run(fresh bool) error {
	_, fHead, _, fSums := ipFiles(j.base)
	n, ext, err := readHead(j.base)
	if err != nil {
		return err
	}
	if n != 1 || len(ext) != 2 {
		return fmt.Errorf("Journal %s ist beschädigt", fHead)
	}
	o := newOverlay(j.d)
	o.ext = ext
	v, err := j.open(o)
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrInPlacePassword, err)
	}
	if v.off != ext[1].off {
		return fmt.Errorf("Journal %s ist beschädigt", fHead)
	}
	v.size, j.v, j.hdr = j.st.VolSize, v, ext[:1]
	j.head = make([]byte, ipHead)
	if err := disk.ReadFull(v, j.head, 0); err != nil {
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
		}, j.verify, j.finish})
}

// mark setzt die Kennung und löscht den alten Schlüsselbereich. LUKS hat davon eine zweite Kopie: Fände ein Programm sie
// noch, würde es die erste „reparieren“.
func (j *unJob) mark(fresh bool) error {
	if err := j.sign(fresh, "Decryption", "Entschluesselung", "unlock DEVICE --remove"); err != nil || j.st.Done > 0 {
		return err
	}
	ss := int64(j.st.Sector)
	return j.write("anfang", []extent{{ss, make([]byte, int64(len(j.hdr[0].data))-ss)}})
}

func (j *unJob) decrypt(raw []byte, off int64) ([]byte, error) {
	plain := disk.AlignedBuf(len(raw))
	o := newOverlay(j.d)
	o.ext = []extent{{j.v.off + off, raw}}
	v := j.v.on(o)
	return plain, inParallel(len(raw), func(a, b int) error { return disk.ReadFull(v, plain[a:b], off+int64(a)) })
}

// inParallel teilt n Bytes auf die Kerne auf.
func inParallel(n int, f func(a, b int) error) error {
	parts := splitWork(n)
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, p := range parts {
		wg.Add(1)
		go func(i, a, b int) {
			defer wg.Done()
			errs[i] = f(a, b)
		}(i, p[0], p[1])
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// blank ersetzt unlesbare Sektoren durch verschlüsselte Nullen, damit später Nullen dort stehen und kein Zufall.
func (j *unJob) blank(raw []byte, off int64, bad []int64) error {
	g := j.v.granule(int64(j.st.Sector))
	for _, b := range bad {
		at := (b - j.v.off) / g * g // im Volume
		ext, err := j.v.encryptChunk(newOverlay(j.d), make([]byte, g), at)
		if err != nil {
			return err
		}
		for _, e := range ext {
			copy(raw[e.off-j.v.off-off:], e.data)
		}
	}
	return nil
}

func (j *unJob) prepare(k int64) (it ipItem, err error) {
	off, n := j.at(k)
	raw := disk.AlignedBuf(int(n))
	if it.bad, err = j.readSource(raw, j.v.off+off); err != nil {
		return it, err
	}
	if err := j.blank(raw, off, it.bad); err != nil {
		return it, err
	}
	plain, err := j.decrypt(raw, off)
	if err != nil {
		return it, err
	}
	it.sum = j.sum(plain, off)
	it.journal, it.ext = []extent{{j.v.off + off, raw}}, j.out(plain, off)
	return it, nil
}

// out lässt den ersten Sektor aus: Dort steht bis zum Schluss die Kennung.
func (j *unJob) out(plain []byte, off int64) []extent {
	if off == 0 {
		return []extent{{int64(j.st.Sector), plain[j.st.Sector:]}}
	}
	return []extent{{off, plain}}
}

func (j *unJob) convert() error {
	pos := func(k int64) int64 { off, n := j.at(k); return off + n }
	return j.ipJob.pump(ipStage{name: "entschlüsseln", prepare: j.prepare, pos: pos, replay: func(k int64, ext []extent) ([]extent, error) {
		off, n := j.at(k)
		if len(ext) != 1 || ext[0].off != j.v.off+off || int64(len(ext[0].data)) != n {
			return nil, errors.New("Journaldatei unvollständig")
		}
		plain, err := j.decrypt(ext[0].data, off)
		if err != nil {
			return nil, err
		}
		return j.out(plain, off), nil
	}})
}

func (j *unJob) verify() error {
	if err := disk.FlushCache(j.d); err != nil {
		return j.lost(err)
	}
	return j.compare(j.at, 0, func(p, raw []byte, off int64) error {
		copy(p, raw)
		if off == 0 {
			copy(p[:j.st.Sector], j.head)
		}
		return nil
	})
}

// finish löscht den frei gewordenen Rest am Ende und setzt den echten ersten Sektor ein.
func (j *unJob) finish() error {
	first := j.head[:j.st.Sector]
	if InPlaceMarker(j.d, 0) != j.st.ID {
		cur, err := disk.ReadSectors(j.d, 0, j.st.Sector)
		if err != nil {
			return j.lost(err)
		}
		if !bytes.Equal(cur, first) {
			return errIPForeign
		}
	}
	end := j.v.off + j.st.VolSize
	if j.st.Kind == "veracrypt" {
		end += 2 * vcHiddenHeaderOffset // Zweitkopie des Kopfs
	}
	if end > j.st.Size {
		end = j.st.Size
	}
	for a := j.st.VolSize; a < end; a += 1 << 20 {
		n := end - a
		if n > 1<<20 {
			n = 1 << 20
		}
		if n = n / int64(j.st.Sector) * int64(j.st.Sector); n == 0 {
			break
		}
		if err := j.write("rest", []extent{{a, make([]byte, n)}}); err != nil {
			return err
		}
	}
	if err := j.write("kopf", []extent{{0, first}}); err != nil {
		return err
	}
	b := disk.AlignedBuf(ipHead)
	if err := disk.ReadFull(j.d, b, 0); err != nil {
		return j.lost(fmt.Errorf("Gegenprobe: %w", err))
	}
	if !bytes.Equal(b, j.head) {
		return errors.New("Gegenprobe: Der Anfang des Dateisystems stimmt nicht")
	}
	return nil
}

func (j *ipJob) setMAC() {
	// Schlüssel für die Prüfsummen: aus dem Laufwerksschlüssel, so verraten sie nichts über den Inhalt
	k := make([]byte, 512)
	j.v.c.EncryptSector(k, 1<<40)
	m := sha256.Sum256(append([]byte("fpt-inplace"), k...))
	j.mac = m[:]
}

// Scheme ordnet das Volume einem Verfahren zu: luks, veracrypt oder bitlocker („“ = etwas anderes).
func (v *Volume) Scheme() string {
	k := strings.ToLower(v.kind)
	switch {
	case strings.HasPrefix(k, "luks"):
		return "luks"
	case strings.HasPrefix(k, "veracrypt"), strings.HasPrefix(k, "truecrypt"):
		return "veracrypt"
	case k == "bitlocker":
		return "bitlocker"
	}
	return ""
}
