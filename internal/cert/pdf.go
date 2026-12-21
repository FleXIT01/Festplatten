package cert

import (
	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// RenderPDF erzeugt das Zertifikat als PDF (A4) – druckfertig ohne Browser, mit QR-Code der
// Zertifikat-ID. Inhalt wie HTML/TXT; maßgeblich für die Echtheit bleibt die signierte JSON-Datei.
func RenderPDF(p *Payload, env *Envelope) []byte {
	title := certTitle(p)
	d := pdf.New(title + " " + p.CertificateID)
	const left, right = 50.0, 545.0
	y := 70.0
	d.Color(0.04, 0.41, 0.85)
	d.Rect(left, 40, right-left, 3)
	d.Color(0, 0, 0)
	d.Text(left, y, pdf.HelveticaBold, 22, title)
	d.Text(left, y+18, pdf.Helvetica, 10, kindName(p.Kind))
	// Ergebnis als farbiges Feld rechts
	if p.Result == "ERFOLGREICH" {
		d.Color(0.10, 0.50, 0.22)
	} else {
		d.Color(0.81, 0.13, 0.18)
	}
	d.Rect(right-150, y-20, 150, 28)
	d.Color(1, 1, 1)
	d.Text(right-140, y-1, pdf.HelveticaBold, 13, ui.TE(p.Result))
	d.Color(0, 0, 0)
	// QR-Code der Zertifikat-ID
	if c, err := qr.Encode(LabelText(p)); err == nil {
		m := 2.0
		ox, oy := right-float64(c.Size)*m, y+18.0
		for yy := 0; yy < c.Size; yy++ {
			for xx := 0; xx < c.Size; xx++ {
				if c.Black(xx, yy) {
					d.Rect(ox+float64(xx)*m, oy+float64(yy)*m, m, m)
				}
			}
		}
		y = oy + float64(c.Size)*m + 10
	} else {
		y += 40
	}
	// Strichcodes (Inventar- und Seriennummer) links neben dem QR-Code
	if by := barcodesPDF(d, p, left, 100, 300); by+6 > y {
		y = by + 6
	}
	// Fußzeile auf jeder Seite: Werkzeug, Zertifikat-ID und Seitennummer – damit auch lose
	// Ausdrucke eindeutig einem Zertifikat zuzuordnen sind.
	foot := func() {
		d.Color(0.55, 0.58, 0.62)
		d.Line(left, 822, right, 822, 0.4, 0.82)
		d.Text(left, 832, pdf.Helvetica, 7.5, p.Tool+" "+p.ToolVersion+"  ·  "+ui.T("Zertifikat")+" "+p.CertificateID)
		d.Text(right-48, 832, pdf.Helvetica, 7.5, ui.Tf("Seite %d", d.Pages()))
		d.Color(0, 0, 0)
	}
	newPage := func() {
		foot()
		d.AddPage()
		y = 60
	}
	for _, r := range rows(p) {
		lines := pdf.Wrap(r[1], 62)
		// Lange Beschriftungen (v. a. in anderen Sprachen) umbrechen statt in die Wertespalte zu laufen.
		labels := pdf.Wrap(r[0], 30)
		n := len(lines)
		if len(labels) > n {
			n = len(labels)
		}
		h := float64(n)*12 + 6
		if y+h > 760 {
			newPage()
		}
		d.Color(0.34, 0.38, 0.42)
		for i, l := range labels {
			d.Text(left, y+9+float64(i)*12, pdf.HelveticaBold, 9, l)
		}
		d.Color(0, 0, 0)
		for i, l := range lines {
			d.Text(left+165, y+9+float64(i)*12, pdf.Helvetica, 10, l)
		}
		y += h
		d.Line(left, y, right, y, 0.4, 0.82)
	}
	y += 22
	if y > 640 {
		newPage()
	}
	d.Text(left, y, pdf.HelveticaBold, 12, ui.T("Digitale Signatur"))
	y += 16
	for _, kv := range [][2]string{{ui.T("Algorithmus"), "Ed25519"}, {ui.T("Schlüssel-Fingerabdruck"), env.Fingerprint}, {ui.T("Öffentlicher Schlüssel"), env.PublicKey}, {ui.T("Signatur"), env.Signature}} {
		d.Text(left, y, pdf.HelveticaBold, 8, kv[0]+":")
		y += 10
		for _, l := range pdf.Wrap(kv[1], 88) {
			d.Text(left, y, pdf.Courier, 7.5, l)
			y += 9.5
		}
		y += 3
	}
	y += 6
	for _, l := range pdf.Wrap(ui.T("Die Echtheit lässt sich mit „fpt cert verify“ und der zugehörigen JSON-Datei prüfen. Jede nachträgliche Änderung macht die Signatur ungültig."), 100) {
		d.Color(0.34, 0.38, 0.42)
		d.Text(left, y, pdf.Helvetica, 8.5, l)
		y += 11
	}
	d.Color(0, 0, 0)
	if y > 760 {
		newPage()
	}
	sy := 800.0
	for i, s := range []string{ui.T("Ort, Datum"), ui.T("Unterschrift Bearbeiter"), ui.T("Unterschrift Prüfer")} {
		x := left + float64(i)*170
		d.Line(x, sy, x+150, sy, 0.6, 0)
		d.Text(x, sy+11, pdf.Helvetica, 8, s)
	}
	foot()
	return d.Bytes()
}
