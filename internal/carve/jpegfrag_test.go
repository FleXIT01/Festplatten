package carve

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// fotoJPEG erzeugt ein fotoähnliches Bild (Verläufe + Rauschen) mit dem Go-Encoder.
func fotoJPEG(t *testing.T, w, h int, seed uint32) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	s := seed
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s = s*1664525 + 1013904223
			n := int(s>>27) - 16
			r := 128 + 100*math.Sin(float64(x+int(seed%97))/37) + float64(n)
			g := 128 + 90*math.Cos(float64(y)/23+float64(x)/91) + float64(n)
			b := 128 + 80*math.Sin(float64(x*y)/5000) + float64(n)
			img.Set(x, y, color.RGBA{clamp8(r), clamp8(g), clamp8(b), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func clamp8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func TestJPEGFragments(t *testing.T) {
	a := fotoJPEG(t, 1024, 768, 1)
	decoy := fotoJPEG(t, 1024, 768, 2) // gleiche Tabellen wie a (wie zwei Fotos derselben Kamera)
	rst, err := os.ReadFile(filepath.Join("testdata", "jpeg", "rst-camera.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	const MB = 1 << 20
	k := func(n int64) int64 { return n * 16 << 10 }
	na, nr := int64(len(a)), int64(len(rst))
	if na < k(8) || nr < k(4) {
		t.Fatalf("Testbilder zu klein: %d, %d", na, nr)
	}
	// am Stück: Prüfer bis zum Ende
	if _, whole, mcus, _, err := jpegCheck(newWindow(bytes.NewReader(a), na).at); err != nil || !whole || mcus == 0 {
		t.Fatalf("Prüfer erkennt heiles JPEG nicht: %v %v", whole, err)
	}
	if l, whole, _, _, err := jpegCheck(newWindow(bytes.NewReader(rst), nr).at); err != nil || !whole || l.ri == 0 {
		t.Fatalf("Prüfer erkennt heiles JPEG mit Neustartmarken nicht: %v %v", whole, err)
	}
	cases := []struct {
		name  string
		file  []byte
		parts []fragPart
		disk0 int64
		class string
	}{
		{"ohne Neustartmarken, 4 Stücke, Zufall dazwischen", a, []fragPart{
			{a, 0, k(3), 1 * MB}, {a, k(3), k(5), 2 * MB}, {a, k(5), k(8), 3*MB + k(1)}, {a, k(8), na, 1*MB + k(10)},
		}, 1 * MB, ""},
		{"ohne Neustartmarken, fremdes Foto gleicher Kamera in der Lücke", a, []fragPart{
			{decoy, 0, int64(len(decoy)), 1*MB + k(4)},
			{a, 0, k(4), 1 * MB}, {a, k(4), na, 3 * MB},
		}, 1 * MB, ""},
		{"mit Neustartmarken, 3 Stücke + fremdes Foto", rst, []fragPart{
			{decoy, 0, int64(len(decoy)), 1*MB + k(2)},
			{rst, 0, k(2), 1 * MB}, {rst, k(2), k(4), 2*MB + k(3)}, {rst, k(4), nr, 512 << 10},
		}, 1 * MB, ClassReconstructed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := buildFragDisk(t, 4*MB, 5, tc.parts)
			src := bytes.NewReader(img)
			r, ok := reassembleJPEG(src, int64(len(img)), tc.disk0, fragOpts{Window: 4 * MB}, nil)
			if !ok {
				t.Fatal("nicht zusammengesetzt")
			}
			got := make([]byte, r.m.size)
			(&fragReader{src, r.m}).ReadAt(got, 0)
			if sha256.Sum256(got) != sha256.Sum256(tc.file) {
				t.Fatalf("Ergebnis weicht ab (%d statt %d Byte): %v", len(got), len(tc.file), r.m.ext)
			}
			if tc.class != "" && r.class() != tc.class {
				t.Errorf("Klasse %s, erwartet %s", r.class(), tc.class)
			}
			t.Logf("%s – %s", r.class(), r.proof)
		})
	}
}
