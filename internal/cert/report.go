package cert

import (
	"fmt"
	"sort"
	"time"

	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/ui"
)

// RenderReportPDF erzeugt einen Sammel-Löschbericht (ein Nachweis für viele Laufwerke) als PDF.
// logoPNG: rohe PNG-Bytes (optional) fürs Firmenlogo oben. title/org erscheinen im Kopf.
func RenderReportPDF(ps []*Payload, title, org string, logoPNG []byte) []byte {
	sort.Slice(ps, func(i, j int) bool { return ps[i].Created.Before(ps[j].Created) })
	d := pdf.New(title)
	const left, right = 40.0, 555.0
	y := 60.0
	if len(logoPNG) > 0 {
		if err := d.Image(logoPNG, left, 36, 120, 40); err == nil {
			y = 90.0
		}
	}
	d.Color(0.04, 0.41, 0.85)
	d.Rect(left, y+6, right-left, 3)
	d.Color(0, 0, 0)
	d.Text(left, y, pdf.HelveticaBold, 20, title)
	if org != "" {
		d.Text(left, y+22, pdf.Helvetica, 11, org)
	}
	ok, fail := 0, 0
	for _, p := range ps {
		if p.Result == "ERFOLGREICH" {
			ok++
		} else {
			fail++
		}
	}
	d.Text(left, y+40, pdf.Helvetica, 10, ui.Tf("Erstellt: %s   ·   %d Laufwerke   ·   %d erfolgreich   ·   %d fehlgeschlagen",
		time.Now().Format("02.01.2006 15:04"), len(ps), ok, fail))

	ty := y + 66
	cols := []struct {
		x float64
		h string
	}{{left, ui.T("Datum")}, {left + 90, ui.T("Gerät")}, {left + 240, ui.T("Seriennr.")}, {left + 350, ui.T("Verfahren")}, {right - 60, ui.T("Ergebnis")}}
	d.Color(0.34, 0.38, 0.41)
	for _, c := range cols {
		d.Text(c.x, ty, pdf.HelveticaBold, 9, c.h)
	}
	d.Color(0.82, 0.84, 0.87)
	d.Line(left, ty+4, right, ty+4, 0.5, 0.7)
	d.Color(0, 0, 0)
	ty += 18
	for _, p := range ps {
		if ty > 800 {
			d.AddPage()
			ty = 60
		}
		dev, serial, std := "", "", shortStd(p.Standard)
		if p.Device != nil {
			dev = trunc(p.Device.Model, 26)
			serial = trunc(p.Device.Serial, 18)
		}
		d.Text(left, ty, pdf.Helvetica, 9, p.Created.Format("02.01.06 15:04"))
		d.Text(left+90, ty, pdf.Helvetica, 9, dev)
		d.Text(left+240, ty, pdf.Courier, 8, serial)
		d.Text(left+350, ty, pdf.Helvetica, 8, trunc(std, 32))
		if p.Result == "ERFOLGREICH" {
			d.Color(0.10, 0.50, 0.22)
			d.Text(right-60, ty, pdf.HelveticaBold, 9, "OK")
		} else {
			d.Color(0.81, 0.13, 0.18)
			d.Text(right-60, ty, pdf.HelveticaBold, 9, ui.T("FEHLER"))
		}
		d.Color(0, 0, 0)
		ty += 15
	}
	ty += 30
	d.Text(left, ty, pdf.Helvetica, 9, fmt.Sprintf("%-32s__________________________    %s: ______________", ui.T("Unterschrift Verantwortliche/r")+":", ui.T("Datum")))
	d.Text(left, ty+26, pdf.Helvetica, 9, fmt.Sprintf("%-32s__________________________    %s: ______________", ui.T("Zeuge / Zweitprüfung")+":", ui.T("Datum")))
	return d.Bytes()
}
