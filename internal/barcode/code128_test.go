package barcode

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestPatterns(t *testing.T) {
	for i, p := range patterns {
		sum := 0
		for _, c := range p {
			sum += int(c - '0')
		}
		if want := map[bool]int{true: 13, false: 11}[i == stop]; sum != want {
			t.Errorf("Muster %d: Breite %d", i, sum)
		}
	}
}

// „Wikipedia“: 104 + 1·55 + 2·73 + 3·75 + 4·73 + 5·80 + 6·69 + 7·68 + 8·73 + 9·65 = 3281, 3281 mod 103 = 88.
func TestChecksum(t *testing.T) {
	m, err := Code128("Wikipedia")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(m); got != 11*(1+9+1)+13 {
		t.Fatalf("%d Module", got)
	}
	// Prüfzeichen steht vor dem Stoppzeichen
	chk := m[len(m)-13-11 : len(m)-13]
	var s strings.Builder
	bar, run := chk[0], 0
	for _, b := range chk {
		if b != bar {
			s.WriteByte(byte('0' + run))
			bar, run = b, 0
		}
		run++
	}
	s.WriteByte(byte('0' + run))
	if s.String() != patterns[88] {
		t.Fatalf("Prüfzeichen %s, erwartet %s (88)", s.String(), patterns[88])
	}
}

// Mit einem unabhängigen Leser (zbar) gegenprüfen: Was fpt druckt, liest ein Scanner wieder.
func TestZbarReadsBack(t *testing.T) {
	testutil.Need(t, "zbarimg")
	const zbar = "zbarimg"
	dir := t.TempDir()
	cases := []string{"INV-2026-0042", "1234567890", "123456789", "AB12345678", "WD-WCC4N1234567", "S3Z9NX0K123456A",
		"x 1234567 y", "12", "A", "0042", "Kunde 7/Raum 3.14", " !\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"}
	for _, c := range cases {
		m, err := Code128(c)
		if err != nil {
			t.Fatalf("%q: %v", c, err)
		}
		const mw, h = 3, 60
		img := image.NewGray(image.Rect(0, 0, (len(m)+2*Quiet)*mw, h))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		for x, b := range m {
			if b {
				for y := 0; y < h; y++ {
					for k := 0; k < mw; k++ {
						img.SetGray((x+Quiet)*mw+k, y, color.Gray{})
					}
				}
			}
		}
		p := filepath.Join(dir, "b.png")
		f, _ := os.Create(p)
		png.Encode(f, img)
		f.Close()
		out, err := exec.Command(zbar, "-q", "--raw", "-Sdisable", "-Scode128.enable", p).Output()
		if err != nil || strings.TrimRight(string(out), "\n") != c {
			t.Errorf("%q: zbar liest %q (%v)", c, out, err)
		}
	}
}

func TestRejects(t *testing.T) {
	for _, s := range []string{"", "Größe", "a\tb", strings.Repeat("x", 81)} {
		if _, err := Code128(s); err == nil {
			t.Errorf("%q angenommen", s)
		}
	}
}
