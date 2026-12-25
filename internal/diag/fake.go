package diag

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// FakeResult beschreibt das Ergebnis der Echtheitsprüfung.
type FakeResult struct {
	Claimed  int64   `json:"claimed_bytes"`
	Real     int64   `json:"real_bytes"`
	Fake     bool    `json:"fake"`
	BadBytes int64   `json:"bad_bytes"`
	WriteMBs float64 `json:"write_mb_s,omitempty"`
	ReadMBs  float64 `json:"read_mb_s,omitempty"`
	Detail   string  `json:"detail"`
	FirstBad int64   `json:"first_bad_offset"`
	Lost     int     `json:"lost_blocks,omitempty"` // schnelle Probe: Prüfblöcke, die sich nicht wiederherstellen ließen
}

// blockPattern füllt b mit einem eindeutigen, aus dem Offset abgeleiteten
// Muster (AES-CTR, schnell genug für volle Laufwerksgeschwindigkeit).
func blockPattern(b []byte, off int64, nonce uint64) {
	var key [16]byte
	binary.LittleEndian.PutUint64(key[:], nonce)
	binary.LittleEndian.PutUint64(key[8:], ^nonce)
	blk, _ := aes.NewCipher(key[:])
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], uint64(off/16))
	for i := range b {
		b[i] = 0
	}
	cipher.NewCTR(blk, iv).XORKeyStream(b, b)
	binary.LittleEndian.PutUint64(b, uint64(off))
}

const probeBlock = 64 << 10

// probePoints: exponentiell und gleichmäßig verteilte Prüfpunkte samt Anfang und letztem Block, aufsteigend.
func probePoints(size int64) []int64 {
	pts := map[int64]bool{0: true}
	for p := int64(1 << 20); p < size; p *= 2 {
		pts[p/probeBlock*probeBlock] = true
		if q := p + p/2; q < size {
			pts[q/probeBlock*probeBlock] = true
		}
	}
	for i := int64(1); i < 64; i++ {
		pts[size*i/64/probeBlock*probeBlock] = true
	}
	pts[(size-probeBlock)/probeBlock*probeBlock] = true
	var offs []int64
	for p := range pts {
		if p >= 0 && p+probeBlock <= size {
			offs = append(offs, p)
		}
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	return offs
}

// ProbeRaw prüft ein Rohgerät schnell auf gefälschte Kapazität (wie f3probe).
// Die getesteten Blöcke werden vorher gesichert und danach wiederhergestellt.
func ProbeRaw(d disk.Device) (res *FakeResult, err error) {
	size := d.Size()
	if size < 1<<20 {
		return nil, fmt.Errorf("zu klein für die Prüfung (%s) – ist ein Medium eingelegt?", ui.SI(size))
	}
	res = &FakeResult{Claimed: size, Real: size, FirstBad: -1}
	offs := probePoints(size)
	backup := map[int64][]byte{}
	ui.Info("Sichere %d Prüfblöcke ...", len(offs))
	for _, o := range offs {
		b := disk.AlignedBuf(probeBlock)
		if err := disk.ReadFull(d, b, o); err != nil {
			return nil, fmt.Errorf("Lesen bei %d: %v", o, err)
		}
		backup[o] = b
	}
	written := 0
	defer func() {
		res.Lost = restoreBlocks(d, offs[:written], backup, res)
		if err != nil && res.Lost > 0 {
			err = fmt.Errorf("%v; %d Prüfblöcke ließen sich nicht wiederherstellen", err, res.Lost)
		}
	}()
	ui.Info("Schreibe eindeutige Prüfmuster ...")
	nonce := uint64(time.Now().UnixNano())
	pat := disk.AlignedBuf(probeBlock)
	for i, o := range offs {
		blockPattern(pat, o, nonce)
		written = i + 1
		if _, err := d.WriteAt(pat, o); err != nil {
			if i == 0 {
				return res, fmt.Errorf("Schreiben nicht möglich (schreibgeschützt oder defekt?): %v", err)
			}
			res.Fake, res.Real, res.FirstBad = true, o, o
			res.Detail = fmt.Sprintf("Schreibfehler ab %s – Speicher dahinter existiert nicht", ui.SI(o))
			return res, nil
		}
	}
	if err := d.Sync(); err != nil {
		return res, fmt.Errorf("Testmuster nicht vollständig geschrieben (Sync: %v)", err)
	}
	if err := disk.FlushCache(d); err != nil {
		// Ohne geleerten Cache könnte das Zurücklesen aus dem Arbeitsspeicher kommen – eine Fälschung bliebe unentdeckt.
		return res, fmt.Errorf("Cache nicht geleert (%v) – Ergebnis wäre nicht aussagekräftig", err)
	}
	ui.Info("Lese zurück und vergleiche ...")
	res.judge(probeLimit(d, offs, nonce))
	return res, nil
}

// judge trägt das Urteil ein: Ab limit gehen Daten verloren (< 0: nirgends).
func (r *FakeResult) judge(limit int64, detail string) {
	if limit < 0 {
		r.Detail = "Alle Prüfpunkte korrekt – Kapazität echt"
		return
	}
	r.Fake, r.FirstBad, r.Real, r.Detail = true, limit, limit, detail
	if detail == "" {
		r.Detail = fmt.Sprintf("Daten ab %s gehen verloren", ui.SI(limit))
	}
}

// restoreBlocks schreibt die gesicherten Blöcke zurück, prüft sie und liefert, wie viele nicht mehr stimmen. Hinter
// der echten Kapazität einer Fälschung zählt nichts: Dort lagen nie Daten.
func restoreBlocks(d disk.Device, offs []int64, backup map[int64][]byte, res *FakeResult) (lost int) {
	failed := map[int64]bool{}
	for _, o := range offs {
		if _, err := d.WriteAt(backup[o], o); err != nil {
			failed[o] = true
		}
	}
	synced := d.Sync() == nil
	_ = disk.FlushCache(d)
	got := disk.AlignedBuf(probeBlock)
	for _, o := range offs {
		if res.Fake && o >= res.Real {
			break
		}
		if failed[o] || !synced || disk.ReadFull(d, got, o) != nil || !bytes.Equal(got, backup[o]) {
			lost++
		}
	}
	return lost
}

// probeLimit liest die Prüfpunkte zurück. Bei echten Medien liefert jede Adresse ihr eigenes Muster; bei Fälschungen
// zeigen mehrere auf dieselbe Speicherstelle (Wrap-around) oder die Daten sind weg. limit: erste unechte Adresse (< 0: keine).
func probeLimit(d disk.Device, offs []int64, nonce uint64) (limit int64, detail string) {
	limit = -1
	consider := func(o int64) {
		if limit < 0 || o < limit {
			limit = o
		}
	}
	inProbe := map[int64]bool{}
	for _, o := range offs {
		inProbe[o] = true
	}
	got, exp := disk.AlignedBuf(probeBlock), disk.AlignedBuf(probeBlock)
	dups := map[int64]bool{}
	first := map[int64]int64{} // Muster von Adresse … → niedrigste Adresse, die es liefert
	for _, o := range offs {
		if disk.ReadFull(d, got, o) != nil {
			consider(o)
			continue
		}
		src := int64(binary.LittleEndian.Uint64(got))
		if !inProbe[src] {
			consider(o)
			continue
		}
		if blockPattern(exp, src, nonce); !bytes.Equal(got, exp) {
			consider(o)
			continue
		}
		if f, dup := first[src]; dup { // die niedrigste gilt als echt, alle weiteren sind Phantome
			dups[src] = true
			consider(o)
			if detail == "" {
				detail = fmt.Sprintf("Adressen %s und %s landen auf derselben Speicherstelle (Wrap-around)", ui.SI(f), ui.SI(o))
			}
			continue
		}
		first[src] = o
	}
	for src, o := range first {
		if o != src && !dups[src] {
			consider(o)
		}
	}
	return limit, detail
}

const fillFile = 1 << 30 // FAT32 kann höchstens 4 GiB je Datei

// fillTest füllt ein Verzeichnis mit Prüfdateien und liest sie zurück.
type fillTest struct {
	dir   string
	max   int64 // höchstens so viel schreiben (0: bis das Dateisystem voll ist)
	stop  *int32
	nonce uint64
	sizes []int64 // je Prüfdatei
	total int64
	ioErr error // Schreibfehler, der nicht „voll“ heißt
	raw   bool  // alles kam wirklich vom Laufwerk, nicht aus dem Arbeitsspeicher
}

var errStopped = errors.New("abgebrochen")

func (t *fillTest) stopped() bool { return t.stop != nil && atomic.LoadInt32(t.stop) != 0 }

func (t *fillTest) name(i int) string { return filepath.Join(t.dir, fmt.Sprintf("%04d.fpt", i+1)) }

// FillVerify prüft ein eingehängtes Dateisystem vollständig (wie H2testw):
// füllt den freien Platz mit Prüfdateien und liest alles zurück.
func FillVerify(dir string, keep bool, stop *int32) (*FakeResult, error) {
	t := &fillTest{dir: filepath.Join(dir, fmt.Sprintf("fpt-echtheitstest-%d", time.Now().Unix())), stop: stop}
	return t.run(keep)
}

func (t *fillTest) run(keep bool) (*FakeResult, error) {
	if err := os.MkdirAll(t.dir, 0o755); err != nil {
		return nil, err
	}
	if !keep {
		defer func() {
			if err := os.RemoveAll(t.dir); err != nil {
				ui.Warn("Prüfdateien in %s ließen sich nicht löschen: %v", t.dir, err)
			}
		}()
	}
	t.nonce = uint64(time.Now().UnixNano())
	res := &FakeResult{FirstBad: -1}
	t0 := time.Now()
	if err := t.write(); err != nil {
		return nil, err
	}
	res.Claimed = t.total
	if el := time.Since(t0).Seconds(); el > 0 {
		res.WriteMBs = float64(t.total) / el / 1e6
	}
	t0 = time.Now()
	good, firstBad, err := t.verify()
	if err != nil {
		return nil, err
	}
	if el := time.Since(t0).Seconds(); el > 0 {
		res.ReadMBs = float64(t.total) / el / 1e6
	}
	if !t.raw {
		ui.Warn("Das Dateisystem lässt kein Lesen am Arbeitsspeicher vorbei zu – eine Fälschung könnte unentdeckt bleiben")
	}
	res.Real, res.BadBytes, res.FirstBad = good, t.total-good, firstBad
	res.Fake = res.BadBytes > 0 || t.ioErr != nil
	switch {
	case res.BadBytes > 0:
		res.Detail = fmt.Sprintf("%s von %s fehlerhaft – Medium defekt oder gefälscht (echte Kapazität ca. %s)", ui.SI(res.BadBytes), ui.SI(t.total), ui.SI(good))
	case t.ioErr != nil:
		res.Detail = fmt.Sprintf("Schreibfehler nach %s: %v", ui.SI(t.total), t.ioErr)
	default:
		res.Detail = fmt.Sprintf("%s geschrieben und fehlerfrei gelesen", ui.SI(t.total))
	}
	return res, nil
}

// write legt Prüfdateien an, bis nichts mehr geht.
func (t *fillTest) write() error {
	prog := ui.NewProgress("Schreiben", 0)
	defer prog.Finish()
	for i := 0; ; i++ {
		n, err := t.writeFile(i, prog)
		if n > 0 {
			t.sizes = append(t.sizes, n)
		}
		switch {
		case err == errStopped:
			return err
		case err != nil && t.total == 0:
			return fmt.Errorf("Prüfdatei schreiben: %v", err)
		case err != nil && !disk.IsFull(err):
			t.ioErr = err
		}
		if err != nil || t.max > 0 && t.total >= t.max {
			return nil
		}
	}
}

func (t *fillTest) writeFile(i int, prog *ui.Progress) (n int64, err error) {
	f, err := os.Create(t.name(i))
	if err != nil {
		return 0, err
	}
	defer func() {
		if e := f.Sync(); err == nil {
			err = e
		}
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	buf := make([]byte, fillBlock)
	for n < fillFile && (t.max == 0 || t.total < t.max) {
		if t.stopped() {
			return n, errStopped
		}
		blockPattern(buf, t.total, t.nonce)
		k, err := f.Write(buf)
		n += int64(k)
		t.total += int64(k)
		prog.Set(t.total)
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

const fillBlock = 1 << 20

// verify liest alles zurück. Fehlende und unlesbare Teile zählen als verloren.
func (t *fillTest) verify() (good, firstBad int64, err error) {
	prog := ui.NewProgress("Prüfen", t.total)
	defer prog.Finish()
	buf, exp := disk.AlignedBuf(fillBlock), make([]byte, fillBlock)
	firstBad, t.raw = -1, true
	pos := int64(0)
	for i, size := range t.sizes {
		f, uncached, err := disk.OpenUncached(t.name(i))
		if err == nil && !uncached {
			t.raw = false
		}
		for off := int64(0); off < size; off += fillBlock {
			if t.stopped() {
				if f != nil {
					f.Close()
				}
				return 0, 0, errStopped
			}
			n := size - off
			if n > fillBlock {
				n = fillBlock
			}
			ok := false
			if err == nil {
				// am Dateiende darf ReadAt einen Fehler melden, solange alles da ist
				if k, _ := f.ReadAt(buf, off); int64(k) >= n {
					blockPattern(exp, pos, t.nonce)
					ok = bytes.Equal(buf[:n], exp[:n])
				}
			}
			if ok {
				good += n
			} else if firstBad < 0 {
				firstBad = pos
			}
			pos += n
			prog.Set(pos)
		}
		if err == nil {
			f.Close()
		}
	}
	return good, firstBad, nil
}
