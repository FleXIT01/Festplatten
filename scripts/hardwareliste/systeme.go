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
	Art      string `json:"art"` // laufwerk oder system
	Name     string `json:"name"`
	Rechner  string `json:"rechner,omitempty"` // beim Laufwerk der Anschluss
	Groesse  string `json:"groesse,omitempty"`
	Ergebnis string `json:"ergebnis"`
	Version  string `json:"version,omitempty"`
	Issue    int    `json:"issue,omitempty"`
}

// entryResults: die Auswahl im Formular und was daraus in der Liste wird.
var entryResults = map[string]map[string]string{
	"system": {"startet wieder": resBoots, "startet nicht": resDead, "repariert, Start offen": resRepair},
	"laufwerk": {"nur lesend geprüft": "nur lesend geprüft / read-only check", "Löschung bestanden": "✅ bestanden / passed",
		"Löschung fehlgeschlagen": "❌ fehlgeschlagen / failed"},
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

// addEntry hängt den Eintrag aus dem Formular an. Die Werte kommen aus Umgebungsvariablen, nie aus einer Befehlszeile.
func addEntry(data []byte, env func(string) string) ([]byte, []entry, error) {
	l, err := manual(data)
	if err != nil {
		return nil, nil, err
	}
	e := entry{Art: strings.ToLower(env("ART")), Name: strings.TrimSpace(env("NAME")), Rechner: strings.TrimSpace(env("RECHNER")),
		Groesse: strings.TrimSpace(env("GROESSE")), Ergebnis: env("ERGEBNIS"), Version: strings.TrimPrefix(strings.TrimSpace(env("VERSION")), "v")}
	if n := strings.TrimPrefix(strings.TrimSpace(env("ISSUE")), "#"); n != "" {
		if e.Issue, err = strconv.Atoi(n); err != nil {
			return nil, nil, fmt.Errorf("Meldung %q ist keine Nummer", n)
		}
	}
	if err := e.check(); err != nil {
		return nil, nil, err
	}
	for i, old := range l { // dasselbe noch einmal: neues Ergebnis statt zweiter Zeile
		if old.Art == e.Art && strings.EqualFold(old.Name, e.Name) && strings.EqualFold(old.Rechner, e.Rechner) {
			l = append(l[:i], l[i+1:]...)
			break
		}
	}
	l = append(l, e)
	var b strings.Builder
	b.WriteString("[\n")
	for i, x := range l {
		j, err := json.Marshal(x)
		if err != nil {
			return nil, nil, err
		}
		b.WriteString("  " + string(j))
		if i < len(l)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return []byte(b.String()), l, nil
}

func saveEntry() ([]entry, error) {
	data, err := os.ReadFile(eintraegeFile)
	if err != nil {
		return nil, err
	}
	out, l, err := addEntry(data, os.Getenv)
	if err != nil {
		return nil, err
	}
	return l, os.WriteFile(eintraegeFile, out, 0o644)
}

func renderSystems(w io.Writer, issues []issue, hand []entry) {
	rows := sysRows(issues)
	for _, e := range hand {
		if e.Art == "system" {
			rows = append(rows, sysRow{esc(e.Name), esc(e.Rechner), entryResults[e.Art][e.Ergebnis], esc(e.Version), e.report(), e.Issue})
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
