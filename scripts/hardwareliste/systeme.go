package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Reparierte Systeme: aus den Berichten von „fpt sysrepair“ (siehe internal/app/sysreport.go). Ob das System danach
// startet, steht nicht im JSON-Teil, sondern in zwei Kästchen: Die lassen sich nach dem Neustart auf GitHub antippen.

type sysEntry struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	State string `json:"state"`
}

type sysSummary struct {
	Format  string     `json:"format"`
	Version string     `json:"version"`
	Arch    string     `json:"arch"`
	Machine string     `json:"machine"`
	Virtual bool       `json:"virtual"`
	Boot    string     `json:"boot"`
	Action  string     `json:"action"`
	Systems []sysEntry `json:"systems"`
}

func parseSys(body string) (*sysSummary, bool) {
	m := jsonBlock.FindAllStringSubmatch(body, -1)
	for i := len(m) - 1; i >= 0; i-- {
		var s sysSummary
		if json.Unmarshal([]byte(m[i][1]), &s) == nil && s.Format == "fpt-reparatur-v1" && len(s.Systems) > 0 && len(s.Systems) < 20 {
			return &s, true
		}
	}
	return nil, false
}

var quickStates = map[string]bool{"fine": true, "faults": true, "stuck": true, "repaired": true, "partly": true, "undone": true, "refused": true}

var quickTitle = regexp.MustCompile(`^(?:Systemreparatur|System repair): (.{1,80}) / (.{1,80}) \(fpt (\S{1,20}) (\S{1,12}) (UEFI|BIOS|-) (linux|windows) ([a-z]{1,12})( virtual)?\)$`)

// parseQuick liest die Kurzfassung aus dem QR-Code des Live-Systems; sie steht im Titel (sysQuickLink in
// internal/app/sysreport.go).
func parseQuick(title string) (*sysSummary, bool) {
	m := quickTitle.FindStringSubmatch(strings.TrimSpace(title))
	if m == nil || !quickStates[m[7]] {
		return nil, false
	}
	for i := range m {
		if m[i] == "-" {
			m[i] = ""
		}
	}
	return &sysSummary{Version: m[3], Arch: m[4], Machine: m[2], Virtual: m[8] != "", Boot: m[5],
		Systems: []sysEntry{{Kind: m[6], Name: m[1], State: m[7]}}}, true
}

var (
	bootsYes = regexp.MustCompile(`(?mi)^\s*[-*] \[x\] startet wieder`)
	bootsNo  = regexp.MustCompile(`(?mi)^\s*[-*] \[x\] startet nicht`)
)

const (
	resBoots  = "✅ startet wieder / boots again"
	resDead   = "❌ startet nicht / does not boot"
	resRepair = "🔧 repariert, Start noch offen / repaired, boot not confirmed yet"
)

func sysResult(e sysEntry, body string) string {
	yes, no := bootsYes.MatchString(body), bootsNo.MatchString(body)
	switch e.State {
	case "repaired", "partly":
		switch {
		case yes && !no:
			return resBoots
		case no && !yes:
			return resDead
		case e.State == "partly":
			return "⚠️ nicht ganz repariert / not fully repaired"
		}
		return resRepair
	case "fine":
		return "nichts gefunden / nothing found"
	case "undone":
		return "zurückgenommen / undone"
	case "refused":
		return "– nicht möglich / not possible"
	}
	return "❌ nicht repariert / not repaired"
}

// sysRow ist eine Zeile der Tabelle; alles darin ist schon entschärft.
type sysRow struct {
	name, machine, result, version, report string
	number                                 int
}

func sysRows(issues []issue) []sysRow {
	var rows []sysRow
	for _, is := range issues {
		s, ok := parseSys(is.Body)
		if !ok {
			s, ok = parseQuick(is.Title)
		}
		if !ok || skip(is) {
			continue
		}
		var where []string
		for _, x := range []string{s.Machine, s.Arch, s.Boot} {
			if x != "" {
				where = append(where, esc(x))
			}
		}
		if s.Virtual {
			where = append(where, "virtuell / virtual")
		}
		for _, e := range s.Systems {
			rows = append(rows, sysRow{esc(e.Name), strings.Join(where, " · "), sysResult(e, is.Body), esc(s.Version), link(is), is.Number})
		}
	}
	return rows
}

// ---------- von Hand eingetragen ----------

//go:embed eintraege.json
var eintraege []byte

const eintraegeFile = "scripts/hardwareliste/eintraege.json"

// entry ist ein Ergebnis, das jemand mit Schreibrecht über das Formular „Run workflow“ eingetragen hat.
type entry struct {
	Art         string `json:"art"` // laufwerk oder system
	Name        string `json:"name"`
	Rechner     string `json:"rechner,omitempty"` // beim Laufwerk der Anschluss
	Prozessor   string `json:"prozessor,omitempty"`
	Start       string `json:"start,omitempty"`  // BIOS, UEFI …
	Geraet      string `json:"geraet,omitempty"` // „virtuelle Maschine“; leer: echtes Gerät
	Laufwerk    string `json:"laufwerk,omitempty"`
	Groesse     string `json:"groesse,omitempty"`
	Verfahren   string `json:"verfahren,omitempty"`
	Verschluess string `json:"verschluesselung,omitempty"`
	Schaden     string `json:"schaden,omitempty"`
	Ergebnis    string `json:"ergebnis"`
	Notiz       string `json:"notiz,omitempty"`
	Version     string `json:"version,omitempty"`
	Issue       int    `json:"issue,omitempty"`
}

const virtual = "virtuelle Maschine"

// entryResults: die Auswahl im Formular und was daraus in der Liste wird. Im Formular steht die Art davor („System: …“).
var entryResults = map[string]map[string]string{
	"system": {"startet wieder": resBoots, "startet nicht": resDead, "repariert, Start offen": resRepair,
		"nur untersucht": "nur untersucht / examined only", "nicht repariert": "❌ nicht repariert / not repaired",
		"zurückgenommen": "zurückgenommen / undone"},
	"laufwerk": {"nur lesend geprüft": "nur lesend geprüft / read-only check", "Löschung bestanden": "✅ bestanden / passed",
		"Löschung fehlgeschlagen": "❌ fehlgeschlagen / failed", "Klonen bestanden": "✅ geklont / cloned",
		"Datenrettung bestanden": "✅ Dateien gerettet / files recovered", "Fälschung erkannt": "⚠️ Fälschung erkannt / fake detected"},
}

func (e entry) check() error {
	if strings.TrimSpace(e.Name) == "" {
		return errors.New("der Name fehlt")
	}
	if entryResults[e.Art] == nil {
		return fmt.Errorf("Art %q gibt es nicht", e.Art)
	}
	if entryResults[e.Art][e.Ergebnis] == "" {
		return fmt.Errorf("das Ergebnis %q passt nicht zu %q", e.Ergebnis, e.Art)
	}
	if e.Issue < 0 {
		return errors.New("die Nummer der Meldung ist ungültig")
	}
	return nil
}

// key: Gleicher Schlüssel heißt dasselbe Gerät, das neue Ergebnis ersetzt dann das alte.
func (e entry) key() string {
	return strings.ToLower(strings.Join([]string{e.Art, e.Name, e.Rechner, e.Prozessor, e.Start, e.Geraet, e.Laufwerk, e.Groesse, e.Verfahren, e.Verschluess}, "\x00"))
}

// join setzt die ausgefüllten Angaben für eine Tabellenzelle zusammen.
func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, esc(p))
		}
	}
	return strings.Join(out, " · ")
}

func (e entry) machine() string {
	g := ""
	if e.Geraet == virtual {
		g = "virtuell / virtual"
	}
	return join(e.Rechner, e.Prozessor, e.Start, g)
}

// title: der Name, darunter klein Schaden, Verschlüsselung und Notiz.
func (e entry) title() string {
	s := esc(e.Name)
	if x := join(e.Schaden, e.Verschluess, e.Notiz); x != "" {
		s += "<br><sub>" + x + "</sub>"
	}
	return s
}

func (e entry) report() string {
	if e.Issue > 0 {
		return link(issue{Number: e.Issue}) + " ✔ bestätigt / confirmed"
	}
	return "von Hand eingetragen / added by hand"
}

func manual(data []byte) ([]entry, error) {
	var l []entry
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("eintraege.json: %w", err)
	}
	for i, e := range l {
		if err := e.check(); err != nil {
			return nil, fmt.Errorf("eintraege.json, Eintrag %d: %w", i+1, err)
		}
	}
	return l, nil
}

// formEntry liest das Formular. Die Werte kommen aus Umgebungsvariablen, nie aus einer Befehlszeile.
func formEntry(env func(string) string) (entry, error) {
	get := func(k string) string {
		v := strings.TrimSpace(env(k))
		if v == "–" { // in den Auswahllisten: keine Angabe
			return ""
		}
		return v
	}
	e := entry{Name: get("NAME"), Rechner: get("RECHNER"), Prozessor: get("PROZESSOR"), Start: get("START"), Geraet: get("GERAET"),
		Laufwerk: get("LAUFWERK"), Groesse: get("GROESSE"), Verfahren: get("VERFAHREN"), Verschluess: get("VERSCHLUESSELUNG"),
		Schaden: get("SCHADEN"), Notiz: get("NOTIZ"), Version: strings.TrimPrefix(get("VERSION"), "v")}
	if e.Geraet != virtual {
		e.Geraet = ""
	}
	art, result, _ := strings.Cut(get("ERGEBNIS"), ": ")
	e.Art, e.Ergebnis = strings.ToLower(art), result
	if n := strings.TrimPrefix(get("ISSUE"), "#"); n != "" {
		var err error
		if e.Issue, err = strconv.Atoi(n); err != nil {
			return e, fmt.Errorf("Meldung %q ist keine Nummer", n)
		}
	}
	return e, e.check()
}

// change trägt den Eintrag aus dem Formular ein oder löscht ihn.
func change(data []byte, env func(string) string) ([]byte, []entry, error) {
	l, err := manual(data)
	if err != nil {
		return nil, nil, err
	}
	e, err := formEntry(env)
	if err != nil {
		return nil, nil, err
	}
	if env("AKTION") == "löschen" {
		if l, err = remove(l, e); err != nil {
			return nil, nil, err
		}
	} else {
		pos := len(l)
		for i, old := range l {
			if old.key() == e.key() { // dasselbe noch einmal: neues Ergebnis statt zweiter Zeile
				pos = i
			}
		}
		l = append(l[:pos:pos], append([]entry{e}, l[min(pos+1, len(l)):]...)...)
	}
	b, err := encode(l)
	return b, l, err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// remove löscht genau einen Eintrag: gleicher Name und gleiche Art; weitere ausgefüllte Felder grenzen ein.
func remove(l []entry, e entry) ([]entry, error) {
	same := func(want, have string) bool { return want == "" || strings.EqualFold(want, have) }
	hit := -1
	for i, o := range l {
		if o.Art != e.Art || !strings.EqualFold(o.Name, e.Name) || !same(e.Rechner, o.Rechner) || !same(e.Prozessor, o.Prozessor) ||
			!same(e.Start, o.Start) || !same(e.Geraet, o.Geraet) || !same(e.Laufwerk, o.Laufwerk) || !same(e.Groesse, o.Groesse) ||
			!same(e.Verfahren, o.Verfahren) || !same(e.Verschluess, o.Verschluess) {
			continue
		}
		if hit >= 0 {
			return nil, fmt.Errorf("%q gibt es mehrmals – bitte auch Rechner, Prozessor und die anderen Felder wie in der Liste ausfüllen", e.Name)
		}
		hit = i
	}
	if hit < 0 {
		return nil, fmt.Errorf("%q steht nicht unter den von Hand eingetragenen Ergebnissen", e.Name)
	}
	return append(l[:hit:hit], l[hit+1:]...), nil
}

func encode(l []entry) ([]byte, error) {
	var b strings.Builder
	b.WriteString("[\n")
	for i, x := range l {
		j, err := json.Marshal(x)
		if err != nil {
			return nil, err
		}
		b.WriteString("  " + string(j))
		if i < len(l)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return []byte(b.String()), nil
}

func saveEntry() ([]entry, error) {
	data, err := os.ReadFile(eintraegeFile)
	if err != nil {
		return nil, err
	}
	out, l, err := change(data, os.Getenv)
	if err != nil {
		return nil, err
	}
	return l, os.WriteFile(eintraegeFile, out, 0o644)
}

func renderSystems(w io.Writer, issues []issue, hand []entry) {
	rows := sysRows(issues)
	for _, e := range hand {
		if e.Art == "system" {
			rows = append(rows, sysRow{e.title(), e.machine(), entryResults[e.Art][e.Ergebnis], esc(e.Version), e.report(), e.Issue})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := strings.ToLower(rows[i].name), strings.ToLower(rows[j].name)
		if a != b {
			return a < b
		}
		return rows[i].number > rows[j].number
	})
	fmt.Fprint(w, `
## Reparierte Systeme / Repaired systems

Ergebnisse der Systemreparatur (`+"`fpt sysrepair`"+`, in der Oberfläche *System startet nicht*). Einreichen: nach der Reparatur
*Auf GitHub einreichen*, im Textmenü Punkt 29 → 3. Startet der Rechner danach, im Bericht auf GitHub das Kästchen
antippen, dann steht es auch hier. **Virtuell** heißt: in einer virtuellen Maschine geprüft, nicht auf einem echten Rechner.

🇬🇧 Results of the system repair (`+"`fpt sysrepair`"+`). Submit: after the repair *Submit on GitHub*, in the text menu item 29 → 3.
Once the computer has restarted, tick the box in the report on GitHub and it shows up here. **Virtual** means tested in a
virtual machine, not on a real computer.

`)
	if len(rows) == 0 {
		fmt.Fprintln(w, "*Noch keine Berichte. / No reports yet.*")
		return
	}
	fmt.Fprintln(w, "| System | Rechner<br>Computer | Ergebnis<br>Result | fpt | Bericht<br>Report |")
	fmt.Fprintln(w, "|---|---|---|---|---|")
	for _, r := range rows {
		fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n", r.name, r.machine, r.result, r.version, r.report)
	}
}
