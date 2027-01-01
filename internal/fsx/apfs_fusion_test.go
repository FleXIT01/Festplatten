package fsx

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"testing"
)

// sparseR ist ein Abbild, von dem nur die Blöcke ungleich null gespeichert sind.
// Die Testabbilder stammen aus .github/workflows/testdaten-fusion.yml: macOS 15
// hat mit „diskutil apfs createContainer -main … -secondary …“ einen echten
// Fusion-Container über zwei Images angelegt und befüllt.
type sparseR struct {
	size int64
	blk  map[int64][]byte
}

func (s *sparseR) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= s.size {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && off+int64(n) < s.size {
		o := off + int64(n)
		b, in := o/4096, o%4096
		c := 4096 - in
		if r := int64(len(p) - n); r < c {
			c = r
		}
		if rest := s.size - o; rest < c {
			c = rest
		}
		if d, ok := s.blk[b]; ok {
			copy(p[n:n+int(c)], d[in:in+c])
		} else {
			for i := range p[n : n+int(c)] {
				p[n+i] = 0
			}
		}
		n += int(c)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func loadSparse(t *testing.T, name string) *sparseR { return loadSparseTB(t, name) }

func loadSparseTB(t testing.TB, name string) *sparseR {
	f, err := os.Open("testdata/" + name + ".sparse.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(zr)
	h := make([]byte, 22)
	if _, err := io.ReadFull(br, h); err != nil || string(h[:10]) != "FPTSPARSE1" {
		t.Fatalf("%s: kein Sparse-Abbild", name)
	}
	s := &sparseR{size: int64(binary.LittleEndian.Uint64(h[10:])), blk: map[int64][]byte{}}
	for i := uint32(0); i < binary.LittleEndian.Uint32(h[18:]); i++ {
		e := make([]byte, 8+4096)
		if _, err := io.ReadFull(br, e); err != nil {
			t.Fatal(err)
		}
		s.blk[int64(binary.LittleEndian.Uint64(e))] = e[8:]
	}
	return s
}

func readSums(t *testing.T, file string) map[string]string {
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(l)
		m[strings.TrimPrefix(f[1], ".")] = f[0]
	}
	return m
}

func TestAPFSFusion(t *testing.T) {
	schnell, langsam := loadSparse(t, "fusion-schnell"), loadSparse(t, "fusion-langsam")
	want := readSums(t, "fusion-pruefsummen.txt")
	defer func(old func() []ReaderAt) { APFSFusionMembers = old }(APFSFusionMembers)

	check := func(t *testing.T, a *APFS, complete bool) {
		files, err := a.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		ok := map[string]bool{}
		for _, f := range files {
			sum, known := want[f.Path]
			if !known || f.Dir {
				continue
			}
			if !complete {
				if f.Size > 0 && !strings.Contains(f.Chance, "Fusion-HDD fehlt") {
					t.Errorf("%s: ohne HDD nicht als fehlend markiert (%q)", f.Path, f.Chance)
				}
				continue
			}
			// APFS liefert auch ältere Copy-on-Write-Stände; einer muss stimmen
			h := sha256.New()
			if f.fs.Recover(f, h) == nil && hex.EncodeToString(h.Sum(nil)) == sum {
				ok[f.Path] = true
			}
		}
		if complete {
			for p := range want {
				if !ok[p] {
					t.Errorf("%s: nicht richtig wiederhergestellt", p)
				}
			}
		}
	}

	t.Run("beide Stufen", func(t *testing.T) {
		APFSFusionMembers = func() []ReaderAt { return []ReaderAt{langsam} }
		a, err := OpenAPFS(schnell, 0)
		if err != nil {
			t.Fatal(err)
		}
		if k := a.Kind(); !strings.Contains(k, "Fusion Drive") || strings.Contains(k, "ohne") {
			t.Errorf("Kind = %q", k)
		}
		check(t, a, true)
	})
	t.Run("HDD als Quelle", func(t *testing.T) {
		APFSFusionMembers = func() []ReaderAt { return []ReaderAt{schnell} }
		a, err := OpenAPFS(langsam, 0)
		if err != nil {
			t.Fatal(err)
		}
		check(t, a, true)
	})
	t.Run("nur HDD", func(t *testing.T) {
		APFSFusionMembers = nil
		if _, err := OpenAPFS(langsam, 0); err == nil || !strings.Contains(err.Error(), "langsame Stufe") {
			t.Fatalf("Fehler erwartet, bekam %v", err)
		}
	})
	t.Run("nur SSD", func(t *testing.T) {
		APFSFusionMembers = nil
		a, err := OpenAPFS(schnell, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(a.Kind(), "ohne HDD-Stufe") {
			t.Errorf("Kind = %q", a.Kind())
		}
		check(t, a, false)
	})
}
