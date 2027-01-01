package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/inventory"
	"github.com/flexit01/festplatten/internal/ui"
)

// Bericht über jeden Auftrag: was gemacht wurde, womit und mit welchem Ergebnis. Er entsteht an einer einzigen Stelle
// (safeRun), egal ob der Auftrag aus der Oberfläche, dem Menü oder der Befehlszeile kommt, und bleibt auf dem Rechner, bis
// der Nutzer ihn selbst auf GitHub meldet. Issues sind öffentlich, deshalb ist schon die Datei gefiltert wie bei
// „Auf GitHub melden“ (siehe gui_report.go): keine Namen, Seriennummern, Dateinamen und Kennwörter.

const (
	recordFormat  = "fpt-auftrag-v1"
	recordPattern = "fpt-auftrag-*.json"
	recordEnv     = "FPT_AUFTRAG" // Kennung des Auftrags in der Oberfläche
	recordLines   = 25
	recordKeep    = 200 // so viele Berichte bleiben liegen
)

type jobRecord struct {
	Format  string        `json:"format"`
	Job     string        `json:"job,omitempty"`
	Time    time.Time     `json:"time"`
	Version string        `json:"version"`
	System  string        `json:"system"`
	Machine string        `json:"machine,omitempty"`
	Live    bool          `json:"live,omitempty"`
	Name    string        `json:"name"`    // Befehl, z. B. clone
	Command string        `json:"command"` // mit allen Angaben, die nichts Persönliches enthalten
	OK      bool          `json:"ok"`
	Error   string        `json:"error,omitempty"`
	Seconds int           `json:"seconds"`
	Drives  []recordDrive `json:"drives,omitempty"`
	Lines   []string      `json:"lines,omitempty"`
	Hidden  bool          `json:"hidden,omitempty"` // Ausgabe weggelassen: Sie könnte Kennwörter enthalten
}

// recordDrive beschreibt ein beteiligtes Laufwerk ohne Seriennummer.
type recordDrive struct {
	Model     string `json:"model"`
	Size      int64  `json:"size"`
	Media     string `json:"media,omitempty"`
	Transport string `json:"transport,omitempty"`
}

// recordNames: Aufträge, über die es einen Bericht gibt, samt Bezeichnung (deutsch, englisch).
var recordNames = map[string][2]string{
	"backup":       {"Sichern & Wiederherstellen", "Back up & restore"},
	"bench":        {"Geschwindigkeit messen", "Measure speed"},
	"bootrepair":   {"Windows-Start reparieren", "Repair Windows boot"},
	"carve":        {"Dateien nach Typ suchen", "Find files by type"},
	"check":        {"Laufwerks-Check", "Drive check"},
	"clean":        {"Laufwerk reinigen", "Clean drive"},
	"clone":        {"Laufwerk klonen", "Clone drive"},
	"crypto-erase": {"Krypto-Löschung", "Crypto erase"},
	"dbrecover":    {"Datenbank retten", "Recover database"},
	"decrypt":      {"Entschlüsseln", "Decrypt"},
	"encrypt":      {"Laufwerk verschlüsseln", "Encrypt drive"},
	"fakecheck":    {"Fälschungstest", "Fake capacity test"},
	"firmware":     {"Firmware", "Firmware"},
	"hpa":          {"Versteckte Bereiche", "Hidden areas"},
	"image":        {"Abbild erstellen oder zurückspielen", "Create or restore image"},
	"mobile":       {"Handy", "Phone"},
	"opal":         {"Opal-Verschlüsselung", "Opal encryption"},
	"part":         {"Partitionen", "Partitions"},
	"password":     {"Kennwort ändern", "Change password"},
	"photos":       {"Fotos sortieren", "Sort photos"},
	"raid":         {"RAID", "RAID"},
	"repair":       {"Datei reparieren", "Repair file"},
	"rescue":       {"Defektes Laufwerk retten", "Rescue failing drive"},
	"sanitize":     {"Firmware-Löschung", "Firmware erase"},
	"shred":        {"Dateien sicher löschen", "Shred files"},
	"surface":      {"Oberflächentest", "Surface test"},
	"thumbs":       {"Vorschaubilder auslesen", "Extract thumbnails"},
	"undelete":     {"Gelöschte Dateien holen", "Undelete files"},
	"unlock":       {"Verschlüsseltes Laufwerk öffnen", "Unlock encrypted drive"},
	"usb":          {"USB-Stick erstellen", "Create USB stick"},
	"vault":        {"Tresor", "Vault"},
	"vss":          {"Schattenkopien", "Shadow copies"},
	"wipe":         {"Laufwerk löschen", "Wipe drive"},
	"wipe-free":    {"Freien Speicher überschreiben", "Wipe free space"},
	"writeblock":   {"Schreibschutz", "Write protection"},
}

// recordLook: Damit sieht ein Befehl nur nach. Gelingt das, gibt es nichts zu berichten.
var recordLook = map[string]bool{"list": true, "info": true, "show": true, "status": true, "fetch": true, "types": true,
	"--info": true, "--plan": true, "--list": true, "--list-methods": true, "--list-types": true, "--dry-run": true}

func (r *jobRecord) title(lang string) string {
	n := recordNames[r.Name]
	if reportLang(lang) == "de" {
		return n[0]
	}
	return n[1]
}

// startRecord merkt sich, was ein Auftrag meldet; finish legt den Bericht ab. Scheitert das, leidet der Auftrag nicht.
func startRecord(name string, args []string) (finish func(error)) {
	if _, ok := recordNames[name]; !ok || os.Getenv("FPT_KEIN_BERICHT") != "" {
		return func(error) {}
	}
	start := time.Now()
	certWritten.Store(false)
	used := recordDrives(args) // vorher: Nachher kann das Laufwerk weg oder leer sein
	var mu sync.Mutex
	var lines []string
	old := ui.OnMessage(func(mark, text string) {
		mu.Lock()
		defer mu.Unlock()
		if lines = append(lines, mark+" "+text); len(lines) > 4*recordLines {
			lines = append([]string{}, lines[len(lines)-2*recordLines:]...)
		}
	})
	return func(err error) {
		ui.OnMessage(old)
		if recordSkip(args, err, time.Since(start)) {
			return
		}
		workCert(name, used, lines, err, start)
		mu.Lock()
		rec := newRecord(name, args, lines, used, err, start)
		mu.Unlock()
		dir := recordDir()
		file, werr := rec.save(dir)
		if werr != nil {
			ui.Warn("Der Bericht ließ sich nicht speichern: %v", werr)
			return
		}
		keepOnStick(stickReports, file)
		pruneRecords(dir)
	}
}

// recordSkip: Hilfe, Abbrüche vor dem Start und bloßes Nachsehen sind keine Berichte wert.
func recordSkip(args []string, err error, took time.Duration) bool {
	if errors.Is(err, flag.ErrHelp) || err != nil && took < 30*time.Second && strings.HasPrefix(err.Error(), "abgebrochen") {
		return true
	}
	look := len(args) == 0
	for i, a := range args {
		look = look || recordLook[a] && (i == 0 || strings.HasPrefix(a, "-")) || a == "--json" || a == "-json"
	}
	return err == nil && look
}

// within wartet höchstens d auf fn: Ein hängendes Laufwerk darf weder den Start noch das Ende eines Auftrags aufhalten.
func within(d time.Duration, fn func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// recordDrives findet die Laufwerke, mit denen der Befehl arbeitet. Ohne Laufwerk in den Angaben kostet es nichts.
func recordDrives(args []string) []disk.Info {
	got := make(chan []disk.Info, 1)
	within(2*time.Second, func() {
		var out []disk.Info
		for _, a := range args {
			if !reDevice.MatchString(a) || strings.HasPrefix(a, "sim:") {
				continue
			}
			if inf := disk.FindInfo(a); inf != nil {
				out = append(out, *inf)
			}
		}
		got <- out
	})
	select {
	case out := <-got:
		return out
	default:
		return nil
	}
}

func newRecord(name string, args, lines []string, used []disk.Info, err error, start time.Time) *jobRecord {
	cmd, hidden := reportCommand(append([]string{name}, args...))
	for _, d := range used {
		hidden = append(hidden, strings.TrimSpace(d.Serial))
	}
	secrets := recordSecrets(hidden)
	r := &jobRecord{Format: recordFormat, Job: os.Getenv(recordEnv), Time: start.Truncate(time.Second), Version: fpt.Version,
		System: reportSystem(), Live: runningLive(), Name: name, Command: cmd, OK: err == nil, Seconds: int(time.Since(start).Seconds())}
	for _, d := range used {
		r.Drives = append(r.Drives, recordDrive{Model: reportScrub(strings.TrimSpace(d.Model), secrets), Size: d.Size, Media: d.MediaType(), Transport: d.Transport})
	}
	if runtime.GOOS == "linux" { // dort nur ein paar Dateien; Windows und macOS brauchen Sekunden, da erst beim Melden
		r.Machine = recordMachine(secrets)
	}
	secret := reportSecret[name]
	r.Hidden = secret && !(err != nil && reportErrors[name])
	if err != nil {
		if r.Hidden {
			r.Error = "…"
		} else {
			r.Error = reportScrub(ui.TE(err.Error()), secrets)
		}
	}
	for _, l := range lines {
		if reCertFile.MatchString(l) {
			continue
		}
		bad := strings.HasPrefix(l, "✖") && !r.Hidden || strings.HasPrefix(l, "⚠") && !secret
		if bad || reportTail[name] {
			r.Lines = append(r.Lines, reportScrub(strings.ReplaceAll(l, "\n", " "), secrets))
		}
	}
	if n := len(r.Lines); n > recordLines {
		r.Lines = r.Lines[n-recordLines:]
	}
	return r
}

// recordSecrets wie reportSecrets, aber ohne Warten auf ein hängendes Laufwerk.
func recordSecrets(hidden []string) []string {
	got := make(chan []string, 1)
	if within(3*time.Second, func() { got <- reportSecrets(hidden) }) {
		return <-got
	}
	return hidden
}

// recordMachine ist Hersteller und Modell des Rechners, nie seine Seriennummer.
func recordMachine(secrets []string) string {
	c := inventory.Collect()
	if c == nil {
		return ""
	}
	m := strings.TrimSpace(c.Vendor + " " + c.Model)
	if strings.HasPrefix(strings.ToLower(c.Model), strings.ToLower(c.Vendor)) {
		m = c.Model
	}
	return reportScrub(clip(m, 80), secrets)
}

// fillMachine trägt den Rechner nach, wenn der Bericht von diesem System stammt.
func (r *jobRecord) fillMachine() {
	if r.Machine == "" && r.System == reportSystem() {
		r.Machine = recordMachine(recordSecrets(nil))
	}
}

// ---------- Ablage ----------

// recordDir ist der Ordner für Berichte neben dem Zertifikatsordner.
func recordDir() string {
	if d := os.Getenv("FPT_BERICHTE"); d != "" {
		return d
	}
	_, certs, _ := defaultDirs()
	return filepath.Join(filepath.Dir(certs), "fpt-Berichte")
}

func (r *jobRecord) save(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := strings.Replace(recordPattern, "*", r.Time.Format("20060102-150405")+"-"+r.Name, 1)
	file := filepath.Join(dir, base)
	for i := 2; fileExistsApp(file); i++ {
		file = filepath.Join(dir, strings.TrimSuffix(base, ".json")+fmt.Sprintf("-%d.json", i))
	}
	if err := r.writeTo(file); err != nil {
		return "", err
	}
	if desktopUser() != nil {
		_ = chownTree(dir) // mit erhöhten Rechten geschrieben, soll aber dem angemeldeten Benutzer gehören
	}
	return file, nil
}

func (r *jobRecord) writeTo(file string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(file, append(b, '\n'), 0o644)
}

func loadRecord(file string) (*jobRecord, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if st.Size() > 1<<20 {
		return nil, fmt.Errorf("%s ist kein Bericht von fpt", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	r := &jobRecord{}
	if json.Unmarshal(b, r) != nil || r.Format != recordFormat || recordNames[r.Name][0] == "" {
		return nil, fmt.Errorf("%s ist kein Bericht von fpt", file)
	}
	r.rescrub()
	return r, nil
}

// rescrub filtert noch einmal: Die Datei kann von einem fremden Stick kommen oder von Hand geändert sein.
func (r *jobRecord) rescrub() {
	fix := func(s string, n int) string { return clip(reportClean(strings.ReplaceAll(s, "\n", " "), nil), n) }
	r.Version, r.System, r.Machine = fix(r.Version, 20), fix(r.System, 60), fix(r.Machine, 80)
	r.Command, r.Error = fix(r.Command, 300), fix(r.Error, 300)
	if len(r.Drives) > 8 {
		r.Drives = r.Drives[:8]
	}
	for i := range r.Drives {
		d := &r.Drives[i]
		d.Model, d.Media, d.Transport = fix(d.Model, 80), fix(d.Media, 30), fix(d.Transport, 20)
	}
	if len(r.Lines) > recordLines {
		r.Lines = r.Lines[:recordLines]
	}
	for i := range r.Lines {
		r.Lines[i] = fix(r.Lines[i], 200)
	}
}

// recordFiles liefert die Berichte eines Ordners, die neuesten zuerst.
func recordFiles(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, recordPattern))
	sort.Sort(sort.Reverse(sort.StringSlice(m))) // im Namen stehen Datum und Uhrzeit
	return m
}

// pruneRecords lässt die neuesten Berichte liegen und löscht ältere, sonst wächst der Ordner ewig.
func pruneRecords(dir string) {
	if m := recordFiles(dir); len(m) > recordKeep {
		for _, f := range m[recordKeep:] {
			_ = os.Remove(f)
		}
	}
}

// recordOf findet den Bericht zu einem Auftrag der Oberfläche.
func recordOf(dir, job string) *jobRecord {
	if job == "" {
		return nil
	}
	for _, f := range recordFiles(dir) {
		if r, err := loadRecord(f); err == nil && r.Job == job {
			return r
		}
	}
	return nil
}

// ---------- Text für GitHub ----------

func (r *jobRecord) issue(lang string) (title, body string) {
	tx := jobTextsFor[reportLang(lang)]
	de := reportLang(lang) == "de"
	pick := func(a, b string) string {
		if de {
			return a
		}
		return b
	}
	kind, res := tx.feedback, tx.ok
	if !r.OK {
		kind, res = tx.bug, pick("nicht gelungen", "failed")
	}
	title = clip(fmt.Sprintf("%s: %s", kind, r.title(lang)), 100)
	if len(r.Drives) > 0 && r.Drives[0].Model != "" {
		title = clip(title+" – "+r.Drives[0].Model, 120)
	}
	var b strings.Builder
	b.WriteString(reportNotes(lang, "", "", nil))
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "**%s:** %s\n", k, v)
		}
	}
	row(pick("Auftrag", "Job"), r.title(lang))
	row(tx.result, res)
	row(pick("Fehlermeldung", "Error message"), mdEsc(r.Error))
	for i, d := range r.Drives {
		k := pick("Laufwerk", "Drive")
		if len(r.Drives) > 1 {
			k += fmt.Sprintf(" %d", i+1)
		}
		row(k, mdEsc(d.text(lang)))
	}
	row(pick("Dauer", "Duration"), ui.Duration(time.Duration(r.Seconds)*time.Second))
	row("System", mdEsc(strings.TrimSuffix(strings.Join([]string{r.System, "fpt " + r.Version, r.Machine}, " · "), " · ")))
	row(tx.cmd, "`fpt "+strings.ReplaceAll(r.Command, "`", "'")+"`")
	switch {
	case r.Hidden:
		b.WriteString("\n" + tx.hidden + "\n")
	case len(r.Lines) > 0:
		b.WriteString("\n**" + tx.output + ":**\n```\n" + strings.Join(r.Lines, "\n") + "\n```\n")
	}
	return title, b.String()
}

func (d recordDrive) text(lang string) string {
	parts := []string{d.Model, ui.SI(d.Size)}
	for _, x := range []string{ui.TEFor(reportLang(lang), d.Media), strings.ToUpper(d.Transport)} {
		if x != "" {
			parts = append(parts, x)
		}
	}
	if d.Model == "" {
		parts = parts[1:]
	}
	return strings.Join(parts, ", ")
}
