package xz

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestMeasure: Die Länge aus dem Aufbau stimmt auf das Byte mit dem überein, was das echte Werkzeug geschrieben hat, auch mit
// fremden Daten dahinter, mit mehreren Strömen und wenn das Ende fehlt.
func TestMeasure(t *testing.T) {
	var all []byte
	files, _ := filepath.Glob("testdata/*.xz")
	if len(files) == 0 {
		t.Fatal("keine Testdaten")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
		measure(t, f, b)
	}
	measure(t, "alle hintereinander", all)
	if _, err := exec.LookPath("xz"); err != nil {
		t.Log("xz fehlt: nur gespeicherte Beispiele geprüft")
		return
	}
	src, _ := os.ReadFile("xz.go")
	src = append(bytes.Repeat(src, 40), make([]byte, 3<<20)...)
	for _, args := range [][]string{{"-1"}, {"-9"}, {"--check=sha256"}, {"--x86", "--lzma2"}, {"-T2", "--block-size=300000"}} {
		c := exec.Command("xz", append(args, "-c")...)
		c.Stdin = bytes.NewReader(src)
		b, err := c.Output()
		if err != nil {
			t.Fatal(args, err)
		}
		measure(t, args[0], b)
		if _, raw := Measure(bytes.NewReader(b), 0, int64(len(b))); raw < int64(len(src)) {
			t.Errorf("%v: entpackt %d, mindestens %d erwartet", args, raw, len(src))
		}
	}
}

func measure(t *testing.T, name string, b []byte) {
	t.Helper()
	img := append(append(make([]byte, 7), b...), bytes.Repeat([]byte{0, 0, 0, 0, 1, 2}, 50)...)
	if n, _ := Measure(bytes.NewReader(img), 7, int64(len(img)-7)); n != int64(len(b)) {
		t.Errorf("%s: Länge %d, erwartet %d", name, n, len(b))
	}
	if n, _ := Measure(bytes.NewReader(b), 0, int64(len(b)-1)); n >= int64(len(b)) {
		t.Errorf("%s: abgeschnitten trotzdem %d", name, n)
	}
}

// FuzzMeasure: nie ein Absturz, nie über das Ende hinaus, und was sich entpacken lässt, ist gleich lang.
func FuzzMeasure(f *testing.F) {
	files, _ := filepath.Glob("testdata/klein*.xz")
	for _, fn := range files {
		b, _ := os.ReadFile(fn)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		n, raw := Measure(bytes.NewReader(b), 0, int64(len(b)))
		if n < 0 || n > int64(len(b)) || raw < 0 {
			t.Fatal(n, raw)
		}
		if n > 0 && raw < 1<<20 {
			if k, err := StreamLen(b[:n]); err == nil && int64(k) != n {
				t.Fatalf("Aufbau %d, entpackt %d", n, k)
			}
		}
	})
}
