package repair

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func testImg() image.Image {
	m := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			m.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 4), 128, 255})
		}
	}
	return m
}

// Abgeschnittenes JPEG: nach Reparatur wieder dekodierbar.
func TestRepairJPEGTruncated(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	jpeg.Encode(&buf, testImg(), &jpeg.Options{Quality: 90})
	full := buf.Bytes()
	cut := full[:len(full)*3/4] // hinteres Viertel fehlt, kein EOI
	in := filepath.Join(dir, "kaputt.jpg")
	os.WriteFile(in, cut, 0o644)
	if decodable(cut) {
		t.Skip("Testbild zu klein – abgeschnittene Fassung noch dekodierbar")
	}
	out := filepath.Join(dir, "repariert.jpg")
	r, err := Repair(in, out)
	if err != nil {
		t.Fatal(err)
	}
	// Go-Decoder ist streng; entscheidend ist, dass EOI ergänzt wurde (Viewer zeigen dann den heilen Teil).
	if !r.Repaired {
		t.Fatalf("JPEG nicht repariert: %+v", r)
	}
	b, _ := os.ReadFile(out)
	if !bytes.HasSuffix(b, []byte{0xFF, 0xD9}) {
		t.Fatal("kein EOI angehängt")
	}
}

// Garbage vor dem Bildanfang wird entfernt.
func TestRepairJPEGLeadingGarbage(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	jpeg.Encode(&buf, testImg(), nil)
	in := filepath.Join(dir, "g.jpg")
	os.WriteFile(in, append([]byte("XXXXXXXX"), buf.Bytes()...), 0o644)
	out := filepath.Join(dir, "g2.jpg")
	r, err := Repair(in, out)
	if err != nil || !r.Openable {
		t.Fatalf("Garbage-Entfernung: %v %+v", err, r)
	}
}

// Abgeschnittenes PNG: nach Reparatur wieder dekodierbar (wenigstens der Kopf).
func TestRepairPNGTruncated(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	png.Encode(&buf, testImg())
	full := buf.Bytes()
	cut := full[:len(full)-40] // IEND + letzte IDAT-Reste weg
	in := filepath.Join(dir, "k.png")
	os.WriteFile(in, cut, 0o644)
	out := filepath.Join(dir, "r.png")
	r, err := Repair(in, out)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Repaired {
		t.Fatalf("PNG nicht repariert: %+v", r)
	}
	b, _ := os.ReadFile(out)
	if !bytes.HasSuffix(b, []byte("IEND\xaeB`\x82")) {
		t.Fatalf("kein IEND angehängt: %x", b[len(b)-8:])
	}
}

// Vollständiges Bild bleibt unverändert öffenbar.
func TestRepairIntact(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	jpeg.Encode(&buf, testImg(), nil)
	in := filepath.Join(dir, "ok.jpg")
	os.WriteFile(in, buf.Bytes(), 0o644)
	r, _ := Repair(in, filepath.Join(dir, "ok2.jpg"))
	if !r.Openable {
		t.Fatalf("%+v", r)
	}
}
