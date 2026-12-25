package carve

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestCarveExactFiles(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for x := 0; x < 320; x++ {
		for y := 0; y < 200; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	var jb, pb, zb, gb bytes.Buffer
	jpeg.Encode(&jb, img, &jpeg.Options{Quality: 80})
	png.Encode(&pb, img)
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("word/document.xml")
	w.Write(bytes.Repeat([]byte("<w:p>Hallo Welt</w:p>"), 500))
	zw.Close()
	gw := gzip.NewWriter(&gb)
	noise := make([]byte, 100000)
	rand.Read(noise)
	gw.Write(noise)
	gw.Close()
	pdf := []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	files := map[string][]byte{"jpg": jb.Bytes(), "png": pb.Bytes(), "docx": zb.Bytes(), "gz": gb.Bytes(), "pdf": pdf}
	d := testutil.NewMemDisk(16 << 20)
	rand.Read(d.Data)
	// Dateien an Sektorgrenzen platzieren
	off := int64(1 << 20)
	want := map[string]int64{}
	for _, k := range []string{"jpg", "png", "docx", "gz", "pdf"} {
		copy(d.Data[off:], files[k])
		d.Data[off+int64(len(files[k]))] = 0 // ein zufälliger Zeilenumbruch hier gälte als Teil der PDF
		want[k] = off
		off += (int64(len(files[k]))/512 + 20) * 512
	}
	out := t.TempDir()
	st, err := Run(d, Options{OutDir: out})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]Found{}
	for _, f := range st.Files {
		if f.Offset == want[f.Ext] {
			found[f.Ext] = f
		}
	}
	for k, data := range files {
		f, ok := found[k]
		if !ok {
			t.Errorf("%s nicht gefunden (gefunden: %+v)", k, st.PerType)
			continue
		}
		if f.Size != int64(len(data)) {
			t.Errorf("%s: Länge %d statt %d", k, f.Size, len(data))
		}
		got, _ := os.ReadFile(f.Path)
		if sum(got) != sum(data) {
			t.Errorf("%s: Inhalt weicht ab", k)
		}
	}
}
