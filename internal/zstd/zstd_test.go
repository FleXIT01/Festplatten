package zstd

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := Decode(b, 1<<22)
		var w capWriter
		serr := DecodeTo(&w, bytes.NewReader(b))
		if err == nil && serr == nil && !bytes.Equal(got, w.b) {
			t.Fatal("Decode und DecodeTo liefern verschiedene Daten")
		}
	})
}

type capWriter struct{ b []byte }

func (w *capWriter) Write(p []byte) (int, error) {
	if len(w.b)+len(p) > 1<<22 {
		return 0, io.ErrShortWrite
	}
	w.b = append(w.b, p...)
	return len(p), nil
}

// Fortlaufendes XXH64 in beliebigen Stücken = XXH64 am Stück.
func TestXXH64Stream(t *testing.T) {
	data := sample(5000, 9)
	for _, step := range []int{1, 3, 31, 32, 33, 100, 5000} {
		for _, n := range []int{0, 1, 31, 32, 33, 64, 65, 1000, 5000} {
			var d xxh64Digest
			d.reset()
			for i := 0; i < n; i += step {
				j := i + step
				if j > n {
					j = n
				}
				d.write(data[i:j])
			}
			if d.sum() != xxh64(data[:n]) {
				t.Fatalf("Länge %d, Schritt %d: falsch", n, step)
			}
		}
	}
}

// Streamender Decoder gegen zstd: große Fenster-Überschreitung, mehrere Frames,
// überspringbare Frames, Prüfsummen; Beschädigungen werden erkannt.
func TestStreamAgainstZstdCLI(t *testing.T) {
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd nicht installiert")
	}
	dir := t.TempDir()
	noise := make([]byte, 70000)
	rand.New(rand.NewSource(1)).Read(noise)
	big := append(sample(12<<20, 7), noise...)
	inputs := [][]byte{[]byte("a"), sample(5000, 3), noise, big, bytes.Repeat([]byte("xy"), 4<<20)}
	for i, in := range inputs {
		for _, args := range [][]string{{"-1"}, {"-3", "--no-check"}, {"-19"}, {"--long=20", "-3"}, {"-3", "--content-size"}, {"-3", "--no-content-size"}} {
			if len(in) > 1<<20 && args[0] == "-19" {
				continue
			}
			src := filepath.Join(dir, "in")
			os.WriteFile(src, in, 0o644)
			// Fenster klein halten (wlog 20 = 1 MiB), damit das Abschneiden geprüft wird.
			cargs := append([]string{"-q", "-f", "--zstd=wlog=20", "-o", src + ".zst", src}, args...)
			if out, err := exec.Command("zstd", cargs...).CombinedOutput(); err != nil {
				t.Fatalf("zstd: %v %s", err, out)
			}
			comp, _ := os.ReadFile(src + ".zst")
			want := in
			if i == 1 { // zwei Frames + überspringbarer Frame dazwischen
				skip := []byte{0x50, 0x2A, 0x4D, 0x18, 3, 0, 0, 0, 1, 2, 3}
				comp = append(append(append([]byte{}, comp...), skip...), comp...)
				want = append(append([]byte{}, in...), in...)
			}
			got, err := io.ReadAll(NewReader(bytes.NewReader(comp)))
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("Eingabe %d %v: %v (%d/%d Bytes)", i, args, err, len(got), len(want))
			}
			if len(in) > 1<<20 {
				bad := append([]byte{}, comp...)
				bad[len(bad)/2] ^= 0x10
				if _, err := io.ReadAll(NewReader(bytes.NewReader(bad))); err == nil && !strings.Contains(strings.Join(args, " "), "--no-check") {
					t.Fatalf("Eingabe %d %v: Beschädigung nicht erkannt", i, args)
				}
				if _, err := io.ReadAll(NewReader(bytes.NewReader(comp[:len(comp)-3]))); err == nil {
					t.Fatalf("Eingabe %d %v: abgeschnitten nicht erkannt", i, args)
				}
			}
		}
	}
}
