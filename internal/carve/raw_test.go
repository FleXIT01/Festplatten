package carve

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// tiffBuilder baut kleine TIFF-Dateien mit beliebigen Verzeichnissen (Little Endian).
type tiffBuilder struct{ b []byte }

func (t *tiffBuilder) at(n int) {
	for len(t.b) < n {
		t.b = append(t.b, 0)
	}
}

type tEnt struct {
	tag, typ uint16
	num, val uint32
}

func (t *tiffBuilder) ifd(pos int, ents []tEnt, next uint32) {
	t.at(pos + 2 + 12*len(ents) + 4)
	binary.LittleEndian.PutUint16(t.b[pos:], uint16(len(ents)))
	for i, e := range ents {
		p := pos + 2 + 12*i
		binary.LittleEndian.PutUint16(t.b[p:], e.tag)
		binary.LittleEndian.PutUint16(t.b[p+2:], e.typ)
		binary.LittleEndian.PutUint32(t.b[p+4:], e.num)
		binary.LittleEndian.PutUint32(t.b[p+8:], e.val)
	}
	binary.LittleEndian.PutUint32(t.b[pos+2+12*len(ents):], next)
}

func (t *tiffBuilder) str(pos int, s string) uint32 {
	t.at(pos + len(s) + 1)
	copy(t.b[pos:], s)
	return uint32(pos)
}

func newTIFF(magic string) *tiffBuilder {
	t := &tiffBuilder{}
	t.at(8)
	copy(t.b, magic)
	binary.LittleEndian.PutUint32(t.b[4:], 16)
	return t
}

func lenOf(t *testing.T, b []byte, f func(Reader, int64, int64) (int64, string)) (int64, string) {
	t.Helper()
	pad := append(append([]byte{}, b...), make([]byte, 64<<10)...)
	return f(bytes.NewReader(pad), 0, int64(len(pad)))
}

// Nikon und DNG legen die Rohdaten in ein Unterverzeichnis (SubIFD) – die Länge muss sie einschließen.
func TestRAWSubIFDAndKind(t *testing.T) {
	for _, c := range []struct {
		make, want string
		dng        bool
	}{{"NIKON CORPORATION", "nef", false}, {"Canon", "dng", true}, {"SONY", "arw", false}, {"PENTAX Corporation", "pef", false},
		{"SAMSUNG", "srw", false}, {"Hasselblad", "3fr", false}, {"Phase One", "iiq", false}, {"Leaf", "mos", false},
		{"Mamiya", "mef", false}, {"SEIKO EPSON CORP.", "erf", false}, {"EASTMAN KODAK COMPANY", "dcr", false}, {"Acme Scanner", "", false}} {
		tb := newTIFF("II*\x00")
		mk := tb.str(400, c.make)
		ents := []tEnt{{271, 2, uint32(len(c.make) + 1), mk}, {273, 4, 1, 600}, {279, 4, 1, 100}, {330, 4, 1, 1000}}
		if c.dng {
			ents = append(ents, tEnt{50706, 1, 4, 0x00000401})
		}
		tb.ifd(16, ents, 0)
		tb.ifd(1000, []tEnt{{273, 4, 1, 5000}, {279, 4, 1, 20000}}, 0) // Rohdaten 5000…25000
		tb.at(25000)
		l, k := lenOf(t, tb.b, tiffLen)
		if l != 25000 || k != c.want {
			t.Errorf("%s: Länge %d (erwartet 25000), Art %q (erwartet %q)", c.make, l, k, c.want)
		}
	}
}

func TestRAWHeaders(t *testing.T) {
	// Canon CR2: „CR“ + Version 2 nach dem TIFF-Kopf.
	tb := newTIFF("II*\x00")
	tb.at(16)
	copy(tb.b[8:], "CR\x02\x00")
	mk := tb.str(400, "Canon")
	tb.ifd(16, []tEnt{{271, 2, 6, mk}, {273, 4, 1, 512}, {279, 4, 1, 1488}}, 0)
	tb.at(2000)
	if l, k := lenOf(t, tb.b, tiffLen); l != 2000 || k != "cr2" {
		t.Errorf("CR2: %d %q", l, k)
	}
	// Olympus ORF: eigene Kennung statt 42.
	tb = newTIFF("IIRO")
	tb.ifd(16, []tEnt{{273, 4, 1, 512}, {279, 4, 1, 3000}}, 0)
	tb.at(3512)
	if l, k := lenOf(t, tb.b, tiffLen); l != 3512 || k != "orf" {
		t.Errorf("ORF: %d %q", l, k)
	}
	// Panasonic RW2: Streifenposition ungültig, gemeint ist RawDataOffset (0x118); Leica → RWL.
	for _, c := range []struct{ make, want string }{{"Panasonic", "rw2"}, {"LEICA", "rwl"}} {
		tb = newTIFF("IIU\x00")
		binary.LittleEndian.PutUint32(tb.b[4:], 0x18)
		mk = tb.str(400, c.make)
		tb.ifd(0x18, []tEnt{{271, 2, uint32(len(c.make) + 1), mk}, {273, 4, 1, 0xFFFFFFFF}, {279, 4, 1, 7000}, {280, 4, 1, 1024}}, 0)
		tb.at(8024)
		if l, k := lenOf(t, tb.b, tiffLen); l != 8024 || k != c.want {
			t.Errorf("%s: %d %q", c.make, l, k)
		}
	}
	// Kein TIFF: nichts melden.
	if l, _ := lenOf(t, []byte("IIxx\x10\x00\x00\x00 nicht tiff"), tiffLen); l != 0 {
		t.Error("Fehlalarm")
	}
}

// Verzeichnisse, die auf sich selbst zeigen, dürfen keine Endlosschleife auslösen.
func TestRAWLoop(t *testing.T) {
	tb := newTIFF("II*\x00")
	tb.ifd(16, []tEnt{{330, 4, 1, 16}, {273, 4, 1, 100}, {279, 4, 1, 50}}, 16)
	if l, _ := lenOf(t, tb.b, tiffLen); l != 150 {
		t.Errorf("Länge %d", l)
	}
}

func TestMIDILength(t *testing.T) {
	var b []byte
	b = append(b, "MThd\x00\x00\x00\x06\x00\x01\x00\x02\x01\xe0"...)
	for _, n := range []int{10, 300} {
		b = append(b, "MTrk"...)
		b = binary.BigEndian.AppendUint32(b, uint32(n))
		b = append(b, make([]byte, n)...)
	}
	want := int64(len(b))
	if l, _ := lenOf(t, b, midiLen); l != want {
		t.Errorf("MIDI: %d statt %d", l, want)
	}
}

// buildOLE baut eine minimale Office-Containerdatei (512-Byte-Sektoren) mit den angegebenen Streams.
func buildOLE(rootCLSID []byte, names ...string) []byte {
	const ss = 512
	dirN := (len(names) + 1 + 3) / 4
	dataStart := 1 + dirN
	total := dataStart + len(names)
	b := make([]byte, ss*(total+1))
	copy(b, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(b[24:], 0x3E)
	binary.LittleEndian.PutUint16(b[26:], 3)
	binary.LittleEndian.PutUint16(b[28:], 0xFFFE)
	binary.LittleEndian.PutUint16(b[30:], 9)
	binary.LittleEndian.PutUint16(b[32:], 6)
	binary.LittleEndian.PutUint32(b[44:], 1) // ein FAT-Sektor
	binary.LittleEndian.PutUint32(b[48:], 1) // Verzeichnis ab Sektor 1
	binary.LittleEndian.PutUint32(b[56:], 4096)
	binary.LittleEndian.PutUint32(b[60:], 0xFFFFFFFE)
	binary.LittleEndian.PutUint32(b[68:], 0xFFFFFFFE)
	for i := 0; i < 109; i++ {
		binary.LittleEndian.PutUint32(b[76+4*i:], 0xFFFFFFFF)
	}
	binary.LittleEndian.PutUint32(b[76:], 0)
	fat := b[ss:]
	for i := 0; i < ss/4; i++ {
		binary.LittleEndian.PutUint32(fat[4*i:], 0xFFFFFFFF)
	}
	binary.LittleEndian.PutUint32(fat[0:], 0xFFFFFFFD)
	for i := 1; i < total; i++ {
		v := uint32(0xFFFFFFFE)
		if i < dataStart-1 {
			v = uint32(i + 1)
		}
		binary.LittleEndian.PutUint32(fat[4*i:], v)
	}
	ent := func(i int, name string, typ byte, start uint32, size uint32) []byte {
		e := b[ss*(2)+128*i:]
		u := utf16.Encode([]rune(name))
		for k, c := range u {
			binary.LittleEndian.PutUint16(e[2*k:], c)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16(2*len(u)+2))
		e[66] = typ
		binary.LittleEndian.PutUint32(e[68:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(e[72:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(e[76:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(e[116:], start)
		binary.LittleEndian.PutUint32(e[120:], size)
		return e
	}
	root := ent(0, "Root Entry", 5, 0xFFFFFFFE, 0)
	copy(root[0x50:], rootCLSID)
	for i, n := range names {
		ent(i+1, n, 2, uint32(dataStart+i), 4096)
	}
	return b
}

func TestOLEKinds(t *testing.T) {
	for _, c := range []struct {
		clsid []byte
		names []string
		want  string
	}{
		{nil, []string{"WordDocument", "1Table"}, "doc"},
		{nil, []string{"Workbook"}, "xls"},
		{nil, []string{"PowerPoint Document"}, "ppt"},
		{nil, []string{"VisioDocument"}, "vsd"},
		{nil, []string{"Quill", "Contents"}, "pub"},
		{msiCLSID, []string{"\x05SummaryInformation"}, "msi"},
	} {
		b := buildOLE(c.clsid, c.names...)
		l, k := lenOf(t, b, oleLen)
		if k != c.want || l != int64(len(b)) {
			t.Errorf("%v: Art %q (erwartet %q), Länge %d (erwartet %d)", c.names, k, c.want, l, len(b))
		}
	}
}

func TestRAWSelection(t *testing.T) {
	has := func(sel, ext string) bool {
		for _, f := range FormatByExt([]string{sel}) {
			if f.Ext == ext {
				return true
			}
		}
		return false
	}
	if !has("nef", "tif") || !has("raw", "orf") || !has("raw", "rw2") || !has("rw2", "rw2") || !has("msi", "doc") || !has("mid", "mid") {
		t.Error("Auswahl per Endung greift nicht")
	}
}
