package cert

import (
	"time"

	"github.com/flexit01/festplatten/internal/pdf"
	"github.com/flexit01/festplatten/internal/ui"
)

// Capacity: Was der Fälschungstest gefunden hat, für den Bericht zur Rückgabe beim Händler. Das ist kein
// Zertifikat: nicht signiert, keine ID, und es taucht in keiner Zertifikatsliste auf.
type Capacity struct {
	Created       time.Time
	ToolVersion   string
	Model, Serial string // leer: nicht ermittelt
	Kind          string // Laufwerksart, schon übersetzt
	Claimed, Real int64
	Fake          bool // Daten gehen verloren (sonst nur einzelne defekte Stellen)
	Silent        bool // hat beim Test aufgehört zu antworten
	Full          bool // voller Test über einen Ordner statt schneller Probe
	BadBytes      int64
	Lost          int // Prüfstellen, die sich nicht zurückschreiben ließen
}

const capacityWidth = 88 // Zeichen je Zeile in 11 pt

// RenderCapacityPDF erzeugt den Bericht als PDF (A4).
func RenderCapacityPDF(c *Capacity) []byte {
	title := ui.T("Bericht zur Kapazitätsprüfung")
	d := pdf.New(title)
	y := 70.0
	line := func(font string, size float64, text string) {
		for _, l := range pdf.Wrap(text, capacityWidth) {
			d.Text(pdfLeft, y, font, size, l)
			y += size * 1.5
		}
	}
	head := func(text string) {
		y += 12
		line(pdf.HelveticaBold, 12, ui.T(text))
		y += 2
	}
	d.Color(0.04, 0.41, 0.85)
	d.Rect(pdfLeft, 40, pdfRight-pdfLeft, 3)
	d.Color(0, 0, 0)
	line(pdf.HelveticaBold, 18, title)
	line(pdf.Helvetica, 10, ui.T("Kein Löschzertifikat."))

	head("Ergebnis")
	line(pdf.HelveticaBold, 13, c.finding())

	head("Laufwerk")
	row := func(name, value string) {
		if value == "" {
			value = ui.T("nicht ermittelt")
		}
		d.Text(pdfLeft, y, pdf.Helvetica, 11, ui.T(name))
		d.Text(pdfLeft+150, y, pdf.Helvetica, 11, value)
		y += 17
	}
	row("Modell", c.Model)
	row("Seriennummer", c.Serial)
	row("Art", c.Kind)
	c.sizeRows(row)
	row("Datum", c.Created.Format("02.01.2006 15:04"))
	row("Geprüft mit", "Festplatten-Toolkit (fpt) "+c.ToolVersion)

	head("So wurde geprüft")
	line(pdf.Helvetica, 11, c.method())
	if c.Lost > 0 {
		line(pdf.Helvetica, 11, ui.Tf("Nicht wiederherstellbare Prüfblöcke: %d", c.Lost))
	}

	head("Was der Test nicht sagen kann")
	line(pdf.Helvetica, 11, ui.T("Ob die Größe gefälscht oder das Laufwerk defekt ist, lässt sich mit diesem Test nicht sicher unterscheiden. Auch ein Wackelkontakt, ein Kabel, ein Adapter oder ein Kartenleser kann solche Fehler auslösen."))
	return d.Bytes()
}

// sizeRows: Beim vollen Test über einen Ordner ist Claimed die geschriebene Menge, nicht die Größe des Laufwerks.
func (c *Capacity) sizeRows(row func(name, value string)) {
	if c.Full {
		row("Testdaten geschrieben", sizeText(c.Claimed))
		row("Richtig gelesen", sizeText(c.Claimed-c.BadBytes))
		return
	}
	row("Angegebene Größe", sizeText(c.Claimed))
	real := ui.T("nicht ermittelt")
	switch {
	case c.Silent:
		real = ui.T("unbekannt")
	case c.Fake:
		real = ui.Tf("etwa %s", ui.SI(c.Real))
	}
	row("Echte Größe", real)
}

// method beschreibt nur, was wirklich geschehen ist.
func (c *Capacity) method() string {
	switch {
	case c.Silent:
		return ui.T("fpt hat Stellen des Laufwerks mit eigenen Testmustern geprüft. Der Test ließ sich nicht zu Ende führen.")
	case c.Full:
		return ui.T("fpt hat den freien Platz mit Testdateien gefüllt und danach alles zurückgelesen und verglichen.")
	}
	return ui.T("fpt hat an Stellen über das ganze Laufwerk verteilt eigene Testmuster geschrieben, zurückgelesen und verglichen. Was vorher dort stand, wurde gesichert und danach zurückgeschrieben.")
}

// finding ist der eine Satz, auf den es ankommt.
func (c *Capacity) finding() string {
	switch {
	case c.Silent && c.Full:
		return ui.Tf("Nach %s Testdaten hat das Laufwerk aufgehört zu antworten.", ui.SI(c.Claimed))
	case c.Silent:
		return ui.Tf("Das Laufwerk gibt %s an, hat aber beim Test aufgehört zu antworten. Wie viel es wirklich speichert, ist offen.", ui.SI(c.Claimed))
	case c.Full && c.BadBytes == 0:
		return ui.Tf("Nach %s Testdaten ließ sich nicht mehr schreiben.", ui.SI(c.Claimed))
	case c.Full:
		return ui.Tf("Von %s geschriebenen Testdaten kamen %s nicht richtig zurück.", ui.SI(c.Claimed), ui.SI(c.BadBytes))
	case c.Fake:
		return ui.Tf("Das Laufwerk gibt %s an, speichert aber nur etwa %s.", ui.SI(c.Claimed), ui.SI(c.Real))
	}
	return ui.T("Einzelne Stellen des Laufwerks ließen sich nicht lesen oder beschreiben.")
}

// sizeText: gerundet und auf das Byte genau.
func sizeText(n int64) string { return ui.Tf("%s (%d Byte)", ui.SI(n), n) }
