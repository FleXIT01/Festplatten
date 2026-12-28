package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

// Laufwerks-Check: Gesundheitswerte, Lesestichprobe und Tempo in rund einer Minute, am Ende ein Urteil. Liest nur.

func init() {
	register(&command{name: "check", aliases: []string{"laufwerkscheck", "pruefen"}, group: "Diagnose",
		short: "Laufwerks-Check: Gesundheit, Lesestichprobe und Tempo, am Ende ein klares Urteil (liest nur, rund eine Minute)",
		usage: "check GERÄT [--json]", run: cmdCheck})
}

// Urteile des Laufwerks-Checks.
const (
	checkGood    = "ok"      // in Ordnung
	checkUnknown = "unknown" // Lesen geht, aber keine Gesundheitswerte
	checkBackup  = "backup"  // bald sichern
	checkReplace = "replace" // tauschen
)

type checkResult struct {
	Device     string             `json:"device"`
	Model      string             `json:"model"`
	Size       int64              `json:"size"`
	Kind       string             `json:"kind"`
	Health     string             `json:"health,omitempty"`
	SmartError string             `json:"smart_error,omitempty"`
	Hours      int64              `json:"power_on_hours,omitempty"`
	Written    int64              `json:"bytes_written,omitempty"`
	Sample     *diag.SampleResult `json:"read_sample,omitempty"`
	Bench      *diag.BenchResult  `json:"benchmark,omitempty"`
	Verdict    string             `json:"verdict"`
	Reasons    []string           `json:"reasons,omitempty"`

	cl       driveKind
	slow     bool
	benchErr error
}

func cmdCheck(args []string) error {
	c := find("check")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if disk.IsPartition(pos[0]) {
		return fmt.Errorf("%s ist nur ein Teil eines Laufwerks. Der Laufwerks-Check prüft immer das ganze Laufwerk – das Laufwerk selbst angeben", pos[0])
	}
	adminHint()
	d, err := openRead(pos[0], true)
	if err != nil {
		return err
	}
	defer d.Close()
	inf := benchInfo(pos[0], d)
	if inf == nil {
		return fmt.Errorf("Der Laufwerks-Check braucht ein echtes Laufwerk, keine Image-Datei")
	}
	r, err := runCheck(d, inf)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(r)
	} else {
		printCheck(r, inf)
	}
	return checkError(r)
}

// runCheck misst und urteilt.
func runCheck(d disk.Device, inf *disk.Info) (*checkResult, error) {
	r := &checkResult{Device: inf.Path, Model: inf.Model, Size: d.Size()}
	r.cl, _ = classifyDrive(d, inf)
	r.Kind = r.cl.ID
	ui.Info("Lese Gesundheitswerte (SMART) ...")
	sm, err := smart.Read(d)
	if err != nil {
		r.SmartError = err.Error()
	} else {
		r.Health, r.Hours, r.Written = sm.Health, sm.PowerOnHours, sm.BytesWritten
	}
	if r.Health != "SCHLECHT" { // ein krankes Laufwerk nicht noch belasten
		p := ui.NewCount("Lese Stichproben", 300)
		r.Sample = diag.Sample(d, 300, 45*time.Second, p, stopped)
		p.Finish()
		if len(r.Sample.Bad) == 0 && !r.Sample.Stopped && d.Size() >= 64<<20 {
			if r.Bench, r.benchErr = diag.Bench(d, diag.BenchOptions{Duration: 3 * time.Second}); r.benchErr == nil {
				r.slow = assessBench(d, inf, r.Bench)
			}
		}
	}
	if stopped() {
		return nil, fmt.Errorf("abgebrochen")
	}
	r.judge(sm)
	return r, nil
}

// judge fasst zusammen; das schlechteste Einzelergebnis zählt. sm ist nil, wenn SMART nicht lesbar war.
func (r *checkResult) judge(sm *smart.Report) {
	r.Verdict = checkGood
	if sm != nil {
		r.Reasons = append(r.Reasons, sm.Reasons...) // auch Hinweise ohne Einfluss aufs Urteil (Kabel)
	}
	switch {
	case sm == nil && r.cl.ID != "flash": // Sticks und Karten haben nie Gesundheitswerte
		r.Verdict = checkUnknown
	case sm == nil:
	case sm.Health != "GUT":
		r.Verdict = checkBackup
		if sm.Health == "SCHLECHT" || sm.Pending+sm.Uncorrect >= 10 {
			r.Verdict = checkReplace
		}
	}
	if r.benchErr != nil {
		r.Reasons = append(r.Reasons, ui.Tf("Lesefehler beim Messen des Tempos: %v", r.benchErr))
		r.Verdict = checkReplace
	}
	if s := r.Sample; s != nil {
		if n := len(s.Slow); n >= 3 {
			r.Reasons = append(r.Reasons, ui.Tf("Auffallend langsame Stellen beim Lesen: %d", n))
			if r.Verdict != checkReplace {
				r.Verdict = checkBackup
			}
		}
		if n := len(s.Bad); n > 0 {
			r.Reasons = append(r.Reasons, ui.Tf("Unlesbare Stellen: %d (erste bei %s)", n, ui.SI(s.Bad[0])))
			r.Verdict = checkReplace
		}
	}
}

func printCheck(r *checkResult, inf *disk.Info) {
	ui.Header(ui.Tf("Laufwerks-Check: %s", r.Device))
	row := func(name, value string) { ui.Printf("  %-22s %s\n", ui.T(name), value) }
	row("Laufwerk", strings.TrimSpace(r.Model+"  "+ui.SI(r.Size)))
	row("Art", ui.T(r.cl.Name))
	switch {
	case r.SmartError != "" && r.cl.ID == "flash":
		row("Gesundheit", ui.T("Werte dazu haben Sticks und Karten nicht"))
	case r.SmartError != "":
		row("Gesundheit", ui.T("nicht lesbar"))
	default:
		row("Gesundheit", ui.T(r.Health))
	}
	if r.Hours > 0 {
		row("Betriebsstunden", fmt.Sprintf("%d", r.Hours))
	}
	if r.Written > 0 {
		row("Geschrieben", ui.SI(r.Written))
	}
	if s := r.Sample; s != nil {
		row("Gelesene Stellen", ui.Tf("%d, davon unlesbar: %d, langsam: %d", s.Points, len(s.Bad), len(s.Slow)))
		if s.Partial && len(s.Bad) == 0 {
			ui.Info("Das Laufwerk ist langsam: Nach 45 Sekunden war nicht jede Stelle der Stichprobe gelesen.")
		}
	} else {
		ui.Info("Lesetest ausgelassen, um das kranke Laufwerk nicht zu belasten.")
	}
	if r.Bench != nil {
		row("Lesetempo", fmt.Sprintf("%.0f MB/s", r.Bench.SeqReadMB))
		printAssessment(r.Bench, r.slow)
	}
	for _, x := range r.Reasons {
		ui.Warn("%s", x)
	}
	switch r.Verdict {
	case checkGood:
		ui.OK("Urteil: IN ORDNUNG. Das ist eine Stichprobe – ganz genau prüfen der lange Selbsttest und der Oberflächentest.")
	case checkUnknown:
		ui.Warn("Urteil: UNKLAR. Das Lesen klappt, aber das Laufwerk oder sein USB-Gehäuse gibt keine Gesundheitswerte her.")
	case checkBackup:
		ui.Warn("Urteil: BALD SICHERN. Das Laufwerk zeigt erste Auffälligkeiten – wichtige Daten sichern und im Auge behalten.")
	}
	if r.cl.ID == "flash" && r.Verdict != checkReplace {
		ui.Info("Ob der Speicher wirklich so groß ist wie angegeben, prüft der Fälschungstest: fpt fakecheck %s", inf.Path)
	}
}

// checkError: Ein Laufwerk zum Tauschen ist kein Erfolg (sonst zeigt die Oberfläche einen grünen Haken).
func checkError(r *checkResult) error {
	if r.Verdict == checkReplace {
		return fmt.Errorf("Urteil: TAUSCHEN. Wichtige Daten sofort sichern und das Laufwerk ersetzen")
	}
	return nil
}
