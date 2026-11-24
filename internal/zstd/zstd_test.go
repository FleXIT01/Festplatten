package zstd

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func sample(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := []string{"Festplatte ", "Datenrettung ", "btrfs ", "Zstandard ", "aaaaaaaa", "\n", "0123456789", "Synology "}
	var b bytes.Buffer
	for b.Len() < n {
		switch r.Intn(12) {
		case 0:
			b.WriteByte(byte(r.Intn(256)))
		case 1:
			b.WriteString(strconv.Itoa(r.Intn(1000000)))
		default:
			b.WriteString(words[r.Intn(len(words))])
		}
	}
	return b.Bytes()[:n]
}

// Gegen das Referenzwerkzeug: viele Größen und Stufen (Prüfsummen, mehrere Blöcke,
// 4-Stream-Literale, wiederholte Tabellen, RLE- und Roh-Blöcke).
func TestAgainstZstdCLI(t *testing.T) {
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd nicht installiert")
	}
	dir := t.TempDir()
	noise := make([]byte, 70000)
	rand.New(rand.NewSource(1)).Read(noise)
	inputs := [][]byte{[]byte("a"), bytes.Repeat([]byte{0}, 200000), sample(100, 2), sample(5000, 3), sample(131072, 4),
		sample(1<<20, 5), noise, append(sample(50000, 6), noise...)}
	for i, in := range inputs {
		for _, lvl := range []string{"-1", "-3", "-9", "-19", "--fast=5"} {
			for _, extra := range [][]string{nil, {"--no-check"}} {
				src := filepath.Join(dir, "in")
				os.WriteFile(src, in, 0o644)
				args := append([]string{"-q", "-f", lvl, "-o", src + ".zst", src}, extra...)
				if out, err := exec.Command("zstd", args...).CombinedOutput(); err != nil {
					t.Fatalf("zstd: %v %s", err, out)
				}
				comp, _ := os.ReadFile(src + ".zst")
				got, err := Decode(comp, 0)
				if err != nil || !bytes.Equal(got, in) {
					t.Fatalf("Eingabe %d (%d Bytes) Stufe %s %v: %v (%d Bytes)", i, len(in), lvl, extra, err, len(got))
				}
			}
		}
	}
}

func TestVectors(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.zst")
	if len(files) == 0 {
		t.Fatal("keine Testvektoren")
	}
	for _, f := range files {
		comp, _ := os.ReadFile(f)
		want, _ := os.ReadFile(f[:len(f)-4])
		got, err := Decode(comp, 0)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func TestCorrupt(t *testing.T) {
	comp, _ := os.ReadFile("testdata/text.txt.zst")
	bad := append([]byte(nil), comp...)
	bad[len(bad)-1] ^= 0xFF // Prüfsumme
	if _, err := Decode(bad, 0); err == nil {
		t.Fatal("falsche Prüfsumme nicht erkannt")
	}
	if _, err := Decode(comp, 10); err == nil {
		t.Fatal("Größengrenze nicht beachtet")
	}
	for i := 0; i < len(comp); i += 7 { // Einzelbytefehler: nie Absturz
		b := append([]byte(nil), comp...)
		b[i] ^= 0x5A
		_, _ = Decode(b, 1<<22)
	}
}

func TestXXH64(t *testing.T) {
	for in, want := range map[string]uint64{"": 0xEF46DB3751D8E999, "a": 0xD24EC4F1A98C6E5B, "abc": 0x44BC2CF5AD770999} {
		if got := xxh64([]byte(in)); got != want {
			t.Fatalf("xxh64(%q) = %x", in, got)
		}
	}
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.zst")
	for _, fn := range files {
		b, _ := os.ReadFile(fn)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) { _, _ = Decode(b, 1<<22) })
}
