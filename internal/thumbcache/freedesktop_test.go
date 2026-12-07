package thumbcache

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image/png"
	"strconv"
	"testing"
)

// thumbPNG baut ein Vorschaubild wie GNOME/KDE/XFCE: PNG mit Thumb::URI und Thumb::MTime
// direkt nach IHDR (so legt es auch tumbler ab, mit dem die Prüfung am echten Abbild lief).
func thumbPNG(t testing.TB, w, h int, uri string, mtime int64, itxt bool) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, testImg(w, h)); err != nil {
		t.Fatal(err)
	}
	p := b.Bytes()
	chunk := func(typ string, data []byte) []byte {
		c := make([]byte, 12+len(data))
		binary.BigEndian.PutUint32(c, uint32(len(data)))
		copy(c[4:], typ)
		copy(c[8:], data)
		binary.BigEndian.PutUint32(c[8+len(data):], crc32.ChecksumIEEE(c[4:8+len(data)]))
		return c
	}
	var text []byte
	if itxt {
		text = chunk("iTXt", append([]byte("Thumb::URI\x00\x00\x00\x00\x00"), uri...))
	} else {
		text = chunk("tEXt", append([]byte("Thumb::URI\x00"), uri...))
	}
	text = append(text, chunk("tEXt", []byte("Thumb::MTime\x00"+strconv.FormatInt(mtime, 10)))...)
	out := append([]byte{}, p[:33]...) // Signatur + IHDR
	out = append(out, text...)
	return append(out, p[33:]...)
}

func TestFreedesktop(t *testing.T) {
	a := thumbPNG(t, 128, 96, "file:///home/anna/Bilder/Urlaub%20Kroatien%201.jpg", 1700000000, false)
	c := thumbPNG(t, 256, 192, "file:///home/anna/Bilder/%C3%96sterreich.jpg", 1600000000, true)
	var plain bytes.Buffer
	png.Encode(&plain, testImg(16, 16)) // normales PNG ohne Thumb::URI: kein Vorschaubild
	bad := append([]byte{}, a...)
	bad[len(bad)-20] ^= 0xFF // Bilddaten beschädigt (CRC)
	trunc := c[:len(c)-30]   // abgeschnitten, ohne IEND

	disk := make([]byte, 40<<20)
	put := map[int][]byte{777: a, 5 << 20: plain.Bytes(), (16 << 20) - 100: c, 20<<20 + 3: bad, 30 << 20: trunc}
	for off, d := range put {
		copy(disk[off:], d)
	}
	es, ds := scanAll(disk)
	if len(es) != 2 {
		t.Fatalf("%d Funde statt 2: %+v", len(es), es)
	}
	for i, w := range []struct {
		off  int64
		data []byte
		path string
		name string
		mt   int64
	}{
		{777, a, "/home/anna/Bilder/Urlaub Kroatien 1.jpg", "Urlaub Kroatien 1.jpg_128x96.png", 1700000000},
		{(16 << 20) - 100, c, "/home/anna/Bilder/Österreich.jpg", "Österreich.jpg_256x192.png", 1600000000},
	} {
		e := es[i]
		if e.Offset != w.off || e.ID != w.path || e.Version != 0 || e.Name() != w.name || e.MTime.Unix() != w.mt || !bytes.Equal(ds[i], w.data) {
			t.Errorf("Fund %d: %+v Name %q", i, e, e.Name())
		}
		if _, err := png.Decode(bytes.NewReader(ds[i])); err != nil {
			t.Errorf("Fund %d nicht dekodierbar: %v", i, err)
		}
	}
}

func FuzzFreedesktop(f *testing.F) {
	f.Add(thumbPNG(f, 4, 4, "file:///a.jpg", 1, false))
	f.Add(thumbPNG(f, 4, 4, "file:///b.jpg", 2, true))
	f.Fuzz(func(t *testing.T, b []byte) {
		Scan(bytes.NewReader(b), int64(len(b)), func(e Entry, d []byte) error {
			if e.DataOff+e.DataLen > int64(len(b)) || int64(len(d)) != e.DataLen {
				t.Fatalf("Eintrag außerhalb: %+v", e)
			}
			_ = e.Name()
			return nil
		}, nil)
	})
}
