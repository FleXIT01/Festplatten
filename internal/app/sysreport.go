package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/inventory"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// Bericht über eine Systemreparatur für GitHub, wie der Hardware-Bericht: Jeder Lauf von „fpt sysrepair“ legt ihn als
// Datei ab, „fpt sysrepair --submit“ zeigt ihn und öffnet das fertig ausgefüllte Formular. Aus dem maschinenlesbaren
// Teil entsteht die Liste der reparierten Systeme in docs/HARDWARE.md.

const (
	sysIssueMarker   = "fpt-reparatur-v1"
	sysReportPattern = "fpt-reparatur-*.json"
	sysReportMax     = 40 // Einträge je Aufzählung
	// An diesen zwei Zeilen liest die Liste ab, ob das System danach startet (siehe scripts/hardwareliste).
	sysBootsYes = "- [ ] startet wieder / boots again"
	sysBootsNo  = "- [ ] startet nicht / does not boot"
)

// sysReport ist der ganze Bericht. Alles darin ist schon gefiltert.
type sysReport struct {
	Format  string           `json:"format"`
	Version string           `json:"version"`
	Arch    string           `json:"arch"`
	Live    bool             `json:"live,omitempty"`
	Machine string           `json:"machine,omitempty"`
	Virtual bool             `json:"virtual,omitempty"`
	Boot    string           `json:"boot,omitempty"` // UEFI oder BIOS, womit der Rechner gerade läuft
	Action  string           `json:"action"`         // scan, apply, undo
	Seconds int              `json:"seconds,omitempty"`
	Systems []sysReportEntry `json:"systems,omitempty"`
	Error   string           `json:"error,omitempty"`
	Done    []string         `json:"done,omitempty"` // was fpt gemacht hat
}

type sysReportEntry struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	State  string   `json:"state"`
	Faults []string `json:"faults,omitempty"` // beim Untersuchen gefunden
	Left   []string `json:"left,omitempty"`   // nach der Reparatur noch offen
	Sick   bool     `json:"sick,omitempty"`
}

func sysSubmitFlags(fs *flag.FlagSet) (submit, noOpen *bool) {
	return fs.Bool("submit", false, "Den letzten Reparaturbericht (oder die angegebene Datei) auf GitHub melden"),
		fs.Bool("no-open", false, "mit --submit: den Bericht nicht im Browser öffnen, nur anzeigen")
}

func sysAction(apply, undo bool) string {
	switch {
	case undo:
		return "undo"
	case apply:
		return "apply"
	}
	return "scan"
}

// sysRun sammelt, was ein Lauf meldet.
type sysRun struct {
	reports []sysRepairReport
	done    []string
}

var sysRunNow sysRun

// sysLog zeigt einen Schritt der Reparatur an und merkt ihn für den Bericht.
func sysLog(f string, a ...any) {
	ui.Info(f, a...)
	sysRunNow.done = append(sysRunNow.done, ui.Tf(f, a...))
}

// withSysReport führt eine Untersuchung oder Reparatur aus und legt danach den Bericht in dir ab (leer: Standardordner).
func withSysReport(action, dir string, f func() error) error {
	sysRunNow = sysRun{}
	start := time.Now()
	err := f()
	rep := newSysReport(action, sysRunNow, err, time.Since(start))
	if rep == nil {
		return err
	}
	onStick := dir != ""
	if !onStick {
		dir = sysReportDir()
	}
	file, werr := saveSysReport(rep, dir, start)
	if werr == nil && !onStick {
		keepOnStick(stickReports, file)
	}
	switch {
	case werr != nil:
		ui.Warn("Der Bericht ließ sich nicht speichern: %v", werr)
	case os.Getenv("FPT_GUI") == "":
		ui.Info("Bericht gespeichert: %s", file)
		if onStick {
			ui.Info("Melden geht an einem anderen PC: Stick anstecken und dort fpt sysrepair --submit mit dieser Datei aufrufen.")
		} else {
			ui.Info("Ergebnis auf GitHub melden: %s", "fpt sysrepair --submit")
		}
	}
	if os.Getenv("FPT_GUI") != "" {
		showSysSubmission(rep, "", true)
	}
	return err
}

func sysReportDir() string {
	_, certs, _ := defaultDirs()
	return filepath.Join(filepath.Dir(certs), "fpt-Reparaturberichte")
}

// sysReportSkip: Gründe, die nichts über die Reparatur aussagen. Darüber gibt es keinen Bericht.
var sysReportSkip = map[string]bool{"offline": true, "busy": true, "locked": true, "several": true, "none": true, "sick": true}

// newSysReport fasst einen Lauf zusammen; nil, wenn es nichts zu berichten gibt.
func newSysReport(action string, run sysRun, err error, took time.Duration) *sysReport {
	secrets := reportSecrets(nil)
	rep := &sysReport{Format: sysIssueMarker, Version: fpt.Version, Arch: runtime.GOARCH, Live: runningLive(), Action: action,
		Seconds: int(took.Seconds()), Done: sysScrubAll(run.done, secrets)}
	for _, r := range run.reports {
		switch {
		case r.State != "":
			rep.add(r, secrets)
		case r.Kind == "linux": // erkannt, aber nicht untersucht: schreibgeschützter Kern oder unbekannte Art
			rep.add(sysRepairReport{Kind: r.Kind, Name: r.Name, State: "refused"}, secrets)
		}
	}
	if len(rep.Systems) == 0 {
		return nil
	}
	if err != nil {
		if c := sysErrorCode(err); sysReportSkip[c] || errors.Is(err, errSysAborted) {
			return nil
		}
		rep.Error = sysScrub(err.Error(), secrets)
	}
	if action == "scan" && err == nil && !rep.worthScan() {
		return nil
	}
	rep.machine(secrets)
	return rep
}

// worthScan: Eine bloße Untersuchung mit reparierbaren Fehlern ist erst der Anfang. Findet fpt dagegen nichts oder nur
// Dinge, die es nicht ersetzen kann, ist das schon das Ergebnis.
func (rep *sysReport) worthScan() bool {
	for _, s := range rep.Systems {
		if s.State != "faults" {
			return true
		}
	}
	return false
}

// add nimmt eine Meldung auf. Zu jedem System zählt der letzte Stand; die ersten Funde bleiben stehen.
func (rep *sysReport) add(r sysRepairReport, secrets []string) {
	e := sysReportEntry{Kind: r.Kind, Name: clip(r.Name, 80), State: r.State, Sick: r.Sick}
	all := sysScrubAll(append(append([]string{}, r.Faults...), r.Stuck...), secrets)
	if r.State == "repaired" || r.State == "partly" {
		e.Left = all
	} else {
		e.Faults = all
	}
	for i, old := range rep.Systems {
		if old.Kind != e.Kind || old.Name != e.Name {
			continue
		}
		if len(e.Faults) == 0 {
			e.Faults = old.Faults
		}
		e.Sick = e.Sick || old.Sick
		rep.Systems[i] = e
		return
	}
	rep.Systems = append(rep.Systems, e)
}

var reVirtual = regexp.MustCompile(`(?i)qemu|kvm|virtualbox|innotek|vmware|virtual machine|parallels|bochs|xen\b`)

func (rep *sysReport) machine(secrets []string) {
	if c := inventory.Collect(); c != nil {
		m := strings.TrimSpace(c.Vendor + " " + c.Model)
		if strings.HasPrefix(strings.ToLower(c.Model), strings.ToLower(c.Vendor)) {
			m = c.Model
		}
		rep.Machine = reportScrub(clip(m, 80), secrets)
		rep.Virtual = reVirtual.MatchString(m)
	}
	if runtime.GOOS == "linux" {
		rep.Boot = "BIOS"
		if dirExists("/sys/firmware/efi") {
			rep.Boot = "UEFI"
		} else if runtime.GOARCH != "amd64" {
			rep.Boot = ""
		}
	}
}

// Pfade des Systems selbst verraten nichts über den Besitzer, ohne sie ist der Bericht aber wertlos.
var reSysPath = regexp.MustCompile(`/(?:boot|usr|etc|lib|lib64|bin|sbin|efi|var/lib)(?:/[A-Za-z0-9._+@-]+)*|(?i:[A-Z]:\\Windows|\bWindows)(?:\\[A-Za-z0-9._-]+)+`)

// sysScrub ist reportScrub, lässt aber Pfade des Betriebssystems stehen.
func sysScrub(s string, secrets []string) string {
	s = strings.ReplaceAll(s, "\x01", "")
	for _, x := range secrets {
		s = strings.ReplaceAll(s, x, "…")
	}
	s = reHidden.ReplaceAllString(s, "…")
	var keep []string
	s = reSysPath.ReplaceAllStringFunc(s, func(p string) string {
		keep = append(keep, p)
		return "\x01"
	})
	s = reportScrub(s, secrets)
	for _, p := range keep {
		s = strings.Replace(s, "\x01", p, 1)
	}
	return strings.ReplaceAll(s, "\x01", "…")
}

func sysScrubAll(l, secrets []string) []string {
	var out []string
	for i, s := range l {
		if i == sysReportMax {
			out = append(out, fmt.Sprintf("… (+%d)", len(l)-i))
			break
		}
		out = append(out, sysScrub(s, secrets))
	}
	return out
}

func saveSysReport(rep *sysReport, dir string, at time.Time) (string, error) {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	file := filepath.Join(dir, strings.Replace(sysReportPattern, "*", at.Format("20060102-150405"), 1))
	return file, os.WriteFile(file, append(b, '\n'), 0o644)
}

// sysSubmit zeigt einen gespeicherten Bericht und öffnet das Formular. Ohne Datei gilt der neueste im Ordner.
func sysSubmit(files []string, noOpen bool) error {
	if len(files) > 1 {
		return errors.New("bitte nur eine Berichtsdatei angeben")
	}
	file := ""
	if len(files) == 1 {
		file = files[0]
	} else {
		dir := sysReportDir()
		m, _ := filepath.Glob(filepath.Join(dir, sysReportPattern))
		if len(m) == 0 {
			return fmt.Errorf("kein Reparaturbericht in %s – zuerst „fpt sysrepair“ ausführen oder die Datei angeben", dir)
		}
		sort.Strings(m) // im Namen stehen Datum und Uhrzeit
		file = m[len(m)-1]
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var rep sysReport
	if json.Unmarshal(b, &rep) != nil || rep.Format != sysIssueMarker || len(rep.Systems) == 0 {
		return fmt.Errorf("%s ist kein Bericht von fpt sysrepair", file)
	}
	showSysSubmission(&rep, file, noOpen)
	return nil
}

func showSysSubmission(rep *sysReport, file string, noOpen bool) {
	_, body, link := sysIssue(rep)
	showSubmission("Reparaturbericht einreichen", body, link, sysQuickLink(rep), "reparatur-protokoll.md", file, noOpen)
}

// sysTexts: die festen Texte des Berichts, auf GitHub deutsch oder englisch (siehe reportLang).
type sysTexts struct {
	title, system, machine, virtual, live, action, result, sick, found, left, err, done, boots, remarks, json string
	states, actions                                                                                           map[string]string
}

var sysTextsFor = map[string]sysTexts{
	"de": {title: "Systemreparatur", system: "System", machine: "Rechner", virtual: "virtuelle Maschine", live: "fpt-Live-System", action: "Auftrag",
		result: "Ergebnis", sick: "das Laufwerk zeigt Zeichen eines Defekts", found: "Gefunden", left: "Noch offen", err: "Fehlermeldung", done: "Was fpt gemacht hat",
		boots:   "**Startet das System danach?** (bitte nach dem Neustart ankreuzen, das geht auch später)",
		remarks: "**Bemerkungen** (z. B. wodurch es kaputt wurde, was dir aufgefallen ist):", json: "Maschinenlesbar (nicht ändern)",
		states: map[string]string{"fine": "in Ordnung", "faults": "Fehler gefunden", "stuck": "nicht ersetzbar", "repaired": "repariert",
			"partly": "nicht ganz repariert", "undone": "zurückgenommen", "refused": "nicht möglich"},
		actions: map[string]string{"scan": "nur untersucht", "apply": "repariert", "undo": "Reparatur zurückgenommen"}},
	"en": {title: "System repair", system: "System", machine: "Computer", virtual: "virtual machine", live: "fpt live system", action: "Job",
		result: "Result", sick: "the drive shows signs of a defect", found: "Found", left: "Still open", err: "Error message", done: "What fpt did",
		boots:   "**Does the system boot afterwards?** (please tick after the restart, later is fine too)",
		remarks: "**Remarks** (e.g. what broke it, anything unusual):", json: "Machine-readable (please do not edit)",
		states: map[string]string{"fine": "in order", "faults": "faults found", "stuck": "cannot be replaced", "repaired": "repaired",
			"partly": "not fully repaired", "undone": "undone", "refused": "not possible"},
		actions: map[string]string{"scan": "examined only", "apply": "repaired", "undo": "repair undone"}},
}

// sysIssue liefert Titel, Text und die Adresse für ein neues GitHub-Issue. Wird sie zu lang, fallen zuerst die einzelnen
// Schritte weg, dann ein Teil der Funde.
func sysIssue(rep *sysReport) (title, body, link string) {
	tx := sysTextsFor[reportLang(ui.Lang)]
	s := rep.Systems[len(rep.Systems)-1]
	title = clip(fmt.Sprintf("%s: %s – %s", tx.title, s.Name, tx.states[s.State]), 120)
	for _, n := range []int{sysReportMax, 15, 6, 2, 0} {
		short := *rep
		short.Done = firstOf(rep.Done, n)
		short.Systems = nil
		for _, e := range rep.Systems {
			e.Faults, e.Left = firstOf(e.Faults, n+4), firstOf(e.Left, n+4)
			short.Systems = append(short.Systems, e)
		}
		body = sysIssueBody(&short, tx)
		link = hwRepo + "/issues/new?" + url.Values{"template": {"reparatur-protokoll.md"}, "title": {title}, "body": {body}}.Encode()
		if len(loginURL(link)) <= hwLoginMax {
			break
		}
	}
	return title, body, link
}

// sysQuickLink ist die Adresse für den QR-Code im Live-System: Das Ergebnis steht im Titel, die Kästchen stehen in der Vorlage.
// Der ganze Bericht passt in keinen Code, den ein Handy vom Bildschirm lesen kann. Den Titel liest scripts/hardwareliste
// (parseQuick), deshalb Aufbau nur an beiden Stellen zugleich ändern.
func sysQuickLink(rep *sysReport) string {
	s := rep.Systems[len(rep.Systems)-1]
	word := func(x string) string { // ohne Leerzeichen, nie leer
		if x = strings.Join(strings.Fields(x), ""); x == "" {
			return "-"
		}
		return x
	}
	clean := func(x string, n int) string {
		return word(clip(strings.Join(strings.Fields(strings.NewReplacer("/", "-", "(", " ", ")", " ").Replace(x)), "_"), n))
	}
	link := ""
	for _, n := range []int{40, 30, 20, 12, 6} {
		title := fmt.Sprintf("%s: %s / %s (fpt %s %s %s %s %s", sysTextsFor[reportLang(ui.Lang)].title,
			strings.ReplaceAll(clean(s.Name, n), "_", " "), strings.ReplaceAll(clean(rep.Machine, n), "_", " "),
			word(rep.Version), word(rep.Arch), word(rep.Boot), word(s.Kind), word(s.State))
		if rep.Virtual {
			title += " virtual"
		}
		link = hwRepo + "/issues/new?" + url.Values{"template": {"reparatur-protokoll.md"}, "title": {title + ")"}}.Encode()
		if _, err := qr.Encode(link); err == nil {
			break
		}
	}
	return link
}

func firstOf(l []string, n int) []string {
	if len(l) <= n {
		return l
	}
	return append(append([]string{}, l[:n]...), fmt.Sprintf("… (+%d)", len(l)-n))
}

func sysIssueBody(rep *sysReport, tx sysTexts) string {
	var b strings.Builder
	where := []string{}
	for _, x := range []string{rep.Machine, rep.Arch, rep.Boot} {
		if x != "" {
			where = append(where, mdEsc(x))
		}
	}
	if rep.Virtual {
		where = append(where, tx.virtual)
	}
	fmt.Fprintf(&b, "**%s:** %s\n", tx.machine, strings.Join(where, " · "))
	fmt.Fprintf(&b, "**fpt:** %s", mdEsc(rep.Version))
	if rep.Live {
		b.WriteString(" · " + tx.live)
	}
	fmt.Fprintf(&b, "\n**%s:** %s, %d:%02d min\n", tx.action, tx.actions[rep.Action], rep.Seconds/60, rep.Seconds%60)
	list := func(head string, l []string) {
		if len(l) > 0 {
			fmt.Fprintf(&b, "\n%s:\n", head)
			for _, x := range l {
				b.WriteString("- " + mdEsc(x) + "\n")
			}
		}
	}
	tick := false
	for _, s := range rep.Systems {
		fmt.Fprintf(&b, "\n**%s:** %s\n**%s:** %s\n", tx.system, mdEsc(s.Name), tx.result, tx.states[s.State])
		if s.Sick {
			b.WriteString("⚠ " + tx.sick + "\n")
		}
		list(tx.found, s.Faults)
		list(tx.left, s.Left)
		tick = tick || s.State == "repaired" || s.State == "partly"
	}
	if rep.Error != "" {
		fmt.Fprintf(&b, "\n**%s:** %s\n", tx.err, mdEsc(rep.Error))
	}
	if tick {
		b.WriteString("\n" + tx.boots + "\n" + sysBootsYes + "\n" + sysBootsNo + "\n")
	}
	if len(rep.Done) > 0 {
		b.WriteString("\n<details><summary>" + tx.done + "</summary>\n")
		list("\n"+tx.done, rep.Done)
		b.WriteString("\n</details>\n")
	}
	b.WriteString("\n" + tx.remarks + "\n\n\n")
	// Für die Liste reicht das Ergebnis; die Aufzählungen stehen schon oben.
	kurz := *rep
	kurz.Done, kurz.Error, kurz.Systems = nil, clip(rep.Error, 80), nil
	for _, s := range rep.Systems {
		s.Faults, s.Left = nil, nil
		kurz.Systems = append(kurz.Systems, s)
	}
	j, _ := json.Marshal(kurz)
	b.WriteString("<details><summary>" + tx.json + "</summary>\n\n```json\n" + string(j) + "\n```\n</details>\n")
	return b.String()
}
