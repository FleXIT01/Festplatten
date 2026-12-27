package app

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt repair: abgeschnittenes JPEG in einem Ordner bekommt seine Abschlussmarke.
func TestRepairCommand(t *testing.T) {
	dir := t.TempDir()
	m := image.NewRGBA(image.Rect(0, 0, 80, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 80; x++ {
			m.Set(x, y, color.RGBA{uint8(x), uint8(y), 64, 255})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, m, &jpeg.Options{Quality: 92})
	os.WriteFile(filepath.Join(dir, "a.jpg"), buf.Bytes()[:buf.Len()*2/3], 0o644)
	os.WriteFile(filepath.Join(dir, "notiz.txt"), []byte("kein Bild"), 0o644)
	out := filepath.Join(dir, "rep")
	o := mustOK(t, "repair", dir, "--out", out)
	if !strings.Contains(o, "repariert") {
		t.Fatalf("%s", o)
	}
	b, err := os.ReadFile(filepath.Join(out, "a.jpg"))
	if err != nil || !bytes.HasSuffix(b, []byte{0xFF, 0xD9}) {
		t.Fatalf("repariertes JPEG fehlt/ohne EOI: %v", err)
	}
}

// Ein nicht lesbarer Ordner wird genannt und endet nicht als Erfolg.
func TestRepairUnreadableFolder(t *testing.T) {
	if os.Getuid() == 0 || os.PathSeparator == '\\' {
		t.Skip("Dateirechte wirken hier nicht")
	}
	dir := filepath.Join(t.TempDir(), "zu")
	if err := os.Mkdir(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if _, unreadable, err := repairInputs([]string{dir}); err != nil || unreadable != 1 {
		t.Fatal(unreadable, err)
	}
	if err := cmdRepair([]string{dir}); err == nil || !strings.Contains(err.Error(), "Ordner") {
		t.Fatal(err)
	}
}
