package lzfse

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func sample(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := []string{"Festplatte ", "Datenrettung ", "APFS ", "Komprimierung ", "aaaa", "\n", "0123456789", "LZFSE "}
	var b bytes.Buffer
	for b.Len() < n {
		if r.Intn(10) == 0 {
			b.WriteByte(byte(r.Intn(256)))
		} else {
			b.WriteString(words[r.Intn(len(words))])
		}
	}
	return b.Bytes()[:n]
}

// Gegen den Referenz-Encoder (Paket lzfse) – deckt bvx2, bvxn und bvx- ab.
func TestAgainstReferenceEncoder(t *testing.T) {
	if _, err := exec.LookPath("lzfse"); err != nil {
		t.Skip("lzfse-Werkzeug nicht installiert")
	}
	dir := t.TempDir()
	r := rand.New(rand.NewSource(7))
	cases := [][]byte{[]byte("a"), sample(100, 1), sample(4000, 2), sample(70000, 3), sample(1<<20, 4), bytes.Repeat([]byte{0}, 300000)}
	noise := make([]byte, 50000)
	r.Read(noise)
	cases = append(cases, noise)
	for i, c := range cases {
		in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out")
		os.WriteFile(in, c, 0o644)
		if b, err := exec.Command("lzfse", "-encode", "-i", in, "-o", out).CombinedOutput(); err != nil {
			t.Fatalf("encode: %v %s", err, b)
		}
		comp, _ := os.ReadFile(out)
		got, err := Decode(comp, len(c))
		if err != nil || !bytes.Equal(got, c) {
			t.Fatalf("Fall %d (%d Bytes, Magic %q): %v, %d Bytes", i, len(c), comp[:min4(len(comp))], err, len(got))
		}
	}
}

func min4(n int) int {
	if n < 4 {
		return n
	}
	return 4
}

func TestTestdataVectors(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.lzfse")
	if len(files) == 0 {
		t.Fatal("keine Testvektoren")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		want, err := os.ReadFile(f[:len(f)-6])
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(comp, 0)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func TestLZVNHandmade(t *testing.T) {
	// sml_l "abc", sml_d L=0 M=3 D=3, eos
	src := []byte{0xE3, 'a', 'b', 'c', 0x00, 0x03, 0x06, 0, 0, 0, 0, 0, 0, 0}
	got, err := DecodeLZVN(src, 6)
	if err != nil || string(got) != "abcabc" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := DecodeLZVN([]byte{0x00, 0x05, 0x06}, 3); err == nil {
		t.Fatal("ungültige Distanz akzeptiert")
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.lzfse")
	for _, fn := range files {
		b, _ := os.ReadFile(fn)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = Decode(b, 0)
		_, _ = DecodeLZVN(b, 1<<16)
	})
}
