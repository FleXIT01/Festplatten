package carve

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

// frames baut n gleichartige Rahmen mit Zufallsinhalt; fix setzt Bytes im Kopf.
func frames(r *rand.Rand, n int, head []byte, parse frameParser) []byte {
	var out []byte
	size, _ := parse(append(append([]byte{}, head...), make([]byte, 8)...))
	for i := 0; i < n; i++ {
		f := make([]byte, size)
		r.Read(f)
		copy(f, head)
		out = append(out, f...)
	}
	return out
}

func id3(n int) []byte {
	b := make([]byte, 10+n)
	copy(b, "ID3\x03\x00\x00")
	b[8], b[9] = byte(n>>7), byte(n&127)
	return b
}

var frameKinds = []struct {
	name, ext string
	head      []byte
	parse     frameParser
	size      int
}{
	{"MPEG-1 III 128k 44,1", "mp3", []byte{0xFF, 0xFB, 0x90, 0x44}, mpegFrame, 417},
	{"MPEG-1 III 128k gefüllt", "mp3", []byte{0xFF, 0xFB, 0x92, 0x44}, mpegFrame, 418},
	{"MPEG-2 III 64k 22,05", "mp3", []byte{0xFF, 0xF3, 0x80, 0x44}, mpegFrame, 208},
	{"MPEG-2.5 III 32k 11,025", "mp3", []byte{0xFF, 0xE3, 0x40, 0x44}, mpegFrame, 208},
	{"MPEG-1 II 192k 48", "mp2", []byte{0xFF, 0xFD, 0xA4, 0x04}, mpegFrame, 576},
	{"ADTS", "aac", []byte{0xFF, 0xF1, 0x50, 0x80, 0x20, 0x1F, 0xFC}, adtsFrame, 256},
	{"AC-3 192k 48", "ac3", []byte{0x0B, 0x77, 0, 0, 0x14, 0x40}, ac3Frame, 768},
}

// Rahmenlängen laut Norm.
func TestFrameSizes(t *testing.T) {
	for _, k := range frameKinds {
		if n, key := k.parse(append(append([]byte{}, k.head...), make([]byte, 8)...)); n != k.size || key == 0 {
			t.Errorf("%s: Länge %d statt %d (Kennung %x)", k.name, n, k.size, key)
		}
	}
}

// Musik ohne Vorspann: genaue Länge, auch wenn mittendrin ein Stück fehlt; danach folgende Dateien bleiben draußen.
func TestBareFrames(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	noise := make([]byte, 400<<10)
	r.Read(noise)
	for _, k := range frameKinds {
		music := frames(r, 600, k.head, k.parse)
		length := bare(k.parse)
		for name, after := range map[string][]byte{"Zufall": noise, "Nullen": make([]byte, 400<<10)} {
			buf := append(append([]byte{}, music...), after...)
			if l, ext := length(memX(buf), 0, 1<<30); l != int64(len(music)) || ext != k.ext {
				t.Errorf("%s + %s: %d %q statt %d %q", k.name, name, l, ext, len(music), k.ext)
			}
			copy(buf[40960:], noise[:8800]) // Schadstelle; danach beginnt kein Rahmen genau an einem Sektor
			if l, _ := length(memX(buf), 0, 1<<30); l != int64(len(music)) {
				t.Errorf("%s + %s, Schadstelle: %d statt %d", k.name, name, l, len(music))
			}
		}
		// dieselbe Art noch einmal am nächsten Sektor: eine zweite Datei, keine Fortsetzung
		two := append([]byte{}, music...)
		two = append(two, make([]byte, 4096-len(two)%4096)...)
		two = append(append(two, music...), noise...)
		if l, _ := length(memX(two), 0, 1<<30); l != int64(len(music)) {
			t.Errorf("%s: zwei Dateien zu einer verbunden (%d statt %d)", k.name, l, len(music))
		}
		if l, _ := length(memX(append(frames(r, frameMin-1, k.head, k.parse), noise...)), 0, 1<<30); l != 0 {
			t.Errorf("%s: %d Rahmen reichen nicht als Beleg", k.name, frameMin-1)
		}
	}
}

func TestMP3Tags(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	music := append(id3(5000), frames(r, 100, frameKinds[0].head, mpegFrame)...)
	noise := make([]byte, 300<<10)
	r.Read(noise)
	ape := make([]byte, 32+40)
	copy(ape, "APETAGEX")
	binary.LittleEndian.PutUint32(ape[12:], 40)
	ape[23] = 0xA0
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	for name, tail := range map[string][]byte{"ohne": nil, "ID3v1": v1, "APE + ID3v1": append(append([]byte{}, ape...), v1...)} {
		file := append(append([]byte{}, music...), tail...)
		if l, _ := mp3Len(memX(append(append([]byte{}, file...), noise...)), 0, 1<<30); l != int64(len(file)) {
			t.Errorf("%s: %d statt %d", name, l, len(file))
		}
	}
	if l, _ := mp3Len(memX(append(id3(100), noise...)), 0, 1<<30); l != 0 {
		t.Errorf("Vorspann ohne Musik: %d", l)
	}
}

func oggStream(r *rand.Rand, serial uint32, pages int) []byte {
	var out []byte
	for i := 0; i < pages; i++ {
		p := make([]byte, 28+200)
		r.Read(p[28:])
		copy(p, "OggS\x00")
		if p[5] = 0; i == 0 {
			p[5] = 2
			copy(p[28:], "OpusHead")
		} else if i == pages-1 {
			p[5] = 4
		}
		binary.LittleEndian.PutUint32(p[14:], serial)
		binary.LittleEndian.PutUint32(p[18:], uint32(i))
		p[26], p[27] = 1, 200
		c := uint32(0)
		for _, x := range p {
			c = c<<8 ^ oggTable[byte(c>>24)^x]
		}
		binary.LittleEndian.PutUint32(p[22:], c)
		out = append(out, p...)
	}
	return out
}

func TestOggGap(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	a, b := oggStream(r, 77, 300), oggStream(r, 78, 300)
	noise := make([]byte, 8192)
	r.Read(noise)
	buf := append(append([]byte{}, a...), b...)
	copy(buf[20000:], noise)
	if l, ext := oggLen(memX(buf), 0, 1<<30); l != int64(len(a)) || ext != "opus" {
		t.Errorf("%d %q statt %d", l, ext, len(a))
	}
	// Ende fehlt: Die nächste Datei darf nicht angehängt werden.
	buf = append(append([]byte{}, a[:228*200]...), b...)
	if l, _ := oggLen(memX(buf), 0, 1<<30); l != 228*200 {
		t.Errorf("abgeschnitten: %d statt %d", l, 228*200)
	}
}

// Beliebige Daten hinter den neuen Signaturen dürfen nichts zum Absturz oder zu Längen über die Grenze bringen.
func FuzzAudio(f *testing.F) {
	r := rand.New(rand.NewSource(5))
	for _, k := range frameKinds {
		f.Add(frames(r, 12, k.head, k.parse))
	}
	f.Add(oggStream(r, 1, 5))
	f.Add(append(id3(20), frames(r, 9, frameKinds[0].head, mpegFrame)...))
	for _, m := range []string{"wvpk", "TTA1", "MAC ", "MPCKSH", ".snd", "caff\x00\x01\x00\x00desc", "DSD ", "FRM8", "RF64",
		"\x30\x26\xB2\x75\x8E\x66\xCF\x11\xA6\xD9\x00\xAA\x00\x62\xCE\x6C"} {
		f.Add(append([]byte(m), make([]byte, 200)...))
	}
	fns := []func(Reader, int64, int64) (int64, string){mp3Len, bare(mpegFrame), bare(adtsFrame), bare(ac3Frame), oggLen, asfLen,
		wavpackLen, ttaLen, apeLen, mpcLen, auLen, cafLen, dsfLen, dffLen, rf64Len}
	f.Fuzz(func(t *testing.T, b []byte) {
		for i, fn := range fns {
			const max = 1 << 20
			if l, _ := fn(memX(b), 0, max); l < 0 || l > max+4096 {
				t.Fatalf("Funktion %d: Länge %d", i, l)
			}
		}
	})
}

func TestAudioMagicsUnique(t *testing.T) {
	for i, a := range Formats {
		for _, b := range Formats[:i] {
			if a.MagicAt == b.MagicAt && bytes.Equal(a.Magic, b.Magic) && a.Ext == b.Ext {
				t.Errorf("%s: Signatur %x doppelt", a.Ext, a.Magic)
			}
		}
	}
}
