package carve

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// countDev zählt die Lesezugriffe aufs Laufwerk (wie ein Gerät ohne Zwischenspeicher).
type countDev struct {
	*testutil.MemDisk
	calls, bytes int64
}

func (d *countDev) ReadAt(p []byte, off int64) (int, error) {
	d.calls++
	d.bytes += int64(len(p))
	return d.MemDisk.ReadAt(p, off)
}
func (d *countDev) IsFile() bool { return false }
func (d *countDev) Direct() bool { return true }

// Der Lesepuffer muss für jeden Zugriff genau dasselbe liefern wie das direkte
// Lesen – auch mit Lesefehlern, am Laufwerksende und über Blockgrenzen.
func TestCacheReaderMatchesDirect(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	size := int64(40<<20 + 4096)
	m := testutil.NewMemDisk(size)
	r.Read(m.Data)
	for i := 0; i < 30; i++ {
		s := r.Int63n(size / 512)
		if s >= 16<<20/512 && s < (32<<20+4096)/512 {
			continue // der Suchblock wird nur gesetzt, wenn er fehlerfrei gelesen wurde
		}
		m.BadRead[s] = true
	}
	d := &countDev{MemDisk: m}
	direct := disk.NewAlignedReader(d)
	c := newCacheReader(d)
	c.setChunk(16<<20, m.Data[16<<20:32<<20+4096])
	for i := 0; i < 20000; i++ {
		var off int64
		switch r.Intn(4) {
		case 0:
			off = size - r.Int63n(8<<20) // nahe am Ende, auch dahinter
		case 1:
			off = int64(r.Intn(64)) * cacheWin // an Fenstergrenzen
		default:
			off = r.Int63n(size)
		}
		n := 1 + r.Intn(16)
		if r.Intn(10) == 0 {
			n = 1 + r.Intn(6<<20)
		}
		a, b := make([]byte, n), make([]byte, n)
		na, ea := direct.ReadAt(a, off)
		nb, eb := c.ReadAt(b, off)
		if na != nb || (ea == nil) != (eb == nil) || !bytes.Equal(a[:na], b[:nb]) {
			t.Fatalf("Zugriff %d (off %d, n %d): direkt %d/%v, gepuffert %d/%v", i, off, n, na, ea, nb, eb)
		}
	}
	if c.hits == 0 || c.loads == 0 {
		t.Fatalf("Puffer nicht benutzt (Treffer %d, Ladevorgänge %d)", c.hits, c.loads)
	}
}

// cacheMagics: feste Liste der Anfänge, die TestCarveCacheSameResults ausstreut. Bewusst nicht aus Formats
// gezogen: sonst verschiebt jeder neue Dateityp die Zufallszahlen und damit, wo die Lesefehler liegen.
// Nur Formate ohne Riesen-Fehlalarme (z. B. FLAC/LZ4 reichen weit und verdeckten die Testbilder).
var cacheMagics = []struct {
	ext, magic string
	at         int
}{
	{"jpg", "\xff\xd8\xff", 0}, {"png", "\x89PNG\r\n\x1a\n", 0}, {"gif", "GIF89a", 0}, {"gif", "GIF87a", 0}, {"bmp", "BM", 0},
	{"tif", "II*\x00", 0}, {"tif", "MM\x00*", 0}, {"mp4", "ftyp", 4}, {"mkv", "\x1a\x45\xdf\xa3", 0}, {"riff", "RIFF", 0},
	{"mp3", "ID3", 0}, {"ogg", "OggS\x00\x02", 0}, {"pdf", "%PDF-", 0}, {"zip", "PK\x03\x04", 0},
	{"doc", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1", 0}, {"sqlite", "SQLite format 3\x00", 0},
	{"7z", "7z\xbc\xaf\x27\x1c", 0}, {"gz", "\x1f\x8b\x08", 0}, {"exe", "MZ", 0},
}

// Die feste Liste muss zu den Dateitypen passen, sonst streut der Test ins Leere.
func TestCacheMagicsKnown(t *testing.T) {
	for _, c := range cacheMagics {
		ok := false
		for _, f := range Formats {
			ok = ok || f.Ext == c.ext && string(f.Magic) == c.magic && f.MagicAt == c.at
		}
		if !ok {
			t.Errorf("%s %q ab %d: so kein Dateityp mehr", c.ext, c.magic, c.at)
		}
	}
}

// Mit und ohne Lesepuffer (und mit paralleler Zustandsprüfung) müssen dieselben
// Dateien in derselben Reihenfolge mit demselben Inhalt herauskommen.
func TestCarveCacheSameResults(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	size := int64(48 << 20)
	m := testutil.NewMemDisk(size)
	r.Read(m.Data)
	for i := 0; i < 112; i++ {
		f := cacheMagics[r.Intn(len(cacheMagics))]
		off := int64(r.Intn(int(size-1<<20))) &^ 511
		copy(m.Data[off+int64(f.at):], f.magic)
	}
	// echte Dateien, teils über 16-MiB-Blockgrenzen
	jpg := testJPEG(t, 900, 700)
	for _, off := range []int64{1 << 20, 16<<20 - 100*512, 30 << 20, 40 << 20} {
		copy(m.Data[off:], jpg)
	}
	copy(m.Data[20<<20:], mp3Frames(3000))
	for i := 0; i < 5; i++ {
		m.BadRead[r.Int63n(size/512)] = true
	}
	run := func(nc bool) ([]Found, string) {
		noCache = nc
		defer func() { noCache = false }()
		out := t.TempDir()
		st, err := Run(&countDev{MemDisk: m}, Options{OutDir: out})
		if err != nil {
			t.Fatal(err)
		}
		for i := range st.Files {
			st.Files[i].Path = strings.TrimPrefix(st.Files[i].Path, out)
		}
		csv, _ := os.ReadFile(filepath.Join(out, "fpt-carve-bericht.csv"))
		return st.Files, strings.ReplaceAll(string(csv), out, "")
	}
	a, ca := run(true)
	b, cb := run(false)
	if !reflect.DeepEqual(a, b) || ca != cb {
		t.Fatalf("Ergebnisse weichen ab: ohne Puffer %d Funde, mit Puffer %d", len(a), len(b))
	}
	heil := 0
	for _, f := range b {
		if f.Ext == "jpg" && f.Health == "heil" {
			heil++
		}
	}
	t.Logf("%d identische Funde, %d heile JPEGs", len(b), heil)
	if heil < 4 {
		t.Fatalf("nur %d heile JPEGs (erwartet 4): %+v", heil, b)
	}
}

// Früher kostete eine MP3-Datei je Frame einen Laufwerkszugriff (≈10 000 je Lied).
func TestCarveFewDeviceReads(t *testing.T) {
	m := testutil.NewMemDisk(112 << 20)
	off := int64(1 << 20)
	for i := 0; i < 10; i++ {
		b := mp3Frames(10000)
		copy(m.Data[off:], b)
		off += (int64(len(b))/512 + 8) * 512
	}
	// Video über mehrere Suchblöcke: wird beim Herausschreiben gelesen, die Suche
	// überspringt diese Blöcke dann (nicht doppelt lesen)
	v := 64 << 20
	mp4 := make([]byte, 32+v+16)
	binary.BigEndian.PutUint32(mp4, 24)
	copy(mp4[4:], "ftypisomisomavc1")
	binary.BigEndian.PutUint32(mp4[24:], uint32(v+8))
	copy(mp4[28:], "mdat")
	rand.New(rand.NewSource(1)).Read(mp4[32 : 32+v])
	binary.BigEndian.PutUint32(mp4[32+v:], 16)
	copy(mp4[36+v:], "moov")
	copy(m.Data[off:], mp4)
	d := &countDev{MemDisk: m}
	st, err := Run(d, Options{OutDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if st.PerType["mp3"] != 10 || st.PerType["mp4"] != 1 {
		t.Fatalf("Funde: %v", st.PerType)
	}
	t.Logf("%d Zugriffe, %d MiB gelesen für %d MiB", d.calls, d.bytes>>20, len(m.Data)>>20)
	if d.calls > 200 || d.bytes > int64(len(m.Data))*5/4 {
		t.Fatalf("%d Zugriffe / %d MiB für 64 MiB – Lesepuffer wirkt nicht", d.calls, d.bytes>>20)
	}
}

func mp3Frames(n int) []byte {
	r := rand.New(rand.NewSource(int64(n)))
	b := []byte{'I', 'D', '3', 3, 0, 0, 0, 0, 0, 0}
	for i := 0; i < n; i++ {
		f := make([]byte, 417)
		r.Read(f)
		copy(f, []byte{0xFF, 0xFB, 0x90, 0x64})
		b = append(b, f...)
	}
	return b
}

func pdfDoc(body int, update bool) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n1 0 obj\n<</Length " + fmt.Sprint(body) + ">>\nstream\n")
	b.Write(bytes.Repeat([]byte{0x42}, body))
	b.WriteString("\nendstream\nendobj\nxref\n0 2\ntrailer\n<</Size 2>>\nstartxref\n9\n%%EOF\n")
	if update {
		b.WriteString("2 0 obj\n<</Type/Annot>>\nendobj\nxref\n0 1\ntrailer\n<</Prev 9>>\nstartxref\n99\n%%EOF\r\n")
	}
	return b.Bytes()
}

func TestPDFEnd(t *testing.T) {
	f := findFmt("pdf")
	cases := []struct {
		name  string
		data  []byte
		after []byte
		want  int
	}{
		{"einfach", pdfDoc(1000, false), bytes.Repeat([]byte{0xAB}, 4096), len(pdfDoc(1000, false))},
		{"inkrementell", pdfDoc(1000, true), bytes.Repeat([]byte{0xAB}, 4096), len(pdfDoc(1000, true))},
		// überschriebene Altversion im Rest des Clusters gehört nicht dazu
		{"Altversion dahinter", pdfDoc(1000, false), append([]byte("trailer<<>>\n%%EOF\n"), make([]byte, 4096)...), len(pdfDoc(1000, false))},
		{"Nullen dahinter", pdfDoc(1000, false), make([]byte, 4096), len(pdfDoc(1000, false))},
	}
	for _, c := range cases {
		buf := append(append(append([]byte{}, c.data...), c.after...), bytes.Repeat([]byte{0xCD}, 8192)...)
		l, _ := SafeLength(f, memX(buf), 0, int64(len(buf)))
		if l != int64(c.want) {
			t.Errorf("%s: Länge %d statt %d", c.name, l, c.want)
		}
	}
	// linearisiert: erstes %%EOF nach dem Seitenkopf, dann Objekte
	lin := []byte("%PDF-1.6\n1 0 obj<</Linearized 1>>endobj\ntrailer<<>>\nstartxref\n0\n%%EOF\n\n2 0 obj<<>>endobj\nxref\ntrailer<<>>\nstartxref\n50\n%%EOF\n")
	buf := append(append([]byte{}, lin...), bytes.Repeat([]byte{0xEE}, 4096)...)
	if l, _ := SafeLength(f, memX(buf), 0, int64(len(buf))); l != int64(len(lin)) {
		t.Errorf("linearisiert: Länge %d statt %d", l, len(lin))
	}
}

// Ein abgeschnittenes PDF (Ende überschrieben) darf nicht bis 2 GiB weiterlesen.
func TestPDFTruncatedStopsEarly(t *testing.T) {
	m := testutil.NewMemDisk(300 << 20)
	copy(m.Data[1<<20:], pdfDoc(200<<10, false)[:100<<10])
	d := &countDev{MemDisk: m}
	f := findFmt("pdf")
	l, _ := SafeLength(f, newCacheReader(d), 1<<20, f.Max)
	if l != 0 {
		t.Fatalf("abgeschnittenes PDF: Länge %d statt 0", l)
	}
	if d.bytes > 8<<20 {
		t.Fatalf("%d MiB gelesen, um ein abgeschnittenes PDF vor Nullen zu verwerfen", d.bytes>>20)
	}
	// ohne Nullen: höchstens pdfObjGap weit ohne Objekt
	r := rand.New(rand.NewSource(5))
	r.Read(m.Data[2<<20:])
	for i := 2 << 20; i+5 < len(m.Data); i++ { // keine zufälligen Schlüsselwörter
		if m.Data[i] == 'o' || m.Data[i] == '%' {
			m.Data[i] = 'x'
		}
	}
	d.bytes = 0
	if l, _ := SafeLength(f, newCacheReader(d), 1<<20, f.Max); l != 0 {
		t.Fatalf("Länge %d statt 0", l)
	}
	if d.bytes > pdfObjGap+(8<<20) {
		t.Fatalf("%d MiB gelesen (Grenze %d MiB)", d.bytes>>20, pdfObjGap>>20)
	}
}

func testJPEG(t *testing.T, w, h int) []byte {
	r := rand.New(rand.NewSource(int64(w * h)))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x/4 + r.Intn(30)), uint8(y/3 + r.Intn(30)), uint8((x + y) / 8), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
