package carve

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type memX []byte

func (m memX) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, nil
	}
	return copy(p, m[off:]), nil
}

// findFmt liefert das Format mit der Endung ext.
func findFmt(ext string) *Format {
	for i := range Formats {
		if Formats[i].Ext == ext {
			return &Formats[i]
		}
	}
	return nil
}

// Exakte Carving-Länge gegen echte Werkzeuge: komprimiere, bette in Rohdaten ein, carve,
// prüfe dass die gemeldete Länge genau die Kompressdatei ist (und sie sich entpacken lässt).
func TestExactLengthVsTools(t *testing.T) {
	payload := bytes.Repeat([]byte("Die schnelle braune Katze springt 0123456789\n"), 5000)
	cases := []struct {
		ext, tool string
		args      []string
	}{
		{"xz", "xz", []string{"-9", "-c"}},
		{"zst", "zstd", []string{"-19", "-c"}},
		{"bz2", "bzip2", []string{"-9", "-c"}},
	}
	for _, c := range cases {
		t.Run(c.ext, func(t *testing.T) {
			if _, err := exec.LookPath(c.tool); err != nil {
				t.Skipf("%s fehlt", c.tool)
			}
			cmd := exec.Command(c.tool, c.args...)
			cmd.Stdin = bytes.NewReader(payload)
			comp, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v", c.tool, err)
			}
			// Rohdaten: Müll + Kompressdatei + Müll
			dir := t.TempDir()
			var buf bytes.Buffer
			buf.Write(bytes.Repeat([]byte{0x55}, 4096))
			start := int64(buf.Len())
			buf.Write(comp)
			buf.Write(bytes.Repeat([]byte{0xAA}, 8192))
			f := findFmt(c.ext)
			if f == nil {
				t.Fatalf("kein Format %s", c.ext)
			}
			l, kind := SafeLength(f, memX(buf.Bytes()), start, int64(buf.Len())-start)
			if l != int64(len(comp)) {
				t.Fatalf("%s: Länge %d, erwartet %d (kind=%s)", c.ext, l, len(comp), kind)
			}
			// extrahierte Bytes müssen sich mit dem echten Werkzeug entpacken lassen
			out := filepath.Join(dir, "x."+c.ext)
			os.WriteFile(out, buf.Bytes()[start:start+l], 0o644)
			dec := exec.Command(c.tool, "-d", "-c", out)
			got, err := dec.Output()
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("%s: extrahierte Datei entpackt nicht korrekt (%v, %d Bytes)", c.ext, err, len(got))
			}
		})
	}
}
