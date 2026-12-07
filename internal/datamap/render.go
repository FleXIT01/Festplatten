package datamap

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"time"
)

// Image zeichnet die Karte: je Bildpunkt ein Bereich, zeilenweise von links oben nach rechts unten.
// Bildpunkte mit mehreren Arten sind etwas abgedunkelt.
func (m *Map) Image() image.Image {
	w := m.Width
	if w < 1 {
		w = 1
	}
	h := (len(m.Pixels) + w - 1) / w
	if h < 1 {
		h = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for i, c := range m.Pixels {
		col := c.Color()
		if m.Mixed[i] && c != Unreadable {
			for k := range col {
				col[k] = uint8(int(col[k]) * 85 / 100)
			}
		}
		img.SetRGBA(i%w, i/w, color.RGBA{col[0], col[1], col[2], 255})
	}
	return img
}

// WritePNG schreibt die Karte als PNG.
func (m *Map) WritePNG(w io.Writer) error { return png.Encode(w, m.Image()) }

// WriteHTML schreibt eine eigenständige Seite mit Karte, Legende, Anteilen und den größten Bereichen.
// Beim Zeigen mit der Maus nennt sie Position und Art.
func (m *Map) WriteHTML(w io.Writer, source string, when time.Time) error {
	var pngBuf bytes.Buffer
	if err := m.WritePNG(&pngBuf); err != nil {
		return err
	}
	scanned := m.Scanned()
	var b strings.Builder
	esc := html.EscapeString
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8"><title>Datenkarte %s</title>
<style>body{font:14px system-ui,sans-serif;margin:24px;color:#222;max-width:1100px}h1{font-size:20px;margin:0 0 4px}
.mut{color:#666}.map{image-rendering:pixelated;image-rendering:crisp-edges;width:100%%;max-width:1024px;border:1px solid #ccc;cursor:crosshair}
table{border-collapse:collapse;margin:12px 0}td,th{padding:4px 10px;border-bottom:1px solid #eee;text-align:left;vertical-align:top}
td.n{text-align:right;font-variant-numeric:tabular-nums}.sw{display:inline-block;width:14px;height:14px;border:1px solid #999;vertical-align:-2px;margin-right:6px}
#pos{font-family:monospace;min-height:1.4em;margin:6px 0}</style></head><body>
<h1>Datenkarte</h1><div class="mut">%s · %s · erstellt %s</div>
`, esc(source), esc(source), esc(human(m.Size)), when.Format("02.01.2006 15:04"))
	note := ""
	if m.Step > Block {
		note = fmt.Sprintf(" Stichprobe: je %s ein Block von 64 KiB ausgewertet – Anteile hochgerechnet.", human(m.Step))
	}
	if m.Stopped {
		note += " Abgebrochen – die Karte zeigt nur den ausgewerteten Teil."
	}
	fmt.Fprintf(&b, `<p>Jeder Bildpunkt steht für %s, zeilenweise von links oben (Anfang) nach rechts unten (Ende).
Bereich %s – %s.%s Etwas dunklere Punkte enthalten mehrere Arten; Lesefehler werden immer gezeigt.</p>
<img class="map" id="map" alt="Datenkarte" src="data:image/png;base64,%s"><div id="pos" class="mut">Mit der Maus über die Karte fahren: Position und Art.</div>
<table><tr><th>Art</th><th class="n">Anteil</th><th class="n">Größe</th><th>Bedeutung</th></tr>
`, human(m.PerPixel*m.Step), human(m.Start), human(m.End), esc(note), base64.StdEncoding.EncodeToString(pngBuf.Bytes()))
	for c := Class(0); c < NumClasses; c++ {
		if m.Bytes[c] == 0 {
			continue
		}
		col := c.Color()
		fmt.Fprintf(&b, `<tr><td><span class="sw" style="background:rgb(%d,%d,%d)"></span>%s</td><td class="n">%.1f %%</td><td class="n">%s</td><td>%s</td></tr>
`, col[0], col[1], col[2], esc(c.Name()), pct(m.Bytes[c], scanned), human(m.Bytes[c]), esc(c.Hint()))
	}
	b.WriteString("</table>\n<h2 style=\"font-size:16px\">Größte zusammenhängende Bereiche</h2><table><tr><th>Art</th><th class=\"n\">von (Byte)</th><th class=\"n\">bis (Byte)</th><th class=\"n\">Größe</th></tr>\n")
	for i, r := range m.Largest {
		if i >= 25 || i >= 5 && (r.End-r.Start)*200 < scanned { // ab 0,5 % (die ersten fünf immer)
			break
		}
		fmt.Fprintf(&b, "<tr><td>%s</td><td class=\"n\">%d</td><td class=\"n\">%d</td><td class=\"n\">%s</td></tr>\n", esc(r.Class.Name()), r.Start, r.End, human(r.End-r.Start))
	}
	b.WriteString(`</table>
<p class="mut">Grundlage: Shannon-Entropie und χ²-Test der Bytehäufigkeiten je 64-KiB-Block. „Komprimiert“ und
„zufällig“ unterscheiden sich darin, dass komprimierte Formate (ZIP, JPEG, Video, gzip, zstd) messbar ungleich
verteilte Bytes haben; verschlüsselte Daten und sehr stark komprimierte (xz, 7z) sind von Zufall nicht zu
unterscheiden. Erstellt mit fpt datamap.</p>
`)
	var cls strings.Builder
	for _, c := range m.Pixels {
		cls.WriteByte('0' + byte(c))
	}
	names := make([]string, NumClasses)
	for c := Class(0); c < NumClasses; c++ {
		names[c] = fmt.Sprintf("%q", c.Name())
	}
	fmt.Fprintf(&b, `<script>(function(){var W=%d,P=%d,S=%d,cls="%s",N=[%s];
var im=document.getElementById('map'),out=document.getElementById('pos');
function hs(v){var u=['B','KiB','MiB','GiB','TiB'],i=0;while(v>=1024&&i<4){v/=1024;i++}return (i?v.toFixed(1):v)+' '+u[i]}
im.addEventListener('mousemove',function(e){var r=im.getBoundingClientRect(),x=Math.floor((e.clientX-r.left)/r.width*im.naturalWidth),y=Math.floor((e.clientY-r.top)/r.height*im.naturalHeight),i=y*W+x;
if(i<0||i>=cls.length){out.textContent='';return}var o=S+i*P;out.textContent='Byte '+o+' ('+hs(o)+') – '+N[+cls[i]];});})();</script></body></html>
`, m.Width, m.PerPixel*m.Step, m.Start, cls.String(), strings.Join(names, ","))
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteCSVHeader und CSVRow ergeben die Bereichsliste (für OnRegion).
const CSVHeader = "von;bis;bytes;art\n"

// CSVRow ist eine Zeile der Bereichsliste.
func CSVRow(r Region) string {
	return fmt.Sprintf("%d;%d;%d;%s\n", r.Start, r.End, r.End-r.Start, r.Class.Key())
}

func pct(a, b int64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) * 100 / float64(b)
}

func human(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n)
	for _, s := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		f /= u
		if f < u {
			if f == float64(int64(f)) {
				return fmt.Sprintf("%d %s", int64(f), s)
			}
			return fmt.Sprintf("%.1f %s", f, s)
		}
	}
	return fmt.Sprintf("%.1f EiB", f/u)
}
