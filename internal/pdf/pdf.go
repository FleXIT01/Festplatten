// Package pdf erzeugt einfache PDF-Dokumente (A4, Text in Helvetica/Courier, Linien, Flächen) ohne
// Fremdbibliotheken – für Zertifikate, die ohne Browser als PDF vorliegen sollen. Text wird in
// WinAnsi (Windows-1252) kodiert, deutsche Umlaute und ß sind damit darstellbar.
package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"unicode/utf16"
)

// Schriften
const (
	Helvetica     = "F1"
	HelveticaBold = "F2"
	Courier       = "F3"
)

// A4 in Punkt
const (
	Width  = 595.28
	Height = 841.89
)

// Doc ist ein PDF-Dokument im Aufbau.
type Doc struct {
	pages  []*bytes.Buffer
	cur    *bytes.Buffer
	Title  string
	images []pdfImage
}

type pdfImage struct {
	w, h int
	data []byte // zlib-komprimierte RGB-Daten
}

// Image bettet ein PNG/JPEG/GIF (als RGB) an Position x,y (obere linke Ecke) mit Breite/Höhe w,h ein.
func (d *Doc) Image(imgBytes []byte, x, y, w, h float64) error {
	m, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return err
	}
	b := m.Bounds()
	iw, ih := b.Dx(), b.Dy()
	rgb := make([]byte, 0, iw*ih*3)
	for yy := b.Min.Y; yy < b.Max.Y; yy++ {
		for xx := b.Min.X; xx < b.Max.X; xx++ {
			r, g, bl, a := m.At(xx, yy).RGBA()
			paper := 0xFFFF - a // Durchsichtiges zeigt das weiße Papier
			rgb = append(rgb, byte((r+paper)>>8), byte((g+paper)>>8), byte((bl+paper)>>8))
		}
	}
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(rgb)
	zw.Close()
	idx := len(d.images)
	d.images = append(d.images, pdfImage{iw, ih, z.Bytes()})
	// Bild platzieren (PDF-Ursprung unten links)
	fmt.Fprintf(d.cur, "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n", w, h, x, Height-y-h, idx)
	return nil
}

// New beginnt ein Dokument mit der ersten Seite.
func New(title string) *Doc {
	d := &Doc{Title: title}
	d.AddPage()
	return d
}

// AddPage beginnt eine neue Seite.
func (d *Doc) AddPage() {
	d.cur = &bytes.Buffer{}
	d.pages = append(d.pages, d.cur)
}

// Pages liefert die Anzahl der Seiten.
func (d *Doc) Pages() int { return len(d.pages) }

// extraGlyphs belegt in WinAnsi ungenutzte bzw. in Texten nie vorkommende Plätze (freistehende
// Akzente, ƒ, †, ‡, ˆ, ˜, ¤, ¦) mit den polnischen Buchstaben, die WinAnsi fehlen (über /Differences).
var extraGlyphs = []struct {
	r    rune
	code byte
	name string
}{
	{'ą', 0x81, "aogonek"}, {'ć', 0x8D, "cacute"}, {'ę', 0x8F, "eogonek"}, {'ł', 0x90, "lslash"},
	{'ń', 0x9D, "nacute"}, {'ś', 0x83, "sacute"}, {'ź', 0x86, "zacute"}, {'ż', 0x87, "zdotaccent"},
	{'Ą', 0x88, "Aogonek"}, {'Ć', 0x98, "Cacute"}, {'Ę', 0xA4, "Eogonek"}, {'Ł', 0xA6, "Lslash"},
	{'Ń', 0xA8, "Nacute"}, {'Ś', 0xAF, "Sacute"}, {'Ź', 0xB4, "Zacute"}, {'Ż', 0xB8, "Zdotaccent"},
}

var extra = func() map[rune]byte {
	m := map[rune]byte{}
	for _, g := range extraGlyphs {
		m[g.r] = g.code
	}
	return m
}()

// reused: Ersatz für die Zeichen, deren Platz die polnischen Buchstaben belegen.
var reused = map[rune]byte{'ƒ': 'f', '†': '+', '‡': '+', 'ˆ': '^', '˜': '~', '¤': '?', '¦': '|', '¨': '"', '¯': '-', '´': '\'', '¸': ','}

// fontEncoding: WinAnsi plus die polnischen Buchstaben.
func fontEncoding() string {
	var b strings.Builder
	b.WriteString("<< /Type /Encoding /BaseEncoding /WinAnsiEncoding /Differences [")
	for _, g := range extraGlyphs {
		fmt.Fprintf(&b, " %d /%s", g.code, g.name)
	}
	b.WriteString(" ] >>")
	return b.String()
}

// winAnsi kodiert Text für die Standardschriften (nicht darstellbare Zeichen werden zu „?“).
func winAnsi(s string) []byte {
	special := map[rune]byte{'€': 0x80, '‚': 0x82, '„': 0x84, '…': 0x85, '‰': 0x89, '‹': 0x8B, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94,
		'•': 0x95, '–': 0x96, '—': 0x97, '™': 0x99, '›': 0x9B, '✔': 0, '✖': 0, '·': 0xB7, '→': 0, '≤': 0, '≥': 0}
	var b []byte
	for _, r := range s {
		if v, ok := special[r]; ok {
			if v == 0 {
				switch r {
				case '✔':
					b = append(b, []byte("OK")...)
				case '✖':
					b = append(b, 'X')
				case '→':
					b = append(b, []byte("->")...)
				case '≤':
					b = append(b, []byte("<=")...)
				case '≥':
					b = append(b, []byte(">=")...)
				}
				continue
			}
			b = append(b, v)
			continue
		}
		if v, ok := extra[r]; ok {
			b = append(b, v)
			continue
		}
		if v, ok := reused[r]; ok { // Plätze sind mit polnischen Buchstaben belegt
			b = append(b, v)
			continue
		}
		switch {
		case r < 0x80 && r >= 0x20:
			b = append(b, byte(r))
		case r >= 0xA0 && r <= 0xFF:
			b = append(b, byte(r))
		case r == '\t':
			b = append(b, ' ')
		default:
			b = append(b, '?')
		}
	}
	var out []byte
	for _, c := range b {
		if c == '(' || c == ')' || c == '\\' {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	return out
}

// Text schreibt eine Zeile; y von oben gemessen.
func (d *Doc) Text(x, y float64, font string, size float64, s string) {
	fmt.Fprintf(d.cur, "BT /%s %.2f Tf %.2f %.2f Td (", font, size, x, Height-y)
	d.cur.Write(winAnsi(s))
	d.cur.WriteString(") Tj ET\n")
}

// Color setzt die Füll- und Textfarbe (0–1).
func (d *Doc) Color(r, g, b float64) { fmt.Fprintf(d.cur, "%.3f %.3f %.3f rg\n", r, g, b) }

// Line zeichnet eine Linie (Graustufe gray, Stärke w).
func (d *Doc) Line(x1, y1, x2, y2, w, gray float64) {
	fmt.Fprintf(d.cur, "%.3f G %.2f w %.2f %.2f m %.2f %.2f l S\n", gray, w, x1, Height-y1, x2, Height-y2)
}

// Rect füllt ein Rechteck in der aktuellen Farbe (x, y = linke obere Ecke).
func (d *Doc) Rect(x, y, w, h float64) {
	fmt.Fprintf(d.cur, "%.2f %.2f %.2f %.2f re f\n", x, Height-y-h, w, h)
}

// Wrap bricht Text nach höchstens n Zeichen je Zeile um (an Leerzeichen, sonst hart).
func Wrap(s string, n int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		r := []rune(para)
		for len(r) > n {
			cut := n
			for i := n; i > n/2; i-- {
				if r[i] == ' ' {
					cut = i
					break
				}
			}
			out = append(out, strings.TrimSpace(string(r[:cut])))
			r = []rune(strings.TrimLeft(string(r[cut:]), " "))
		}
		out = append(out, string(r))
	}
	return out
}

// utf16Hex: Der Titel steht außerhalb der Seiten, für ihn gilt die Kodierung der Schriften nicht.
func utf16Hex(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	return b.String() + ">"
}

// Bytes liefert das fertige PDF.
func (d *Doc) Bytes() []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	n := len(d.pages)
	// 1 Katalog, 2 Seitenbaum, 3–5 Schriften, 6 Info, dann je Seite: Seite + Inhalt
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	var kids []string
	for i := 0; i < n; i++ {
		kids = append(kids, fmt.Sprintf("%d 0 R", 7+2*i))
	}
	obj(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", n, strings.Join(kids, " ")))
	for _, f := range []string{"Helvetica", "Helvetica-Bold", "Courier"} {
		obj("<< /Type /Font /Subtype /Type1 /BaseFont /" + f + " /Encoding " + fontEncoding() + " >>")
	}
	obj("<< /Title " + utf16Hex(d.Title) + " /Producer (Festplatten-Toolkit) >>")
	// Bild-XObjects liegen hinter allen Seitenobjekten: Objektnummer = 7 + 2*n + idx
	imgBase := 7 + 2*n
	var xobj string
	if len(d.images) > 0 {
		var sb strings.Builder
		sb.WriteString(" /XObject <<")
		for idx := range d.images {
			fmt.Fprintf(&sb, " /Im%d %d 0 R", idx, imgBase+idx)
		}
		sb.WriteString(" >>")
		xobj = sb.String()
	}
	for i, p := range d.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >>%s >> /Contents %d 0 R >>", Width, Height, xobj, 8+2*i))
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(p.Bytes())
		zw.Close()
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offs), z.Len())
		b.Write(z.Bytes())
		b.WriteString("\nendstream\nendobj\n")
	}
	for _, im := range d.images {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>\nstream\n", len(offs), im.w, im.h, len(im.data))
		b.Write(im.data)
		b.WriteString("\nendstream\nendobj\n")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}
