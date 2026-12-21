package cert

import (
	"html"
	"strings"

	"github.com/flexit01/festplatten/internal/barcode"
	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/ui"
)

type codeLine struct {
	label, text string
	mods        []bool
}

// barcodes liefert die Strichcodes eines Zertifikats (Code 128): Inventarnummer und Seriennummer – so
// lassen sich Zertifikat und Laufwerk in Inventar- und Entsorgungssystemen per Handscanner zuordnen.
// Texte, die Code 128 nicht darstellen kann (Umlaute), bekommen keinen Strichcode.
func barcodes(p *Payload) []codeLine {
	var out []codeLine
	add := func(label, s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if m, err := barcode.Code128(s); err == nil {
			out = append(out, codeLine{label, s, m})
		}
	}
	add("Inventarnr.", p.AssetTag)
	if p.Device != nil {
		add("Seriennummer", p.Device.Serial)
	}
	return out
}

func barcodesHTML(p *Payload) string {
	var b strings.Builder
	for _, c := range barcodes(p) {
		b.WriteString(`<figure class="bc">` + barcode.SVG(c.mods, 1.4, 42) + `<figcaption>` + html.EscapeString(ui.T(c.label)+" "+c.text) + `</figcaption></figure>`)
	}
	if b.Len() == 0 {
		return ""
	}
	return `<div class="bcs">` + b.String() + `</div>`
}

// barcodesPDF zeichnet die Strichcodes untereinander ab (x, y) in höchstens maxW Breite; liefert das untere Ende.
func barcodesPDF(d *pdf.Doc, p *Payload, x, y, maxW float64) float64 {
	for _, c := range barcodes(p) {
		mw := maxW / float64(len(c.mods)+2*barcode.Quiet)
		if mw > 1.1 {
			mw = 1.1
		}
		if mw < 0.6 { // zu dicht für Handscanner – dann lieber keinen
			continue
		}
		d.Color(0.34, 0.38, 0.42)
		d.Text(x, y+7, pdf.Helvetica, 7.5, ui.T(c.label)+" "+c.text)
		d.Color(0, 0, 0)
		for _, r := range barcode.Runs(c.mods) {
			d.Rect(x+float64(r[0]+barcode.Quiet)*mw, y+10, float64(r[1])*mw, 24)
		}
		y += 40
	}
	return y
}
