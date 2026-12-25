package qr

import (
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Jeder erzeugte Code wird von einem unabhängigen Leser (zbarimg) gelesen – alle Versionen 1–10.
func TestDecodeWithZbar(t *testing.T) {
	testutil.Need(t, "zbarimg")
	const zb = "zbarimg"
	dir := t.TempDir()
	seen := map[int]bool{}
	for _, n := range []int{1, 10, 14, 20, 26, 40, 60, 80, 100, 120, 140, 160, 180, 200, 213} {
		s := strings.Repeat("FPT-Zert:ä0123456789", 20)[:n]
		s = strings.ToValidUTF8(s, "")
		if n == 213 {
			s = strings.Repeat("A", n) // volle Kapazität nur ohne UTF-8-Kennung
		}
		c, err := Encode(s)
		if err != nil {
			t.Fatalf("%d Bytes: %v", len(s), err)
		}
		seen[c.Version] = true
		p := filepath.Join(dir, "q.png")
		f, _ := os.Create(p)
		png.Encode(f, c.Image(6))
		f.Close()
		out, err := exec.Command(zb, "--raw", "-q", p).Output()
		if err != nil {
			t.Fatalf("Version %d (%d Bytes): zbarimg liest den Code nicht: %v", c.Version, len(s), err)
		}
		if got := strings.TrimRight(string(out), "\n"); got != s {
			t.Fatalf("Version %d: gelesen %q statt %q", c.Version, got, s)
		}
	}
	for v := 1; v <= 10; v++ {
		if !seen[v] {
			t.Errorf("Version %d nicht geprüft", v)
		}
	}
	if _, err := Encode(strings.Repeat("x", 214)); err == nil {
		t.Error("zu langer Text angenommen")
	}
}

func TestSVGAndTerminal(t *testing.T) {
	c, _ := Encode("https://192.168.1.20:8443/?t=abc")
	if !strings.HasPrefix(c.SVG(100), "<svg") || strings.Count(c.Terminal(), "\n") != (c.Size+4+1)/2 {
		t.Fatal("Ausgabe unvollständig")
	}
}
