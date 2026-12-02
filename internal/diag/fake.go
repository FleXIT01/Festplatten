package diag

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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

// ProbeRaw prüft ein Rohgerät schnell auf gefälschte Kapazität (wie f3probe).
// Die getesteten Blöcke werden vorher gesichert und danach wiederhergestellt.
func ProbeRaw(d disk.Device) (*FakeResult, error) {
	size := d.Size()
	const bs = 64 << 10
	res := &FakeResult{Claimed: size, Real: size}
	// Prüfpunkte: exponentiell und gleichmäßig verteilt + letzter Block
	pts := map[int64]bool{0: true}
	for p := int64(1 << 20); p < size; p *= 2 {
		pts[p/bs*bs] = true
		if q := p + p/2; q < size {
			pts[q/bs*bs] = true
		}
	}
	for i := int64(1); i < 64; i++ {
		pts[size*i/64/bs*bs] = true
	}
	pts[(size-bs)/bs*bs] = true
	var offs []int64
	for p := range pts {
		if p >= 0 && p+bs <= size {
			offs = append(offs, p)
		}
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	nonce := uint64(time.Now().UnixNano())
	backup := map[int64][]byte{}
	ui.Info("Sichere %d Prüfblöcke ...", len(offs))
	for _, o := range offs {
		b := disk.AlignedBuf(bs)
		if err := disk.ReadFull(d, b, o); err != nil {
			return nil, fmt.Errorf("Lesen bei %d: %v", o, err)
		}
		backup[o] = b
	}
	restore := func() {
		for o, b := range backup {
			_, _ = d.WriteAt(b, o)
		}
		_ = d.Sync()
	}
	defer restore()
	ui.Info("Schreibe eindeutige Prüfmuster ...")
	pat := disk.AlignedBuf(bs)
	for _, o := range offs {
		blockPattern(pat, o, nonce)
		if _, err := d.WriteAt(pat, o); err != nil {
			res.Fake = true
			res.Real = o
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
	// Gruppen: welche Adressen liefern das Muster welcher Quelladresse?
	// Bei echten Medien liest jede Adresse ihr eigenes Muster. Bei Fälschungen
	// zeigen mehrere Adressen auf dieselbe physische Stelle (Wrap-around).
	got := disk.AlignedBuf(bs)
	exp := disk.AlignedBuf(bs)
	inProbe := map[int64]bool{}
	for _, o := range offs {
		inProbe[o] = true
	}
	groups := map[int64][]int64{}
	var bad []int64
	for _, o := range offs {
		if err := disk.ReadFull(d, got, o); err != nil {
			bad = append(bad, o)
			continue
		}
		src := int64(binary.LittleEndian.Uint64(got))
		if !inProbe[src] {
			bad = append(bad, o)
			continue
		}
		blockPattern(exp, src, nonce)
		if !bytes.Equal(got, exp) {
			bad = append(bad, o)
			continue
		}
		groups[src] = append(groups[src], o)
	}
	limit := int64(-1)
	consider := func(o int64) {
		if limit < 0 || o < limit {
			limit = o
		}
	}
	for src, g := range groups {
		sort.Slice(g, func(a, b int) bool { return g[a] < g[b] })
		if len(g) > 1 {
			consider(g[1]) // niedrigste Adresse gilt als echt, alle weiteren sind Phantome
			if res.Detail == "" {
				res.Detail = fmt.Sprintf("Adressen %s und %s landen auf derselben Speicherstelle (Wrap-around)", ui.SI(g[0]), ui.SI(g[1]))
			}
		} else if g[0] != src {
			consider(g[0])
		}
	}
	for _, o := range bad {
		consider(o)
	}
	if limit >= 0 {
		res.Fake = true
		res.FirstBad = limit
		res.Real = limit
		if res.Detail == "" {
			res.Detail = fmt.Sprintf("Daten ab %s gehen verloren", ui.SI(limit))
		}
	} else {
		res.Detail = "Alle Prüfpunkte korrekt – Kapazität echt"
	}
	return res, nil
}

// FillVerify prüft ein eingehängtes Dateisystem vollständig (wie H2testw):
// füllt den freien Platz mit Prüfdateien und liest alles zurück.
func FillVerify(dir string, keep bool) (*FakeResult, error) {
	work := filepath.Join(dir, fmt.Sprintf("fpt-echtheitstest-%d", time.Now().Unix()))
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	if !keep {
		defer os.RemoveAll(work)
	}
	const fileSize = 1 << 30
	const bs = 1 << 20
	nonce := uint64(time.Now().UnixNano())
	buf := make([]byte, bs)
	var written int64
	var files []string
	t0 := time.Now()
	prog := ui.NewProgress("Schreiben", 0)
	for idx := 0; ; idx++ {
		name := filepath.Join(work, fmt.Sprintf("%04d.fpt", idx+1))
		f, err := os.Create(name)
		if err != nil {
			break
		}
		files = append(files, name)
		var fw int64
		full := false
		for fw < fileSize {
			blockPattern(buf, written, nonce)
			n, err := f.Write(buf)
			fw += int64(n)
			written += int64(n)
			prog.Set(written)
			if err != nil {
				full = true
				break
			}
		}
		_ = f.Sync()
		f.Close()
		if full {
			break
		}
	}
	prog.Finish()
	wEl := time.Since(t0)
	res := &FakeResult{Claimed: written}
	if wEl > 0 {
		res.WriteMBs = float64(written) / wEl.Seconds() / 1e6
	}
	t1 := time.Now()
	rp := ui.NewProgress("Prüfen", written)
	var pos, good int64
	firstBad := int64(-1)
	exp := make([]byte, bs)
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		for {
			n, err := io.ReadFull(f, buf)
			if n > 0 {
				blockPattern(exp, pos, nonce)
				if bytes.Equal(buf[:n], exp[:n]) {
					good += int64(n)
				} else if firstBad < 0 {
					firstBad = pos
				}
				pos += int64(n)
				rp.Set(pos)
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	rp.Finish()
	if el := time.Since(t1); el > 0 {
		res.ReadMBs = float64(pos) / el.Seconds() / 1e6
	}
	res.Real = good
	res.BadBytes = written - good
	res.FirstBad = firstBad
	res.Fake = res.BadBytes > 0
	if res.Fake {
		res.Detail = fmt.Sprintf("%s von %s fehlerhaft – Medium defekt oder gefälscht (echte Kapazität ca. %s)", ui.SI(res.BadBytes), ui.SI(written), ui.SI(good))
	} else {
		res.Detail = fmt.Sprintf("%s geschrieben und fehlerfrei gelesen", ui.SI(written))
	}
	return res, nil
}
