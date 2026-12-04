package carve

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// TestBifragmentJPEG baut ein echtes JPEG, zerlegt seinen Entropiestrom an einer Blockgrenze
// in zwei Bruchstücke mit einer Lücke voll fremder Daten dazwischen und stellt es wieder her.
func TestBifragmentJPEG(t *testing.T) {
	const W, H = 512, 384
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	seed := uint32(12345)
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			seed = seed*1664525 + 1013904223 // unruhig, damit der Strom mehrere Blöcke füllt
			img.Set(x, y, color.RGBA{uint8(seed >> 8), uint8(seed >> 16), uint8(seed >> 24), 255})
		}
	}
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	orig := jb.Bytes()
	if len(orig) < 6000 {
		t.Fatalf("Test-JPEG zu klein (%d Byte) – Bruchstücke lägen in einem Block", len(orig))
	}
	const block = 4096
	// Platte: [Bruchstück1 bis Blockgrenze][Lücke: fremde Daten][Bruchstück2][Nachlauf].
	split := int64(block) // erste Blockgrenze
	gap := make([]byte, 3*block)
	for i := range gap {
		gap[i] = byte(i*7 + 1)
	}
	var disk bytes.Buffer
	disk.Write(orig[:split])
	disk.Write(gap)
	disk.Write(orig[split:])
	disk.Write(bytes.Repeat([]byte{0x55}, block))
	src := bytes.NewReader(disk.Bytes())

	out, ok := recoverBifragmentJPEG(src, 0, int64(disk.Len()), biOptions{Block: block}, nil)
	if !ok {
		t.Fatal("Bruchstücke nicht wiederhergestellt")
	}
	got, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("Ergebnis dekodiert nicht: %v", err)
	}
	if got.Bounds().Dx() != W || got.Bounds().Dy() != H {
		t.Fatalf("falsche Maße: %v", got.Bounds())
	}
	want, _ := jpeg.Decode(bytes.NewReader(orig))
	if !bytes.Equal(toGray(got), toGray(want)) {
		t.Fatal("wiederhergestelltes Bild weicht vom Original ab")
	}
}

func toGray(img image.Image) []byte {
	b := img.Bounds()
	out := make([]byte, 0, b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			out = append(out, byte((r+g+bl)/3>>8))
		}
	}
	return out
}
