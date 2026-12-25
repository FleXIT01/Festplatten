package fsx

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

// refs-3.14: echtes ReFS 3.14 von Windows Server 2025 (Workflow
// testdaten-speicher.yml): Mustertext-Dateien bis 90 KB, eine 6-MB-Datei, zwei
// absichtlich zerstückelte Dateien, 250 Kleinstdateien (resident) und
// verschachtelte Ordner. Prüfsummen hat Windows selbst berechnet.
func TestReFS(t *testing.T) {
	img := loadSparse(t, "refs-3.14")
	want := readSums(t, "refs-pruefsummen.txt")
	if inf := Detect(img, 0); inf == nil || inf.Type != "ReFS" {
		t.Fatalf("nicht als ReFS erkannt: %+v", inf)
	}
	ls, err := OpenAny(img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if k := ls.Kind(); k != "ReFS 3.14" {
		t.Errorf("Kind = %q", k)
	}
	files, err := ls.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ok := 0
	var multi bool
	for _, f := range files {
		sum, known := want[f.Path]
		if !known {
			continue
		}
		if f.Modified.Year() < 2020 {
			t.Errorf("%s: Zeit %v", f.Path, f.Modified)
		}
		if len(f.Runs) > 1 {
			multi = true
		}
		h := sha256.New()
		if err := f.fs.Recover(f, h); err != nil {
			t.Errorf("%s: %v", f.Path, err)
			continue
		}
		if hex.EncodeToString(h.Sum(nil)) != sum {
			t.Errorf("%s: Prüfsumme falsch", f.Path)
			continue
		}
		ok++
	}
	if ok != len(want) {
		t.Errorf("%d von %d Dateien richtig", ok, len(want))
	}
	if !multi {
		t.Error("keine zerstückelte Datei gesehen")
	}
	if del, _ := ls.List(true, nil); len(del) != 0 {
		t.Errorf("gelöschte Dateien gemeldet: %d", len(del))
	}
}

func TestReFSKaputt(t *testing.T) {
	img := loadSparse(t, "refs-3.14")
	b := make([]byte, 64<<20)
	img.ReadAt(b, 0)
	// Superblock und Checkpoints zerstören: sauberer Fehler statt Absturz
	for i := 30 * 4096; i < 31*4096; i++ {
		b[i] = 0
	}
	if _, err := OpenReFS(memR(b), 0); err == nil || !strings.Contains(err.Error(), "ReFS") {
		t.Fatalf("Fehler erwartet, bekam %v", err)
	}
}

func FuzzReFS(f *testing.F) {
	f.Add([]byte("xxxReFS\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 512 {
			return
		}
		copy(b[3:], "ReFS")
		r, err := OpenReFS(memR(b), 0)
		if err != nil {
			return
		}
		fs, _ := r.List(false, nil)
		for _, e := range fs {
			if e.Size < 1<<20 {
				r.Recover(e, io.Discard)
			}
		}
	})
}

// flipR verfälscht beim Lesen einzelne Bytes (beschädigte Metadaten).
type flipR struct {
	r      ReaderAt
	at     map[int64]byte
	lo, hi int64
}

func (f flipR) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.r.ReadAt(p, off)
	if off+int64(n) < f.lo || off > f.hi {
		return n, err
	}
	for i := 0; i < n; i++ {
		if x, ok := f.at[off+int64(i)]; ok {
			p[i] ^= x
		}
	}
	return n, err
}

// Beschädigte Metadaten dürfen nie zum Absturz oder zu Endlosschleifen führen.
func TestReFSBeschaedigt(t *testing.T) {
	t.Parallel()
	img := loadSparse(t, "refs-3.14")
	var meta []int64
	for b := range img.blk {
		if d := img.blk[b]; string(d[:4]) == "MSB+" || string(d[:4]) == "CHKP" || string(d[:4]) == "SUPB" {
			meta = append(meta, b)
		}
	}
	sort.Slice(meta, func(i, j int) bool { return meta[i] < meta[j] })
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		at := map[int64]byte{}
		lo, hi := int64(1<<62), int64(0)
		for j := 0; j < 1+rnd.Intn(8); j++ {
			o := meta[rnd.Intn(len(meta))]*4096 + int64(rnd.Intn(4*4096))
			at[o] = byte(1 + rnd.Intn(255))
			if o < lo {
				lo = o
			}
			if o > hi {
				hi = o
			}
		}
		r, err := OpenReFS(flipR{img, at, lo, hi}, 0)
		if err != nil {
			continue
		}
		fs, _ := r.List(false, nil)
		for _, e := range fs {
			if e.Size < 8<<20 {
				r.Recover(e, io.Discard)
			}
		}
	}
}
