package app

import (
	"bytes"
	"compress/gzip"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt slack auf einem echten FAT12-Abbild (32-KiB-Cluster, mtools): Text der alten Daten wird gefunden;
// ein früheres Foto, dessen Anfang im Slack von brief.txt liegt, kommt als Bruchstück heraus und
// lässt sich öffnen.
func TestSlackCommand(t *testing.T) {
	f, err := os.Open("../fsx/testdata/slack-fat12.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(f)
	img, _ := io.ReadAll(zr)
	f.Close()
	// altes Foto an einer Sektorgrenze hinter dem Ende von brief.txt (Datei endet bei 131072+1200)
	m := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			m.Set(x, y, color.RGBA{uint8(4 * x), uint8(5 * y), 90, 255})
		}
	}
	var jb bytes.Buffer
	jpeg.Encode(&jb, m, &jpeg.Options{Quality: 90})
	const at = 131072 + 1536
	if !bytes.HasPrefix(img[at-336:], []byte("oauszug")) && img[131072+1199] != '\n' {
		t.Fatal("Testabbild hat sich geändert")
	}
	copy(img[at:], jb.Bytes())
	dir := t.TempDir()
	src := filepath.Join(dir, "karte.img")
	os.WriteFile(src, img, 0o644)
	out := filepath.Join(dir, "slack")
	o := mustOK(t, "slack", src, "--out", out)
	for _, s := range []string{"Dateien geprüft: 4, mit Slack-Inhalt: 3", "Kontoauszug geheim", "JPEG"} {
		if !strings.Contains(o, s) {
			t.Errorf("Ausgabe ohne %q:\n%s", s, o)
		}
	}
	fr, err := os.ReadFile(filepath.Join(out, "fragmente", "slack-132608.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if g, err := jpeg.Decode(bytes.NewReader(fr)); err != nil || g.Bounds().Dx() != 64 {
		t.Fatalf("Bruchstück nicht lesbar: %v", err)
	}
	csv, _ := os.ReadFile(filepath.Join(out, "slack-bericht.csv"))
	if n := strings.Count(string(csv), "\n"); n != 4 || !strings.Contains(string(csv), ";/brief.txt;1200;132272;31568;") {
		t.Errorf("CSV:\n%s", csv)
	}
	txt, _ := os.ReadFile(filepath.Join(out, "slack-text.txt"))
	if !strings.Contains(string(txt), "\t/foto.bin\t") {
		t.Errorf("Text ohne Fundstelle in foto.bin:\n%.300s", txt)
	}
	if st, _ := os.Stat(filepath.Join(out, "slack.bin")); st == nil || st.Size() != 31568+27648+28304 {
		t.Errorf("slack.bin %v", st)
	}
}
