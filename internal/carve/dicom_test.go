package carve

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// dicomVorlage: ein kleines Röntgenbild samt verschachtelter Folge und privatem Feld.
const dicomVorlage = `(0008,0016) UI [1.2.840.10008.5.1.4.1.1.7]
(0008,0018) UI [1.2.3.4.5.6.7.8]
(0008,0060) CS [OT]
(0008,1140) SQ
(fffe,e000) na
(0008,1150) UI [1.2.840.10008.5.1.4.1.1.7]
(0008,1155) UI [1.2.3.4]
(fffe,e00d) na
(fffe,e0dd) na
(0009,0010) LO [FPT TEST]
(0009,1001) LO [privat]
(0010,0010) PN [Muster^Maria]
(0028,0002) US 1
(0028,0004) CS [MONOCHROME2]
(0028,0010) US 64
(0028,0011) US 64
(0028,0100) US 16
(0028,0101) US 16
(0028,0102) US 15
(0028,0103) US 0
`

func TestDICOMEchteDateien(t *testing.T) {
	testutil.Need(t, "dump2dcm", "img2dcm")
	dir := t.TempDir()
	p := func(n string) string { return filepath.Join(dir, n) }
	pixel := make([]byte, 64*64*2)
	rand.New(rand.NewSource(3)).Read(pixel)
	os.WriteFile(p("pixel.raw"), pixel, 0o644)
	os.WriteFile(p("bild.txt"), []byte(dicomVorlage+"(7fe0,0010) OW ="+p("pixel.raw")+"\n"), 0o644)
	os.WriteFile(p("bericht.txt"), []byte(dicomVorlage), 0o644) // ohne Bilddaten
	lies := func(n string) []byte {
		b, err := os.ReadFile(p(n))
		if err != nil || len(b) < 300 || string(b[128:132]) != "DICM" {
			t.Fatalf("%s: %v, %d Bytes", n, err, len(b))
		}
		return b
	}
	var alle [][]byte
	// ausdrücklich, unausgesprochen, umgekehrte Byte-Reihenfolge; Längen offen oder vorgegeben
	for i, args := range [][]string{{"+te"}, {"+ti"}, {"+tb"}, {"+te", "-e"}, {"+ti", "-e"}, {"+te", "+p", "512", "0"}} {
		n := "b" + strings.Repeat("x", i) + ".dcm"
		werkzeug(t, "dump2dcm", append(args, p("bild.txt"), p(n))...)
		alle = append(alle, lies(n))
	}
	werkzeug(t, "dump2dcm", "+te", p("bericht.txt"), p("bericht.dcm"))
	alle = append(alle, lies("bericht.dcm"))
	var jpg bytes.Buffer // gepackte Bilddaten in Teilstücken
	img := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = byte(i % 251)
	}
	jpeg.Encode(&jpg, img, nil)
	os.WriteFile(p("j.jpg"), jpg.Bytes(), 0o644)
	werkzeug(t, "img2dcm", p("j.jpg"), p("jpg.dcm"))
	alle = append(alle, lies("jpg.dcm"))
	ext := make([]string, len(alle))
	for i := range ext {
		ext[i] = "dcm"
	}
	exaktGefunden(t, ext, alle...)
}

func TestDICOMKeineFehltreffer(t *testing.T) { keineFehltreffer(t, "dcm") }

// Beschädigte Dateien ergeben keinen Fund statt einer falschen Länge.
func TestDICOMBeschaedigt(t *testing.T) {
	f := findFmt("dcm")
	if f == nil {
		t.Fatal("kein Format dcm")
	}
	kopf := append(make([]byte, 128), "DICM"...)
	for name, rest := range map[string]string{
		"nichts dahinter":     "",
		"nur Kopfgruppe":      "\x02\x00\x10\x00UI\x14\x001.2.840.10008.1.2.1\x00",
		"Länge zu groß":       "\x02\x00\x10\x00UI\x14\x001.2.840.10008.1.2.1\x00\x08\x00\x18\x00UI\xfe\xff123",
		"endlos geschachtelt": "\x02\x00\x10\x00UI\x14\x001.2.840.10008.1.2.1\x00" + strings.Repeat("\x08\x00\x40\x11SQ\x00\x00\xff\xff\xff\xff\xfe\xff\x00\xe0\xff\xff\xff\xff", 2000),
	} {
		b := append(append([]byte(nil), kopf...), rest...)
		if l, _ := SafeLength(f, memX(b), 0, int64(len(b))); l != 0 {
			t.Errorf("%s: Länge %d", name, l)
		}
	}
}
