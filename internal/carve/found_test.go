package carve

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color/palette"
	"image/gif"
	"math/rand"
	"strings"
	"testing"
)

func lengthOf(t *testing.T, data []byte, off int) (int64, string) {
	t.Helper()
	for i := range Formats {
		f := &Formats[i]
		if bytes.HasPrefix(data[off+f.MagicAt:], f.Magic) {
			if l, kind := SafeLength(f, memX(data), int64(off), f.Max); l > 0 {
				if kind == "" {
					kind = f.Ext
				}
				return l, kind
			}
		}
	}
	return 0, ""
}

// Die Bytes 00 3B kommen in den Bilddaten ständig vor; dort endete ein GIF früher.
func TestGIFExactLength(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	g := &gif.GIF{}
	for i := 0; i < 3; i++ {
		m := image.NewPaletted(image.Rect(0, 0, 200, 200), palette.Plan9)
		r.Read(m.Pix)
		g.Image, g.Delay = append(g.Image, m), append(g.Delay, 5)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	n := int64(b.Len())
	if i := bytes.Index(b.Bytes(), []byte{0, 0x3B}); int64(i) >= n-2 {
		t.Fatal("Testbild enthält 00 3B nur am Ende und prüft nichts")
	}
	noise := make([]byte, 100000)
	r.Read(noise)
	if l, _ := lengthOf(t, append(b.Bytes(), noise...), 0); l != n {
		t.Errorf("Länge %d statt %d", l, n)
	}
}

func TestTextFiles(t *testing.T) {
	body := strings.Repeat("Schöne Grüße aus Wien\r\n", 4000)
	mail := "From: a@example.org\r\nDate: Mon, 1 Jun 2026 10:00:00 +0200\r\nSubject: Rechnung\r\n\r\n" + body
	card := strings.Repeat("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ä B\r\nEND:VCARD\r\n", 50)
	noise := make([]byte, 5000)
	rand.New(rand.NewSource(2)).Read(noise)
	noise[0] = 1
	for name, c := range map[string]struct{ data, ext string }{
		"HTML":     {"<!DOCTYPE html>\n<HTML><body>" + body + "</body></HTML>\n", "html"},
		"SVG":      {"<?xml version=\"1.0\"?>\n<svg width=\"9\"><text>" + body + "</text></svg>\n", "svg"},
		"GPX":      {"<?xml version=\"1.0\"?>\n<gpx><trk>" + body + "</trk></gpx>", "gpx"},
		"E-Mail":   {mail, "eml"},
		"Kontakte": {card, "vcf"},
		"Kalender": {"BEGIN:VCALENDAR\r\n" + body + "END:VCALENDAR\r\n", "ics"},
	} {
		for after, pad := range map[string][]byte{"Nullen": make([]byte, 5000), "Zufall": noise} {
			if l, ext := lengthOf(t, append([]byte(c.data), pad...), 0); l != int64(len(c.data)) || ext != c.ext {
				t.Errorf("%s + %s: %d %q statt %d %q", name, after, l, ext, len(c.data), c.ext)
			}
		}
	}
	for name, data := range map[string]string{
		"anderes XML":      "<?xml version=\"1.0\"?><assembly>" + body + "</assembly>",
		"Text mit „From“":  "From: hier bis dort\nsteht nur Text\nohne Kopf\n" + body,
		"Kopf ohne Datum":  "From: x\r\nTo: y\r\n\r\n" + body,
		"Webseite, Rest 0": "<html",
	} {
		if l, ext := lengthOf(t, append([]byte(data), make([]byte, 600)...), 0); l != 0 {
			t.Errorf("%s: als %s mit %d Bytes erkannt", name, ext, l)
		}
	}
}

func vorbis(fields ...string) []byte {
	b := []byte{0, 0xC3, 0x28, 0xFF}
	for _, f := range fields {
		b = append(b, 0, 0, 0, 0)
		binary.LittleEndian.PutUint32(b[len(b)-4:], uint32(len(f)))
		b = append(b, f...)
	}
	return b
}

func TestSongName(t *testing.T) {
	frame := func(id, text string) []byte {
		b := append([]byte(id), 0, 0, 0, byte(len(text)+1), 0, 0, 3)
		return append(b, text...)
	}
	tags := append(frame("TIT2", "Grüße: AC/DC?"), frame("TPE1", "Die Band ")...)
	id := append(id3(0), tags...)
	id[8], id[9] = byte(len(tags)>>7), byte(len(tags)&127)
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[3:], "Altes Lied")
	copy(v1[33:], "Chor")
	for name, c := range map[string]struct {
		data      []byte
		ext, want string
	}{
		"ID3v2":     {id, "mp3", "Die Band - Grüße_ AC_DC_"},
		"ID3v1":     {append(make([]byte, 900), v1...), "mp3", "Chor - Altes Lied"},
		"Vorbis":    {vorbis("ARTIST=Ä", "Title=Ö"), "flac", "Ä - Ö"},
		"nichts":    {make([]byte, 900), "mp3", ""},
		"kein Lied": {id, "jpg", ""},
	} {
		if got := songName(memX(c.data), 0, int64(len(c.data)), c.ext); got != c.want {
			t.Errorf("%s: %q statt %q", name, got, c.want)
		}
	}
	for in, want := range map[string]string{"..\\..\\x": "_.._x", "a\x00b\nc": "abc", "..": "", strings.Repeat("ä", 90): strings.Repeat("ä", 40)} {
		if got := safeName(in); got != want {
			t.Errorf("%q → %q statt %q", in, got, want)
		}
	}
}

func FuzzSongName(f *testing.F) {
	f.Add(vorbis("ARTIST=a", "TITLE=b"), uint8(1))
	f.Add(append(id3(0), "TIT2\x00\x00\x00\x03\x00\x00\x01ab"...), uint8(0))
	f.Add([]byte("....APETAGEX\x02\x00\x00\x00\x00\x00\x00\x00Title\x00ab"), uint8(0))
	exts := []string{"mp3", "flac", "wma", "m4a"}
	f.Fuzz(func(t *testing.T, b []byte, which uint8) {
		s := songName(memX(b), 0, int64(len(b)), exts[int(which)%len(exts)])
		if strings.ContainsAny(s, "/\\\x00:") || len(s) > 200 {
			t.Fatalf("%q", s)
		}
	})
}

// Zustand: heil nur, wenn nichts fehlt.
func TestAudioHealth(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	noise := make([]byte, 5000)
	r.Read(noise)
	hole := func(b []byte) []byte {
		b = append([]byte(nil), b...)
		copy(b[len(b)/2:], noise)
		return b
	}
	ogg, mp3 := oggStream(r, 5, 200), frames(r, 300, frameKinds[0].head, mpegFrame)
	for name, c := range map[string]struct {
		data      []byte
		ext, want string
	}{
		"MP3": {mp3, "mp3", "heil"}, "MP3 mit Loch": {hole(mp3), "mp3", "teilweise"},
		"Ogg": {ogg, "opus", "heil"}, "Ogg mit Loch": {hole(ogg), "opus", "teilweise"}, "Ogg ohne Ende": {ogg[:228*100], "opus", "teilweise"},
	} {
		if got := audioHealth(memFile(c.data), int64(len(c.data)), c.ext); got != c.want {
			t.Errorf("%s: %s statt %s", name, got, c.want)
		}
	}
}
