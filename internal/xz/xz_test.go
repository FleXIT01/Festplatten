package xz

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
		_, _ = Decode(b, 1<<22)
		_, _ = DecodeLZMA(b, 1<<22)
	})
}
