package carve

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// diffBlocks zählt 16×16-Felder, in denen sich zwei Bilder unterscheiden.
func diffBlocks(a, b image.Image) (diff, total int) {
	r := a.Bounds()
	for by := r.Min.Y; by < r.Max.Y; by += 16 {
		for bx := r.Min.X; bx < r.Max.X; bx += 16 {
			total++
		cell:
			for y := by; y < by+16 && y < r.Max.Y; y++ {
				for x := bx; x < bx+16 && x < r.Max.X; x++ {
					r1, g1, b1, _ := a.At(x, y).RGBA()
					r2, g2, b2, _ := b.At(x, y).RGBA()
					if r1 != r2 || g1 != g2 || b1 != b2 {
						diff++
						break cell
					}
				}
			}
		}
	}
	return
}

// TestResyncJPEG: Ein Kamerabild mit Neustartmarken wird an mehreren Stellen zerstört (Bytes
// überschrieben, eine Marke vernichtet, Ende abgeschnitten). Der Go-Dekoder lehnt es ab; nach der
// Teilrettung ist es lesbar, und alle unbeschädigten Abschnitte sind pixelgenau wie im Original.
func TestResyncJPEG(t *testing.T) {
	orig, err := os.ReadFile(filepath.Join("testdata", "jpeg", "rst-camera.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := jpeg.Decode(bytes.NewReader(orig))
	if err != nil {
		t.Fatal(err)
	}
	l, _ := parseJPEGHead(func(off int64, n int) []byte { return orig[off : off+int64(n)] })
	t.Logf("%d×%d, %d MCUs, Neustart alle %d", l.w, l.h, l.total, l.ri)

	t.Run("unbeschädigt bleibt bitgleich", func(t *testing.T) {
		out, r, err := ResyncJPEG(orig)
		if err != nil || r.Bad != 0 || !bytes.Equal(out, orig) {
			t.Fatalf("err %v, bad %v, gleich %v", err, r, bytes.Equal(out, orig))
		}
	})

	t.Run("mit Neustartmarken", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		rnd := rand.New(rand.NewSource(3))
		// 1) Bytes mitten im Bild überschreiben
		p := len(bad) * 2 / 5
		rnd.Read(bad[p : p+200])
		// 2) eine Marke vernichten
		var marks []int
		for i := int(l.scan); i+1 < len(bad); i++ {
			if bad[i] == 0xFF && bad[i+1] >= 0xD0 && bad[i+1] <= 0xD7 {
				marks = append(marks, i)
			}
		}
		m := marks[len(marks)*3/4]
		bad[m], bad[m+1] = 0x12, 0x34
		// 3) Ende abschneiden
		bad = bad[:len(bad)-3000]
		if _, err := jpeg.Decode(bytes.NewReader(bad)); err == nil {
			t.Fatal("beschädigtes Bild noch lesbar – Test prüft nichts")
		}
		out, r, err := ResyncJPEG(bad)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		d, tot := diffBlocks(ref, img)
		t.Logf("%d von %d Abschnitten grau ersetzt; %d von %d Bildfeldern weichen ab", r.Bad, r.Sections, d, tot)
		if r.Bad == 0 || r.Bad > 8 {
			t.Fatalf("%d Abschnitte ersetzt", r.Bad)
		}
		// jeder ersetzte Abschnitt umfasst ri MCUs (hier 16×16 Pixel je MCU): mehr darf nicht abweichen
		if d > r.Bad*l.ri {
			t.Fatalf("%d Felder weichen ab, höchstens %d erlaubt", d, r.Bad*l.ri)
		}
	})

	t.Run("ohne Neustartmarken abgeschnitten", func(t *testing.T) {
		a := fotoJPEG(t, 640, 480, 9)
		ra, _ := jpeg.Decode(bytes.NewReader(a))
		cut := a[:len(a)*6/10]
		if _, err := jpeg.Decode(bytes.NewReader(cut)); err == nil {
			t.Fatal("abgeschnittenes Bild lesbar")
		}
		out, r, err := ResyncJPEG(cut)
		if err != nil {
			t.Fatal(err)
		}
		img, _ := jpeg.Decode(bytes.NewReader(out))
		d, tot := diffBlocks(ra, img)
		t.Logf("grau ab MCU %d von %d; %d von %d Feldern weichen ab", r.GrayFrom, r.MCUs, d, tot)
		if r.GrayFrom < r.MCUs/3 || d > tot-r.GrayFrom+1 {
			t.Fatalf("grau ab %d, %d Felder abweichend", r.GrayFrom, d)
		}
	})
}
