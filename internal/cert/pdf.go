package cert

import (
	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// Ränder der A4-Seite.
const pdfLeft, pdfRight = 50.0, 545.0

// certPDF ist das Zertifikat im Aufbau: Dokument, Inhalt und Höhe der nächsten Zeile.
type certPDF struct {
	d *pdf.Doc
	p *Payload
	y float64
}

// RenderPDF erzeugt das Zertifikat als PDF (A4) – druckfertig ohne Browser, mit QR-Code der
// Zertifikat-ID. Inhalt wie HTML/TXT; maßgeblich für die Echtheit bleibt die signierte JSON-Datei.
func RenderPDF(p *Payload, env *Envelope) []byte {
	title := certTitle(p)
	z := &certPDF{d: pdf.New(title + " " + p.CertificateID), p: p}
	z.head(title)
	z.table()
	z.signature(env)
	z.signLines()
	z.foot()
	return z.d.Bytes()
}

// head setzt Titel, Ergebnisfeld, QR-Code und Strichcodes.
func (z *certPDF) head(title string) {
	d, p := z.d, z.p
	z.y = 70.0
	d.Color(0.04, 0.41, 0.85)
	d.Rect(pdfLeft, 40, pdfRight-pdfLeft, 3)
	d.Color(0, 0, 0)
	d.Text(pdfLeft, z.y, pdf.HelveticaBold, 22, title)
	d.Text(pdfLeft, z.y+18, pdf.Helvetica, 10, kindName(p.Kind))
	// Ergebnis als farbiges Feld rechts
	if p.Result == "ERFOLGREICH" {
		d.Color(0.10, 0.50, 0.22)
	} else {
		d.Color(0.81, 0.13, 0.18)
	}
	d.Rect(pdfRight-150, z.y-20, 150, 28)
	d.Color(1, 1, 1)
	d.Text(pdfRight-140, z.y-1, pdf.HelveticaBold, 13, ui.TE(p.Result))
	d.Color(0, 0, 0)
	// QR-Code der Zertifikat-ID
	if c, err := qr.Encode(LabelText(p)); err == nil {
		m := 2.0
		ox, oy := pdfRight-float64(c.Size)*m, z.y+18.0
		for yy := 0; yy < c.Size; yy++ {
			for xx := 0; xx < c.Size; xx++ {
				if c.Black(xx, yy) {
					d.Rect(ox+float64(xx)*m, oy+float64(yy)*m, m, m)
				}
			}
		}
		z.y = oy + float64(c.Size)*m + 10
	} else {
		z.y += 40
	}
	// Strichcodes (Inventar- und Seriennummer) links neben dem QR-Code
	if by := barcodesPDF(d, p, pdfLeft, 100, 300); by+6 > z.y {
		z.y = by + 6
	}
}

// foot setzt die Fußzeile jeder Seite: Werkzeug, Zertifikat-ID und Seitennummer – damit auch lose
// Ausdrucke eindeutig einem Zertifikat zuzuordnen sind.
func (z *certPDF) foot() {
	d, p := z.d, z.p
	d.Color(0.55, 0.58, 0.62)
	d.Line(pdfLeft, 822, pdfRight, 822, 0.4, 0.82)
	d.Text(pdfLeft, 832, pdf.Helvetica, 7.5, p.Tool+" "+p.ToolVersion+"  ·  "+ui.T("Zertifikat")+" "+p.CertificateID)
	d.Text(pdfRight-48, 832, pdf.Helvetica, 7.5, ui.Tf("Seite %d", d.Pages()))
	d.Color(0, 0, 0)
}

func (z *certPDF) newPage() {
	z.foot()
	z.d.AddPage()
	z.y = 60
}

// table setzt die Angaben als zweispaltige Tabelle.
func (z *certPDF) table() {
	d := z.d
	for _, r := range rows(z.p) {
		lines := pdf.Wrap(r[1], 62)
		// Lange Beschriftungen (v. a. in anderen Sprachen) umbrechen statt in die Wertespalte zu laufen.
		labels := pdf.Wrap(r[0], 30)
		n := len(lines)
		if len(labels) > n {
			n = len(labels)
		}
		h := float64(n)*12 + 6
		if z.y+h > 760 {
			z.newPage()
		}
		d.Color(0.34, 0.38, 0.42)
		for i, l := range labels {
			d.Text(pdfLeft, z.y+9+float64(i)*12, pdf.HelveticaBold, 9, l)
		}
		d.Color(0, 0, 0)
		for i, l := range lines {
			d.Text(pdfLeft+165, z.y+9+float64(i)*12, pdf.Helvetica, 10, l)
		}
		z.y += h
		d.Line(pdfLeft, z.y, pdfRight, z.y, 0.4, 0.82)
	}
}

// signature setzt den Block der digitalen Signatur samt Hinweis zur Prüfung.
func (z *certPDF) signature(env *Envelope) {
	d := z.d
	z.y += 22
	if z.y > 640 {
		z.newPage()
	}
	d.Text(pdfLeft, z.y, pdf.HelveticaBold, 12, ui.T("Digitale Signatur"))
	z.y += 16
	for _, kv := range [][2]string{{ui.T("Algorithmus"), "Ed25519"}, {ui.T("Schlüssel-Fingerabdruck"), env.Fingerprint}, {ui.T("Öffentlicher Schlüssel"), env.PublicKey}, {ui.T("Signatur"), env.Signature}} {
		d.Text(pdfLeft, z.y, pdf.HelveticaBold, 8, kv[0]+":")
		z.y += 10
		for _, l := range pdf.Wrap(kv[1], 88) {
			d.Text(pdfLeft, z.y, pdf.Courier, 7.5, l)
			z.y += 9.5
		}
		z.y += 3
	}
	z.y += 6
	for _, l := range pdf.Wrap(ui.T("Die Echtheit lässt sich mit „fpt cert verify“ und der zugehörigen JSON-Datei prüfen. Jede nachträgliche Änderung macht die Signatur ungültig."), 100) {
		d.Color(0.34, 0.38, 0.42)
		d.Text(pdfLeft, z.y, pdf.Helvetica, 8.5, l)
		z.y += 11
	}
	d.Color(0, 0, 0)
}

// signLines setzt die Unterschriftszeilen am Fuß der letzten Seite.
func (z *certPDF) signLines() {
	d := z.d
	if z.y > 760 {
		z.newPage()
	}
	sy := 800.0
	for i, s := range []string{ui.T("Ort, Datum"), ui.T("Unterschrift Bearbeiter"), ui.T("Unterschrift Prüfer")} {
		x := pdfLeft + float64(i)*170
		d.Line(x, sy, x+150, sy, 0.6, 0)
		d.Text(x, sy+11, pdf.Helvetica, 8, s)
	}
}
