package app

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

// Hardware-Berichte einreichen: aus einem Prüfprotokoll von „fpt hwtest“ entsteht ein fertig ausgefülltes
// GitHub-Issue. Der Nutzer sieht vorher genau, was übertragen wird (keine vollständige Seriennummer,
// keine Dateiinhalte, keine Namen); abgeschickt wird erst im Browser mit „Submit new issue“.

const (
	hwRepo        = "https://github.com/FleXIT01/Festplatten"
	hwIssueMarker = "fpt-hwbericht-v1"
	// Wer nicht angemeldet ist, kommt über die Anmeldeseite zum Formular zurück – die Adresse steht dort noch
	// einmal kodiert drin. Wird sie dabei länger als rund 8000 Zeichen, lässt GitHub sie weg und das Formular
	// ist nach dem Anmelden leer. Gemessen: 7701 geht, der nächstlängere Test (rund 8500) nicht mehr.
	hwLoginMax   = 7500
	hwLinkPrefix = "Bericht einreichen: "
)

// shortSerial kürzt eine Seriennummer so, dass gleiche Laufwerke erkennbar bleiben, das einzelne
// Gerät aber nicht: die ersten drei und die letzten zwei Zeichen.
func shortSerial(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	if len(r) <= 6 {
		return "…"
	}
	return string(r[:3]) + "…" + string(r[len(r)-2:])
}

// hwSummary ist der maschinenlesbare Teil eines eingereichten Berichts (für docs/HARDWARE.md).
type hwSummary struct {
	Format      string      `json:"format"`
	Version     string      `json:"version"`
	System      string      `json:"system"`
	Protocol    string      `json:"protocol,omitempty"`
	Model       string      `json:"model,omitempty"`
	Firmware    string      `json:"firmware,omitempty"`
	Serial      string      `json:"serial,omitempty"`
	Size        int64       `json:"size"`
	Bridge      string      `json:"bridge,omitempty"`
	Destructive bool        `json:"destructive"`
	Steps       []hwSumStep `json:"steps"`
}

type hwSumStep struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// hwSummaryOf baut den gekürzten, datensparsamen Bericht.
// lang übersetzt die Angaben vor dem Kürzen (danach passt keine Vorlage mehr); leer: deutsch, für den maschinenlesbaren Teil.
func hwSummaryOf(rep *hwReport, detail int, lang string) hwSummary {
	s := hwSummary{Format: hwIssueMarker, Version: rep.Version, System: rep.System, Protocol: rep.Protocol,
		Model: clip(rep.Model, 60), Firmware: clip(rep.Firmware, 20), Serial: shortSerial(rep.Serial),
		Size: rep.Size, Bridge: clip(rep.Bridge, 60), Destructive: rep.Destructive}
	for _, st := range rep.Steps {
		d := ""
		if detail > 0 {
			full := st.Detail
			if rep.Serial != "" {
				full = strings.ReplaceAll(full, rep.Serial, shortSerial(rep.Serial))
			}
			d = clip(ui.TEFor(lang, full), detail)
		}
		// Das Ergebnis der Gegenprobe ist der eigentliche Nachweis – es bleibt auch im kürzesten Bericht.
		if i := strings.Index(st.Detail, "Gegenprobe:"); i >= 0 && (detail <= 0 || !strings.Contains(clip(st.Detail, detail), "auffindbar")) {
			d = clip(ui.TEFor(lang, st.Detail[i:]), 60)
		}
		s.Steps = append(s.Steps, hwSumStep{Name: st.Name, Status: st.Status, Detail: d})
	}
	return s
}

// hwTexts: die festen Texte eines Berichts. Auf GitHub gibt es ihn nur deutsch oder englisch, damit ihn alle
// lesen können; der maschinenlesbare Teil bleibt immer gleich (deutsch), daraus entsteht docs/HARDWARE.md.
type hwTexts struct {
	title, unknown, drive, conn, system, writes, yes, no, result, counts, table, remarks, machine string
}

var hwTextsFor = map[string]hwTexts{
	"de": {title: "Hardware-Prüfung: ", unknown: "unbekanntes Laufwerk", drive: "Laufwerk", conn: "Anschluss", system: "System",
		writes: "schreibende Tests", yes: "ja", no: "nein", result: "Ergebnis",
		counts:  "%d OK · %d Warnung · %d Fehler · %d nicht unterstützt/übersprungen",
		table:   "| Schritt | Ergebnis | Einzelheiten |",
		remarks: "**Bemerkungen** (z. B. USB-Adapter, Auffälligkeiten – gern ergänzen):", machine: "Maschinenlesbar (nicht ändern)"},
	"en": {title: "Hardware check: ", unknown: "unknown drive", drive: "Drive", conn: "Connection", system: "System",
		writes: "write tests", yes: "yes", no: "no", result: "Result",
		counts:  "%d OK · %d warnings · %d errors · %d not supported/skipped",
		table:   "| Step | Result | Details |",
		remarks: "**Remarks** (e.g. USB adapter, anything unusual – feel free to add):", machine: "Machine-readable (please do not edit)"},
}

// reportLang ist die Sprache eines Berichts für GitHub: deutsch, sonst englisch.
func reportLang(lang string) string {
	if lang = ui.NormLang(lang); lang == "" || lang == "de" {
		return "de"
	}
	return "en"
}

// hwIssue liefert Titel, Text und die Adresse für ein neues GitHub-Issue.
func hwIssue(rep *hwReport) (title, body, link string) {
	tx := hwTextsFor[reportLang(ui.Lang)]
	title = tx.title + clip(strings.TrimSpace(rep.Model), 60)
	if strings.TrimSpace(rep.Model) == "" {
		title = tx.title + tx.unknown
	}
	// Erst den maschinenlesbaren Teil kürzen, dann die Tabelle; -1 = ohne Tabelle.
	for _, n := range [][2]int{{160, 160}, {160, 0}, {80, 0}, {30, 0}, {0, 0}, {-1, 0}} {
		body = hwIssueBody(rep, hwSummaryOf(rep, n[0], reportLang(ui.Lang)), hwSummaryOf(rep, n[1], ""))
		if n[0] < 0 {
			body = hwIssueBody(rep, hwSummary{}, hwSummaryOf(rep, n[1], ""))
		}
		q := url.Values{}
		// Kein „labels“: Ohne Schreibrecht im Projekt antwortet GitHub darauf mit 404. Die Vorlage setzt es selbst.
		q.Set("template", "hardware-protokoll.md")
		q.Set("title", title)
		q.Set("body", body)
		link = hwRepo + "/issues/new?" + q.Encode()
		if len(loginURL(link)) <= hwLoginMax {
			break
		}
	}
	return title, body, link
}

// loginURL: so leitet GitHub nicht angemeldete Besucher weiter.
func loginURL(link string) string {
	return "https://github.com/login?return_to=" + url.QueryEscape(link)
}

// hwIssueBody: table füllt die lesbare Tabelle (ohne Schritte: keine Tabelle), s den maschinenlesbaren Teil.
func hwIssueBody(rep *hwReport, table, s hwSummary) string {
	var b strings.Builder
	lang := reportLang(ui.Lang)
	tx := hwTextsFor[lang]
	ok, warn, fail, na := 0, 0, 0, 0
	for _, st := range rep.Steps {
		switch st.Status {
		case "OK":
			ok++
		case "WARNUNG":
			warn++
		case "FEHLER":
			fail++
		default:
			na++
		}
	}
	fmt.Fprintf(&b, "**%s:** %s · %s · %s · FW %s · SN %s\n", tx.drive, mdEsc(s.Model), mdEsc(s.Protocol), ui.SI(s.Size), mdEsc(s.Firmware), mdEsc(s.Serial))
	if s.Bridge != "" {
		fmt.Fprintf(&b, "**%s:** %s\n", tx.conn, mdEsc(s.Bridge))
	}
	fmt.Fprintf(&b, "**%s:** %s · fpt %s · %s: %s\n", tx.system, mdEsc(s.System), mdEsc(s.Version), tx.writes, map[bool]string{true: tx.yes, false: tx.no}[s.Destructive])
	fmt.Fprintf(&b, "**%s:** "+tx.counts+"\n\n", tx.result, ok, warn, fail, na)
	if len(table.Steps) > 0 {
		b.WriteString(tx.table + "\n|---|---|---|\n")
	}
	for _, st := range table.Steps {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", mdEsc(ui.TEFor(lang, st.Name)), mdEsc(ui.TFor(lang, st.Status)), mdEsc(st.Detail))
	}
	b.WriteString("\n" + tx.remarks + "\n\n\n")
	j, _ := json.Marshal(s)
	b.WriteString("<details><summary>" + tx.machine + "</summary>\n\n```json\n")
	b.Write(j)
	b.WriteString("\n```\n</details>\n")
	return b.String()
}

// mdEsc entschärft Text für eine Markdown-Tabellenzelle.
func mdEsc(s string) string {
	r := strings.NewReplacer("|", "\\|", "\n", " ", "\r", " ", "<", "&lt;", ">", "&gt;", "`", "'")
	return r.Replace(s)
}

// hwSubmit zeigt den Bericht zu einem Prüfprotokoll und öffnet das fertig ausgefüllte Issue.
func hwSubmit(args []string, outDir string, noOpen bool) error {
	file := ""
	if len(args) > 0 {
		file = args[0]
	} else {
		f, err := newestHWReport(outDir)
		if err != nil {
			return err
		}
		file = f
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var rep hwReport
	if err := json.Unmarshal(b, &rep); err != nil || rep.Tool == "" {
		return fmt.Errorf("%s ist kein Prüfprotokoll von fpt hwtest", file)
	}
	showHWSubmission(&rep, file, noOpen)
	return nil
}

func showHWSubmission(rep *hwReport, file string, noOpen bool) {
	_, body, link := hwIssue(rep)
	showSubmission("Hardware-Bericht einreichen", body, link, "", "hardware-protokoll.md", file, noOpen)
}

// showSubmission zeigt, was übertragen wird, und öffnet das ausgefüllte Formular. template ist die Vorlage für den
// kurzen Weg ohne Browser.
// quick ist eine kurze, schon ausgefüllte Adresse für den QR-Code im Live-System (leer: nur die leere Vorlage).
func showSubmission(head, body, link, quick, template, file string, noOpen bool) {
	ui.Header(ui.T(head))
	ui.Info("Das wird übertragen (Seriennummer gekürzt, keine Dateiinhalte, keine Namen):")
	ui.Printf("%s\n", ui.Dim(strings.TrimRight(body, "\n")))
	ui.Println()
	ui.Info("Zum Absenden braucht man ein kostenloses GitHub-Konto. Im Browser nur noch „Submit new issue“ drücken – vorher lässt sich alles ändern.")
	if file != "" {
		ui.Info("Die JSON-Datei kann zusätzlich angehängt werden: %s", file)
	}
	// In der Oberfläche eine feste, nicht übersetzte Zeile: Sie erkennt daran den Knopf „Auf GitHub einreichen“.
	if os.Getenv("FPT_GUI") != "" {
		fmt.Println(hwLinkPrefix + link)
	} else {
		ui.Printf("Bericht einreichen: %s\n", link)
	}
	if runningLive() || noOpen || os.Getenv("FPT_GUI") != "" || !ui.IsTerminal(os.Stdout) {
		if c, err := qr.Encode(quick); quick != "" && err == nil && runningLive() {
			ui.Printf("%s\n", c.Terminal())
			ui.Info("Ohne Browser: QR-Code mit dem Handy öffnen. Das Ergebnis steht dort schon im Titel, nur noch absenden.")
			if flushToStick(true); stickSaved() {
				ui.Info("Später melden geht auch: Der Bericht liegt auf dem fpt-Stick. Am PC anstecken und fpt öffnen.")
			} else {
				ui.Warn("Bitte vor dem Neustart melden: Das Live-System vergisst den Bericht beim Ausschalten.")
			}
			return
		}
		short := hwRepo + "/issues/new?template=" + template
		if c, err := qr.Encode(short); err == nil && runningLive() {
			ui.Printf("%s\n", c.Terminal())
			ui.Info("Ohne Browser: QR-Code mit dem Handy öffnen und den Bericht dort einfügen – einfacher geht es über die Fernbedienung (Menüpunkt 20): dort öffnet „Auf GitHub einreichen“ alles fertig ausgefüllt am Handy.")
		}
		return
	}
	if err := openExternal(link); err != nil {
		ui.Info("Der Browser ließ sich nicht öffnen – bitte die Adresse oben selbst öffnen.")
	}
}

// newestHWReport sucht das jüngste Prüfprotokoll im Ordner.
func newestHWReport(dir string) (string, error) {
	m, _ := filepath.Glob(filepath.Join(dir, "fpt-hwtest-*.json"))
	if len(m) == 0 {
		return "", fmt.Errorf("kein Prüfprotokoll in %s – zuerst „fpt hwtest GERÄT“ ausführen oder die Datei angeben", dir)
	}
	sort.Strings(m) // Name beginnt mit Datum und Uhrzeit
	return m[len(m)-1], nil
}

// ---------- Gegenprobe: echte Testdateien, die nach der Löschung nicht mehr auffindbar sein dürfen ----------

const hwPlantSize = 64 << 10

// testJPEG erzeugt ein gültiges, zufälliges JPEG (so findet es die Dateisuche sicher, solange es da ist).
func testJPEG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	noise := make([]byte, len(img.Pix))
	_, _ = rand.Read(noise)
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = noise[i], noise[i+1], noise[i+2], 255
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 80})
	return b.Bytes()
}

// plantTestFiles schreibt n Test-Fotos an gleichmäßig verteilte Stellen und liefert deren Lage.
func plantTestFiles(d disk.Device, n int) ([]int64, error) {
	blocks := d.Size() / hwPlantSize
	if blocks < int64(n)+1 {
		return nil, fmt.Errorf("Laufwerk zu klein")
	}
	var offs []int64
	buf := disk.AlignedBuf(hwPlantSize)
	for i := 0; i < n; i++ {
		off := (blocks * int64(i) / int64(n)) * hwPlantSize
		for j := range buf {
			buf[j] = 0
		}
		copy(buf, testJPEG())
		if _, err := d.WriteAt(buf, off); err != nil {
			return offs, fmt.Errorf("Testdatei bei %d: %v", off, err)
		}
		offs = append(offs, off)
	}
	return offs, d.Sync()
}

// findPlanted durchsucht die Stellen der Testdateien per Dateisuche (Trockenlauf) und zählt Funde.
func findPlanted(d disk.Device, offs []int64) (int, error) {
	found := 0
	for _, off := range offs {
		st, err := carve.Run(d, carve.Options{Formats: carve.Formats, DryRun: true, Start: off, End: off + hwPlantSize, MinSize: 512, Stop: &Stop})
		if err != nil {
			return found, err
		}
		if st.Unfinished {
			return found, wipe.ErrAborted
		}
		found += len(st.Files)
	}
	return found, nil
}

// raidControllerHint erkennt logische Laufwerke von Hardware-RAID-Controllern. Dort erreicht weder
// Hardware-Löschung noch SMART die einzelnen Platten – und Überschreiben trifft nur das logische Laufwerk.
func raidControllerHint(model, vendor string) string {
	m := strings.ToUpper(vendor + " " + model)
	for _, k := range []string{"PERC", "MEGARAID", "LOGICAL VOLUME", "LOGICAL DISK", "SMART ARRAY", "SERVERAID", "ADAPTEC", "ARECA",
		"MR9", "AVAGO", "LSI ", "LSI\t", "HPE LOGICAL", "RAID"} {
		if strings.Contains(m, k) {
			return fmt.Sprintf(ui.N("Logisches Laufwerk eines RAID-Controllers (%s) – Hardware-Löschung und SMART erreichen die einzelnen Platten nicht. Für einen Nachweis den Controller auf JBOD/HBA (Durchreichen) umstellen oder die Platten direkt anschließen."), strings.TrimSpace(vendor+" "+model))
		}
	}
	return ""
}
