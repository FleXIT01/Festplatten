package xz

import (
	"bytes"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func sample(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	words := []string{"Festplatte ", "DMG ", "Apple ", "LZMA ", "aaaaaaa", "\n", "0123456789"}
	var b bytes.Buffer
	for b.Len() < n {
		switch r.Intn(10) {
		case 0:
			b.WriteByte(byte(r.Intn(256)))
		case 1:
			b.WriteString(strconv.Itoa(r.Intn(100000)))
		default:
			b.WriteString(words[r.Intn(len(words))])
		}
	}
	return b.Bytes()[:n]
}

// Gegen xz-utils: alle Stufen, Prüfsummenarten, Mehrfach-Streams, Blöcke, .lzma.
func TestAgainstXZ(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz nicht installiert")
	}
	dir := t.TempDir()
	noise := make([]byte, 80000)
	rand.New(rand.NewSource(3)).Read(noise)
	inputs := [][]byte{[]byte("x"), sample(300, 1), sample(70000, 2), sample(3<<20, 3), noise, bytes.Repeat([]byte("ab"), 500000)}
	for i, in := range inputs {
		src := filepath.Join(dir, "in")
		os.WriteFile(src, in, 0o644)
		for _, args := range [][]string{{"-0"}, {"-6"}, {"-9e"}, {"--check=crc32"}, {"--check=sha256"}, {"--check=none"},
			{"--block-size=65536"}, {"--lzma2=lc=0,lp=2,pb=0"}, {"--lzma2=lc=4,lp=0,pb=4"}, {"--format=lzma"}} {
			out, err := exec.Command("xz", append([]string{"-c", "-T1"}, append(args, src)...)...).Output()
			if err != nil {
				t.Fatalf("xz %v: %v", args, err)
			}
			var got []byte
			if args[0] == "--format=lzma" {
				got, err = DecodeLZMA(out, 0)
			} else {
				got, err = Decode(out, 0)
			}
			if err != nil || !bytes.Equal(got, in) {
				t.Fatalf("Eingabe %d %v: %v (%d/%d Bytes)", i, args, err, len(got), len(in))
			}
		}
	}
}

func TestVectors(t *testing.T) {
	want, _ := os.ReadFile("testdata/text.txt")
	for _, f := range []string{"testdata/text.txt.xz", "testdata/text-sha.txt.xz"} {
		b, _ := os.ReadFile(f)
		got, err := Decode(b, 0)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %v", f, err)
		}
		// zwei Streams mit Auffüllung
		two := append(append(append([]byte(nil), b...), 0, 0, 0, 0), b...)
		got, err = Decode(two, 0)
		if err != nil || !bytes.Equal(got, append(append([]byte(nil), want...), want...)) {
			t.Fatalf("%s doppelt: %v", f, err)
		}
		bad := append([]byte(nil), b...)
		bad[len(bad)/2] ^= 0x40
		if _, err := Decode(bad, 0); err == nil {
			t.Fatalf("%s: Beschädigung nicht erkannt", f)
		}
	}
	b, _ := os.ReadFile("testdata/text.txt.lzma")
	got, err := DecodeLZMA(b, 0)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf(".lzma: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	for _, n := range []string{"testdata/klein.txt.xz", "testdata/klein.txt.lzma"} { // kleine Startdaten: effizientes Fuzzing
		b, _ := os.ReadFile(n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := Decode(b, 1<<22)
		_, _ = DecodeLZMA(b, 1<<22)
		// Streamender Decoder: nie Panik, und bei gültigen Daten dasselbe Ergebnis.
		var w capWriter
		serr := DecodeTo(&w, bytes.NewReader(b))
		if err == nil && serr == nil && !bytes.Equal(got, w.b) {
			t.Fatalf("Decode und DecodeTo liefern verschiedene Daten")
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

// Streamender Decoder gegen xz-utils: gleiche Ausgabe wie Decode, auch über die
// Wörterbuchgrenze hinaus, mit mehreren Streams, Auffüllung und kleinen Schreibpuffern.
func TestStreamAgainstXZ(t *testing.T) {
	if _, err := exec.LookPath("xz"); err != nil {
		t.Skip("xz nicht installiert")
	}
	old := posLimit
	posLimit = 3 << 20 // Positions-Zurücksetzen auch im Test auslösen
	defer func() { posLimit = old }()
	dir := t.TempDir()
	noise := make([]byte, 80000)
	rand.New(rand.NewSource(3)).Read(noise)
	big := append(sample(9<<20, 4), noise...)
	far := make([]byte, 600<<10) // weite Rückverweise (600 KiB) über die Abschneidegrenze hinweg
	rand.New(rand.NewSource(5)).Read(far)
	inputs := [][]byte{[]byte("x"), sample(300, 1), sample(70000, 2), noise, big, bytes.Repeat([]byte("ab"), 3000000), bytes.Repeat(far, 6)}
	for i, in := range inputs {
		src := filepath.Join(dir, "in")
		os.WriteFile(src, in, 0o644)
		for _, args := range [][]string{{"-0"}, {"-6"}, {"--check=crc32"}, {"--check=sha256"}, {"--check=none"},
			{"--block-size=65536"}, {"--lzma2=dict=4KiB"}, {"--lzma2=lc=0,lp=2,pb=0"}, {"--lzma2=lc=4,lp=0,pb=4"}, {"--lzma2=dict=256KiB,lc=0,lp=2,pb=2"}, {"--lzma2=dict=1MiB"}} {
			if len(in) > 1<<20 && args[0] != "-0" && args[0] != "--lzma2=dict=4KiB" && args[0] != "--check=sha256" && args[0] != "--lzma2=dict=256KiB,lc=0,lp=2,pb=2" && args[0] != "--lzma2=dict=1MiB" {
				continue // große Eingaben nur mit wenigen Varianten (Laufzeit)
			}
			out, err := exec.Command("xz", append([]string{"-c", "-T1"}, append(args, src)...)...).Output()
			if err != nil {
				t.Fatalf("xz %v: %v", args, err)
			}
			if i == 2 { // zweiter Stream mit Auffüllung dahinter
				out = append(append(out, 0, 0, 0, 0), out...)
				in = append(append([]byte{}, in...), in...)
			}
			if sz, err := Size(bytes.NewReader(out), int64(len(out))); err != nil || sz != int64(len(in)) {
				t.Fatalf("Eingabe %d %v: Size = %d, %v (erwartet %d)", i, args, sz, err, len(in))
			}
			got, err := io.ReadAll(NewReader(bytes.NewReader(out)))
			if err != nil || !bytes.Equal(got, in) {
				t.Fatalf("Eingabe %d %v: %v (%d/%d Bytes)", i, args, err, len(got), len(in))
			}
			if i == 2 {
				in = in[:len(in)/2]
			}
		}
	}
}

// Beschädigungen müssen als Fehler auffallen, nie als stille Falschdaten.
func TestStreamCorrupt(t *testing.T) {
	b, err := os.ReadFile("testdata/text.txt.xz")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("testdata/text.txt")
	for _, pos := range []int{0, 7, 13, 40, len(b) / 2, len(b) - 30, len(b) - 9, len(b) - 2} {
		c := append([]byte{}, b...)
		c[pos] ^= 0x41
		got, err := io.ReadAll(NewReader(bytes.NewReader(c)))
		if err == nil && !bytes.Equal(got, want) {
			t.Fatalf("Byte %d: Falschdaten ohne Fehler", pos)
		}
		if err == nil {
			t.Fatalf("Byte %d: Beschädigung nicht erkannt", pos)
		}
	}
	if _, err := io.ReadAll(NewReader(bytes.NewReader(b[:len(b)-5]))); err == nil {
		t.Fatal("abgeschnittene Datei nicht erkannt")
	}
	if _, err := Size(bytes.NewReader(b[:len(b)-5]), int64(len(b)-5)); err == nil {
		t.Fatal("Size: abgeschnittene Datei nicht erkannt")
	}
	if _, err := Size(bytes.NewReader(want), int64(len(want))); err == nil {
		t.Fatal("Size: Nicht-xz nicht erkannt")
	}
	// Close bricht ab, ohne hängenzubleiben.
	r := NewReader(bytes.NewReader(b))
	var one [1]byte
	r.Read(one[:])
	r.Close()
}
