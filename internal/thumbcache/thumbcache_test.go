package thumbcache

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
	"unicode/utf16"
)

func testImg(w, h int) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), uint8(x ^ y), 255})
		}
	}
	return m
}

func testBMP(w, h int) []byte {
	b := make([]byte, 54+w*h*4)
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[2:], uint32(len(b)))
	binary.LittleEndian.PutUint32(b[10:], 54)
	binary.LittleEndian.PutUint32(b[14:], 40)
	binary.LittleEndian.PutUint32(b[18:], uint32(w))
	binary.LittleEndian.PutUint32(b[22:], uint32(-h&0xFFFFFFFF))
	binary.LittleEndian.PutUint16(b[26:], 1)
	binary.LittleEndian.PutUint16(b[28:], 32)
	return b
}

// entry baut einen Eintrag im Format der jeweiligen Windows-Version.
func entry(ver int, hash uint64, id string, pad int, data []byte) []byte {
	u := utf16.Encode([]rune(id))
	idb := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(idb[2*i:], c)
	}
	hdr, at := 56, 16
	switch ver {
	case 21:
		hdr = 48
	case 20:
		at = 24
	}
	b := make([]byte, hdr+len(idb)+pad+len(data))
	copy(b, "CMMM")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
	binary.LittleEndian.PutUint64(b[8:], hash)
	if ver == 20 {
		copy(b[16:], []byte{'j', 0, 'p', 0, 'g', 0, 0, 0})
	}
	binary.LittleEndian.PutUint32(b[at:], uint32(len(idb)))
	binary.LittleEndian.PutUint32(b[at+4:], uint32(pad))
	binary.LittleEndian.PutUint32(b[at+8:], uint32(len(data)))
	copy(b[hdr:], idb)
	copy(b[hdr+len(idb)+pad:], data)
	return b
}

type want struct {
	ver  int
	ext  string
	w, h int
	data []byte
	id   string
}

func images(t *testing.T) []want {
	var j, p bytes.Buffer
	if err := jpeg.Encode(&j, testImg(256, 192), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&p, testImg(96, 96)); err != nil {
		t.Fatal(err)
	}
	return []want{
		{30, "jpg", 256, 192, j.Bytes(), "70007078f0e373cf"},
		{30, "bmp", 96, 72, testBMP(96, 72), "a1b2c3"},
		{21, "png", 96, 96, p.Bytes(), "4d6d92a842fa3a05"},
		{21, "jpg", 256, 192, j.Bytes(), "ffee"},
		{20, "bmp", 32, 32, testBMP(32, 32), "d947df1665bbf435"},
		{20, "png", 96, 96, p.Bytes(), "1"},
	}
}

func check(t *testing.T, got []Entry, data [][]byte, ws []want) {
	t.Helper()
	if len(got) != len(ws) {
		t.Fatalf("%d Bilder statt %d", len(got), len(ws))
	}
	for i, w := range ws {
		e := got[i]
		if e.Version != w.ver || e.Ext != w.ext || e.Width != w.w || e.Height != w.h || e.ID != w.id || !bytes.Equal(data[i], w.data) {
			t.Fatalf("Bild %d: %+v (erwartet %d %s %dx%d %s)", i, e, w.ver, w.ext, w.w, w.h, w.id)
		}
	}
}

func scanAll(b []byte) ([]Entry, [][]byte) {
	var es []Entry
	var ds [][]byte
	Scan(bytes.NewReader(b), int64(len(b)), func(e Entry, d []byte) error {
		es = append(es, e)
		ds = append(ds, d)
		return nil
	}, nil)
	return es, ds
}

// Cache-Datei mit Kopf, leeren Einträgen (ohne Bild) und Bildern.
func TestCacheFile(t *testing.T) {
	ws := images(t)
	var f bytes.Buffer
	head := make([]byte, 24)
	copy(head, "CMMM")
	binary.LittleEndian.PutUint32(head[4:], 32)
	f.Write(head)
	f.Write(entry(30, 1, "leer", 0, nil))
	for i, w := range ws {
		f.Write(entry(w.ver, uint64(i), w.id, i*2, w.data))
	}
	f.Write(make([]byte, 4096)) // freier Bereich
	if !IsCacheFile(f.Bytes()) {
		t.Fatal("Cache-Datei nicht erkannt")
	}
	es, ds := scanAll(f.Bytes())
	check(t, es, ds, ws)
	if es[0].Name() != "70007078f0e373cf_256x192.jpg" {
		t.Fatalf("Name %q", es[0].Name())
	}
}

// Rohes Laufwerk: Einträge ohne Ausrichtung zwischen Zufallsdaten, einer über eine
// Blockgrenze der Suche hinweg, ein abgeschnittener am Ende.
func TestRawDisk(t *testing.T) {
	ws := images(t)
	r := rand.New(rand.NewSource(1))
	disk := make([]byte, 40<<20)
	r.Read(disk)
	pos := []int{12345, 3 << 20, (16 << 20) - 30, 20<<20 + 7, 30 << 20, 33<<20 + 1}
	for i, w := range ws {
		copy(disk[pos[i]:], entry(w.ver, uint64(i), w.id, 0, w.data))
	}
	cut := entry(30, 9, "abgeschnitten", 0, ws[0].data)
	copy(disk[len(disk)-len(cut)/2:], cut)
	// falscher Treffer: „CMMM“ mit unstimmigen Größen
	copy(disk[5<<20:], "CMMM\x40\x00\x00\x00")
	es, ds := scanAll(disk)
	check(t, es, ds, ws)
	for i := range es {
		if es[i].Offset != int64(pos[i]) {
			t.Fatalf("Bild %d bei %d statt %d", i, es[i].Offset, pos[i])
		}
	}
}

func FuzzScan(f *testing.F) {
	f.Add(entry(30, 1, "a", 0, testBMP(2, 2)))
	f.Add(entry(20, 1, "a", 2, testBMP(2, 2)))
	f.Add(entry(21, 1, "", 0, []byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 0}))
	f.Fuzz(func(t *testing.T, b []byte) {
		Scan(bytes.NewReader(b), int64(len(b)), func(e Entry, d []byte) error {
			if e.DataOff+e.DataLen > int64(len(b)) || int64(len(d)) != e.DataLen || e.Offset < 0 {
				t.Fatalf("Eintrag außerhalb: %+v", e)
			}
			_ = e.Name()
			return nil
		}, nil)
	})
}
