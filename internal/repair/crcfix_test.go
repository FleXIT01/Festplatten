package repair

import (
	"archive/zip"
	"bytes"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCRCSingleBit: jedes zufällig gekippte Bit (auch in der Prüfsumme) wird eindeutig gefunden.
func TestCRCSingleBit(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for _, n := range []int{1, 7, 100, 4096, 1 << 20} {
		data := make([]byte, n)
		rnd.Read(data)
		crc := crc32.ChecksumIEEE(data)
		for k := 0; k < 20; k++ {
			p, j := rnd.Intn(n), uint(rnd.Intn(8))
			bad := append([]byte(nil), data...)
			bad[p] ^= 1 << j
			at, crcOnly := fixSingleBit(bad, crc)
			if crcOnly || at != p*8+int(j) || !bytes.Equal(bad, data) {
				t.Fatalf("n=%d: Bit %d·8+%d nicht gefunden (at %d)", n, p, j, at)
			}
		}
		if _, crcOnly := fixSingleBit(append([]byte(nil), data...), crc^(1<<13)); !crcOnly {
			t.Fatalf("n=%d: Fehler in der Prüfsumme nicht erkannt", n)
		}
		// zwei gekippte Bits sind kein Einzelbitfehler
		bad := append([]byte(nil), data...)
		bad[0] ^= 1
		bad[n-1] ^= 0x80
		if n > 1 {
			if at, _ := fixSingleBit(bad, crc); at >= 0 {
				t.Fatalf("n=%d: Doppelfehler als Einzelbit „repariert“", n)
			}
		}
	}
}

func testPNG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x * y), 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestRepairPNGBitFlip: ein gekipptes Bit in den Bilddaten (z. B. Bitfäule) macht das PNG unlesbar;
// die Reparatur stellt es bitgenau wieder her.
func TestRepairPNGBitFlip(t *testing.T) {
	orig := testPNG(t)
	dir := t.TempDir()
	for _, at := range []int{len(orig) / 3, len(orig) - 20} {
		bad := append([]byte(nil), orig...)
		bad[at] ^= 0x10
		if _, err := png.Decode(bytes.NewReader(bad)); err == nil {
			t.Fatal("beschädigtes PNG lesbar – Test prüft nichts")
		}
		in, out := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
		os.WriteFile(in, bad, 0o644)
		r, err := Repair(in, out)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(out)
		if !r.Openable || !bytes.Equal(got, orig) {
			t.Fatalf("Stelle %d: öffenbar %v, bitgleich %v (%s)", at, r.Openable, bytes.Equal(got, orig), r.Action)
		}
		t.Logf("Stelle %d: %s", at, r.Action)
	}
}

// officeZip baut ein docx-artiges Archiv: XML (gepackt) und Bilder (ungepackt), mit
// Datenbeschreibungen wie Word.
func officeZip(t *testing.T) ([]byte, map[string][]byte) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	files := map[string][]byte{}
	rnd := rand.New(rand.NewSource(4))
	for i := 0; i < 8; i++ {
		name, method := fmt.Sprintf("word/teil%d.xml", i), zip.Deflate
		data := []byte(strings.Repeat(fmt.Sprintf("<w:p><w:t>Absatz %d Datenrettung</w:t></w:p>", i), 300+i*50))
		if i%3 == 2 {
			name, method = fmt.Sprintf("word/media/bild%d.png", i), zip.Store
			data = make([]byte, 30000)
			rnd.Read(data)
		}
		f, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
		files[name] = data
	}
	w.Close()
	return buf.Bytes(), files
}

func zipContents(t *testing.T, b []byte) map[string][]byte {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		d, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		m[f.Name] = d
	}
	return m
}

// TestRepairZIP: gekipptes Bit in einem ungepackten Bild (korrigiert), zerstörter gepackter
// Eintrag (weggelassen, Rest heil), zerstörtes zentrales Verzeichnis (über lokale Köpfe).
func TestRepairZIP(t *testing.T) {
	orig, files := officeZip(t)
	dir := t.TempDir()
	find := func(name string) int {
		i := bytes.Index(orig, append([]byte("PK\x03\x04"), []byte{}...))
		for i >= 0 {
			nl := int(le.Uint16(orig[i+26:]))
			if string(orig[i+30:i+30+nl]) == name {
				return i + 30 + nl + int(le.Uint16(orig[i+28:]))
			}
			k := bytes.Index(orig[i+4:], []byte("PK\x03\x04"))
			if k < 0 {
				break
			}
			i += 4 + k
		}
		t.Fatalf("%s nicht gefunden", name)
		return 0
	}
	run := func(t *testing.T, bad []byte) (*Result, map[string][]byte) {
		in, out := filepath.Join(dir, "in.docx"), filepath.Join(dir, "out.docx")
		os.WriteFile(in, bad, 0o644)
		r, err := Repair(in, out)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(out)
		t.Logf("%s", r.Action)
		if !r.Openable {
			t.Fatal("Ergebnis nicht vollständig lesbar")
		}
		return r, zipContents(t, got)
	}
	t.Run("Bit im Bild", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		bad[find("word/media/bild2.png")+12345] ^= 4
		_, got := run(t, bad)
		if len(got) != len(files) || !bytes.Equal(got["word/media/bild2.png"], files["word/media/bild2.png"]) {
			t.Fatal("Bild nicht bitgenau korrigiert")
		}
	})
	t.Run("gepackter Eintrag zerstört", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		p := find("word/teil4.xml")
		for i := 0; i < 64; i++ {
			bad[p+40+i] ^= 0x5A
		}
		_, got := run(t, bad)
		if len(got) != len(files)-1 {
			t.Fatalf("%d Einträge statt %d", len(got), len(files)-1)
		}
		for n, d := range got {
			if !bytes.Equal(d, files[n]) {
				t.Fatalf("%s verändert", n)
			}
		}
	})
	t.Run("zentrales Verzeichnis zerstört", func(t *testing.T) {
		bad := append([]byte(nil), orig...)
		cd := bytes.LastIndex(bad, []byte("PK\x01\x02"))
		bad = bad[:cd-10] // Ende samt Verzeichnis fehlt
		_, got := run(t, bad)
		if len(got) < len(files)-1 {
			t.Fatalf("nur %d Einträge gerettet", len(got))
		}
		for n, d := range got {
			if !bytes.Equal(d, files[n]) {
				t.Fatalf("%s verändert", n)
			}
		}
	})
}
