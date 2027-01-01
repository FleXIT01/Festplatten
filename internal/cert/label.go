package cert

import (
	"fmt"
	"html"
	"strings"

	"github.com/flexit01/festplatten/internal/barcode"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// LabelText ist der Inhalt des QR-Codes auf einem Etikett: mit jedem Handy lesbar und
// eindeutig dem signierten Zertifikat zuordenbar.
func LabelText(p *Payload) string {
	s := "FPT-Zertifikat " + p.CertificateID
	if p.Device != nil && p.Device.Serial != "" {
		s += "\nSN " + p.Device.Serial
	}
	s += "\n" + p.Result + " " + p.Created.Format("2006-01-02")
	return s
}

// RenderLabels erzeugt einen druckbaren Etikettenbogen: format "a4" (3 × 8 Etiketten 70 × 37 mm,
// z. B. Zweckform 3475) oder "62x29" (Endlosetiketten, z. B. Brother DK-11209, eines je Seite).
func RenderLabels(ps []*Payload, format string) string {
	e := html.EscapeString
	page, label := "size: A4; margin: 0", "width:70mm;height:37mm"
	grid := "display:grid;grid-template-columns:repeat(3,70mm);grid-auto-rows:37mm"
	if format == "62x29" {
		page, label, grid = "size: 62mm 29mm; margin: 0", "width:62mm;height:29mm;page-break-after:always", "display:block"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="%s"><head><meta charset="utf-8"><title>%s (%d)</title><style>
@page { %s }
body{margin:0;font-family:Arial,Helvetica,sans-serif;color:#000}
.sheet{%s}
.l{%s;box-sizing:border-box;padding:2mm 2.5mm;display:flex;gap:2mm;align-items:center;overflow:hidden}
.l>svg{flex:0 0 auto;width:22mm;height:22mm}
.l.wb{flex-wrap:wrap;align-content:center;row-gap:1mm}.l.wb>svg{width:16mm;height:16mm}.l.wb .t{flex:1}
.b{flex:0 0 100%%;text-align:center}.b svg{display:block;width:100%%;height:6mm}
.t{font-size:7.2pt;line-height:1.25;min-width:0}
.t b{font-size:9.5pt;display:block}
.t .m{font-family:Consolas,monospace;font-size:6.6pt;word-break:break-all}
.ok{color:#000}.bad{text-decoration:underline}
@media screen{body{background:#eee}.sheet{background:#fff;margin:8mm auto;width:max-content;box-shadow:0 0 6px #999}.l{outline:1px dashed #bbb}.np{text-align:center;margin:12px}}
@media print{.np{display:none}}
</style></head><body><div class="np"><button onclick="print()">%s</button> – %s</div><div class="sheet">`, htmlLang(), e(ui.T("Etiketten")), len(ps), page, grid, label, e(ui.T("Drucken")), e(ui.Tf("%d Etikett(en), Format %s", len(ps), format)))
	for _, p := range ps {
		c, err := qr.Encode(LabelText(p))
		svg := ""
		if err == nil {
			svg = c.SVG(80)
		}
		res := ui.T("GELÖSCHT") + " ✔"
		cls := "ok"
		switch {
		case p.Kind == KindWork && p.Result == "ERFOLGREICH":
			res = ui.T("ERLEDIGT") + " ✔" // nie „gelöscht“: Die Daten sind noch da
		case p.Kind == "destruction" && p.Result == "ERFOLGREICH":
			res = ui.T("VERNICHTET") + " ✔"
		case p.Result != "ERFOLGREICH":
			res, cls = ui.TE(p.Result)+" ✖", "bad"
		}
		model, serial, size := "", "", ""
		if d := p.Device; d != nil {
			model, serial = d.Model, d.Serial
			if d.Size > 0 {
				size = strings.SplitN(humanSize(d.Size), " (", 2)[0]
			}
		}
		extra := strings.Trim(strings.Join([]string{p.Customer, p.AssetTag}, " · "), " ·")
		cls2, bc := "l", ""
		if m, err := barcode.Code128(strings.TrimSpace(p.AssetTag)); err == nil { // Inventarnummer zum Einscannen
			cls2, bc = "l wb", `<div class="b">`+barcode.SVG(m, 1, 20)+`</div>`
		}
		fmt.Fprintf(&b, `<div class="%s">%s<div class="t"><b class="%s">%s</b>%s<br>SN <span class="m">%s</span><br>%s · %s<br>%s<br><span class="m">%s</span></div>%s</div>`,
			cls2, svg, cls, e(res), e(trunc(model, 34)), e(serial), e(size), e(p.Created.Format("02.01.2006")), e(trunc(shortStd(p.Standard)+tern(extra != "", " · "+extra, ""), 40)), e(p.CertificateID[:8]), bc)
	}
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func shortStd(s string) string {
	if i := strings.Index(s, " ("); i > 0 {
		return s[:i]
	}
	return s
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func tern(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}
