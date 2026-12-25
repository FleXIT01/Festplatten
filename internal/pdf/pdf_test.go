package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// sample: zwei Seiten mit allem, was Zertifikate und Berichte verwenden.
func sample(t *testing.T) *Doc {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	m.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255}) // rot; daneben durchsichtig
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	d := New("Löschzertifikat – Łódź (1)")
	d.Color(0, 0, 0)
	d.Text(50, 50, Helvetica, 12, "Größe: 5 €, „geprüft“ – (Klammer) \\ Ende")
	d.Text(50, 70, HelveticaBold, 12, "Zażółć gęślą jaźń")
	d.Text(50, 90, Courier, 10, "✔ fertig → ≤ 3 日")
	d.Line(50, 100, 200, 100, 1, 0.5)
	d.Rect(50, 110, 20, 20)
	if err := d.Image(b.Bytes(), 50, 200, 40, 20); err != nil {
		t.Fatal(err)
	}
	d.AddPage()
	d.Text(50, 50, Helvetica, 12, "Seite zwei")
	return d
}

// Jeder Eintrag im Inhaltsverzeichnis der Datei zeigt genau auf sein Objekt, und jede angegebene Länge stimmt.
func TestStruktur(t *testing.T) {
	b := sample(t).Bytes()
	m := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("Dateiende fehlt")
	}
	at, _ := strconv.Atoi(string(m[1]))
	lines := strings.Split(string(b[at:]), "\n")
	var n int
	if _, err := fmt.Sscanf(lines[1], "0 %d", &n); err != nil || lines[0] != "xref" || n != 12 {
		t.Fatalf("xref: %q %q", lines[0], lines[1])
	}
	for i := 1; i < n; i++ {
		off, _ := strconv.Atoi(lines[2+i][:10])
		if len(lines[2+i]) != 19 || !bytes.HasPrefix(b[off:], []byte(fmt.Sprintf("%d 0 obj\n", i))) {
			t.Errorf("Objekt %d steht nicht bei %d", i, off)
		}
	}
	streams := regexp.MustCompile(`/Length (\d+)[^>]*>>\nstream\n`).FindAllSubmatchIndex(b, -1)
	if len(streams) != 3 {
		t.Fatalf("%d Datenströme", len(streams))
	}
	for _, s := range streams {
		l, _ := strconv.Atoi(string(b[s[2]:s[3]]))
		if !bytes.HasPrefix(b[s[1]+l:], []byte("\nendstream\n")) {
			t.Errorf("Länge %d stimmt nicht", l)
		}
	}
}

// Durchsichtige Stellen eines Logos werden weiß, nicht schwarz.
func TestLogoDurchsichtig(t *testing.T) {
	r, err := zlib.NewReader(bytes.NewReader(sample(t).images[0].data))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	if want := []byte{255, 0, 0, 255, 255, 255}; !bytes.Equal(got, want) {
		t.Fatalf("Bildpunkte %v, erwartet %v", got, want)
	}
	if err := New("x").Image([]byte("kein Bild"), 0, 0, 1, 1); err == nil {
		t.Fatal("kaputtes Bild nicht gemeldet")
	}
}

// Ein fremdes Programm liest Text und Titel richtig.
func TestLesbar(t *testing.T) {
	testutil.Need(t, "pdftotext", "pdfinfo")
	f := filepath.Join(t.TempDir(), "x.pdf")
	if err := os.WriteFile(f, sample(t).Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return string(out)
	}
	txt := run("pdftotext", "-layout", "-enc", "UTF-8", f, "-")
	for _, want := range []string{"Größe: 5 €, „geprüft“ – (Klammer) \\ Ende", "Zażółć gęślą jaźń", "OK fertig -> <= 3 ?", "Seite zwei"} {
		if !strings.Contains(txt, want) {
			t.Errorf("Text %q fehlt:\n%s", want, txt)
		}
	}
	info := run("pdfinfo", "-enc", "UTF-8", f)
	if !strings.Contains(info, "Löschzertifikat – Łódź (1)") || !regexp.MustCompile(`Pages: +2`).MatchString(info) {
		t.Errorf("Angaben falsch:\n%s", info)
	}
}

func TestWrap(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"kurz", 10, "kurz"},
		{"eins zwei drei", 9, "eins zwei|drei"},
		{"ohneleerzeichen", 5, "ohnel|eerze|ichen"},
		{"a\n\nb", 5, "a||b"},
		{"äöüäöü", 3, "äöü|äöü"},
	} {
		if got := strings.Join(Wrap(tc.in, tc.n), "|"); got != tc.want {
			t.Errorf("Wrap(%q, %d) = %q, erwartet %q", tc.in, tc.n, got, tc.want)
		}
	}
}
