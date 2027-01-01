package app

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

func init() {
	register(&command{name: "hwtest", aliases: []string{"hardwaretest", "pruefprotokoll"}, group: "Diagnose",
		short: "Hardware-Prüfprogramm: alle Laufwerksfunktionen testen und Prüfprotokoll schreiben",
		usage: "hwtest GERÄT [--destructive] [--all-methods] [--method ID] [--out ORDNER] [--no-open]\n" +
			"       hwtest submit [PROTOKOLL.json] [--out ORDNER]   (Bericht zeigen und als GitHub-Issue einreichen)\n" +
			"       Ohne --destructive nur lesend: Identifikation, SMART, Löschverfahren, HPA/DCO, Opal, Direktlesen.\n" +
			"       Mit --destructive (LÖSCHT DAS LAUFWERK): Schreib-/Lesetest, HPA setzen/entfernen und\n" +
			"       Hardware-Löschung mit Fingerabdruck-Kontrolle (--all-methods: jedes verfügbare Verfahren).\n" +
			"       Danach Gegenprobe: an den Stellen echter Test-Fotos darf die Dateisuche nichts mehr finden.\n" +
			"       Das Protokoll (JSON + Text) hilft, fpt auf weiterer Hardware zu verifizieren. Am Ende zeigt fpt den\n" +
			"       Bericht (Seriennummer gekürzt) und öffnet ein fertig ausgefülltes GitHub-Issue – nur noch absenden.", run: cmdHWTest})
}

// hwStep ist ein Prüfschritt im Protokoll.
type hwStep struct {
	Name   string      `json:"name"`
	Status string      `json:"status"` // OK, WARNUNG, FEHLER, NICHT UNTERSTÜTZT, ÜBERSPRUNGEN
	Detail string      `json:"detail,omitempty"`
	Data   interface{} `json:"data,omitempty"`
	Millis int64       `json:"ms"`
}

type hwReport struct {
	Tool        string    `json:"tool"`
	Version     string    `json:"version"`
	Source      string    `json:"source,omitempty"`
	System      string    `json:"system"`
	Date        time.Time `json:"date"`
	Device      string    `json:"device"`
	Model       string    `json:"model,omitempty"`
	Serial      string    `json:"serial,omitempty"`
	Firmware    string    `json:"firmware,omitempty"`
	Protocol    string    `json:"protocol,omitempty"`
	Size        int64     `json:"size"`
	Bridge      string    `json:"bridge,omitempty"`
	Destructive bool      `json:"destructive"`
	Steps       []hwStep  `json:"steps"`
}

func cmdHWTest(args []string) error {
	fs := flags(find("hwtest"))
	destructive := fs.Bool("destructive", false, "schreibende Tests (LÖSCHT ALLE DATEN auf dem Laufwerk)")
	allMethods := fs.Bool("all-methods", false, "mit --destructive: jedes verfügbare Hardware-Löschverfahren testen")
	method := fs.String("method", "auto", "mit --destructive: zu testendes Löschverfahren")
	outDir := fs.String("out", "hwtest-protokolle", "Ordner für das Prüfprotokoll")
	noOpen := fs.Bool("no-open", false, "den Bericht nicht im Browser öffnen, nur anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) >= 1 && (pos[0] == "submit" || pos[0] == "einreichen") {
		return hwSubmit(pos[1:], *outDir, *noOpen)
	}
	if len(pos) != 1 {
		return fmt.Errorf("genau ein Gerät angeben")
	}
	if err := sanitize.CheckMethod(*method); err != nil {
		return err
	}
	if disk.IsPartition(pos[0]) {
		return fmt.Errorf("%s ist nur ein Teil eines Laufwerks (Partition oder LVM). Der Hardware-Test prüft immer ein ganzes Laufwerk – das Laufwerk selbst angeben", pos[0])
	}
	adminHint()
	var d disk.Device
	var inf *disk.Info
	if *destructive {
		d, inf, err = openForWrite(pos[0], false, true)
	} else {
		d, err = openRead(pos[0], true)
		inf = disk.FindInfo(pos[0])
	}
	if err != nil {
		return err
	}
	defer d.Close()
	if d.IsFile() {
		return fmt.Errorf("hwtest prüft echte Laufwerke – keine Image-Dateien")
	}
	t := &hwTest{d: d, inf: inf, rep: newHWReport(d, inf, pos[0], *destructive)}
	ui.Header(ui.Tf("Hardware-Prüfung: %s", pos[0]))
	t.readTests()
	if *destructive {
		ui.Printf("\n  Ziel: %s\n", describe(inf))
		if !ui.ConfirmDestructive("LÖSCHEN", "Hardware-Prüfung mit Löschen von %s", pos[0]) {
			return fmt.Errorf("abgebrochen")
		}
		t.writeTests(*method, *allMethods)
	}
	jp, failed, err := t.rep.save(*outDir)
	if err != nil {
		return err
	}
	ui.Info("Bitte gern einreichen – so wird fpt auf weiterer Hardware bestätigt (später erneut: fpt hwtest submit).")
	showHWSubmission(t.rep, jp, *noOpen)
	if failed > 0 {
		return fmt.Errorf("Fehlgeschlagene Prüfschritte: %d", failed)
	}
	return nil
}

// hwTest ist ein laufender Hardware-Test. Jeder Prüfschritt ist eine Methode, die Status, Einzelheiten und
// Rohdaten fürs Protokoll liefert.
type hwTest struct {
	d    disk.Device
	inf  *disk.Info
	rep  *hwReport
	id   *ata.Identify // nur bei ATA
	caps *sanitize.Caps
}

func newHWReport(d disk.Device, inf *disk.Info, dev string, destructive bool) *hwReport {
	rep := &hwReport{Tool: fpt.AppName, Version: fpt.Version, Source: sourceRevision(), System: runtime.GOOS + "/" + runtime.GOARCH,
		Date: time.Now(), Device: dev, Size: d.Size(), Destructive: destructive}
	if inf != nil {
		rep.Model, rep.Serial = inf.Model, inf.Serial
		if strings.EqualFold(inf.Transport, "usb") {
			rep.Bridge = strings.TrimSpace("USB " + inf.Vendor)
			if _, name := ata.DetectBridge(d); name != "" {
				rep.Bridge = "USB " + name
			}
		} else if inf.Transport != "" {
			rep.Bridge = inf.Transport
		}
	}
	return rep
}

// step führt einen Prüfschritt aus, zeigt ihn an und nimmt ihn ins Protokoll auf.
func (t *hwTest) step(name string, f func() (string, string, interface{})) {
	t0 := time.Now()
	st, det, data := f()
	s := hwStep{Name: name, Status: st, Detail: det, Data: data, Millis: time.Since(t0).Milliseconds()}
	t.rep.Steps = append(t.rep.Steps, s)
	mark := map[string]string{"OK": ui.Green("✔"), "WARNUNG": ui.Yellow("⚠"), "FEHLER": ui.Red("✖")}[st]
	if mark == "" {
		mark = ui.Dim("–")
	}
	ui.Printf("%s %-48s %s %s\n", mark, ui.TE(name), ui.Bold(ui.T(st)), det)
}

// readTests ändert am Laufwerk nichts.
func (t *hwTest) readTests() {
	t.step("Identifikation", t.identify)
	if t.inf != nil {
		if h := raidControllerHint(t.inf.Model, t.inf.Vendor); h != "" {
			t.step("RAID-Controller", func() (string, string, interface{}) { return "WARNUNG", h, nil })
		}
	}
	t.step("SMART / Health", t.smart)
	t.step("Hardware-Löschverfahren", t.eraseMethods)
	t.step("HPA / DCO", t.hiddenAreas)
	t.step("TCG Opal", t.opal)
	t.step("Direktes Lesen (ohne Betriebssystem-Treiberpfad)", t.directRead)
}

// writeTests löscht das Laufwerk. Die Bestätigung holt cmdHWTest vorher ein.
func (t *hwTest) writeTests(method string, allMethods bool) {
	t.step("Schreiben und Zurücklesen", t.writeRead)
	t.step("HPA setzen und wieder entfernen", t.setHPA)
	methods, blocked := selectMethods(t.caps, method, allMethods)
	for _, o := range blocked { // vorhanden, aber gesperrt (meist „frozen“): nicht geprüft, mit Grund
		o := o
		t.step(fmt.Sprintf(ui.N("Hardware-Löschung %s"), o.ID), func() (string, string, interface{}) {
			return "ÜBERSPRUNGEN", o.Blocked, nil
		})
	}
	if len(methods) == 0 && len(blocked) == 0 {
		t.step("Hardware-Löschung", func() (string, string, interface{}) {
			return "NICHT UNTERSTÜTZT", ui.N("kein nutzbares Verfahren"), nil
		})
	}
	for _, m := range methods {
		m := m
		t.step(fmt.Sprintf(ui.N("Hardware-Löschung %s"), m), func() (string, string, interface{}) { return t.erase(m) })
	}
}

// selectMethods liefert die zu prüfenden Löschverfahren und die gewünschten, aber gesperrten.
func selectMethods(c *sanitize.Caps, method string, all bool) (run []string, blocked []sanitize.Option) {
	if c == nil {
		return nil, nil
	}
	for _, o := range c.Options {
		want := all || o.ID == method ||
			method == "auto" && (o.ID == c.Recommend || c.Recommend == "" && o.Blocked != "")
		switch {
		case !want || !o.Available || o.ID == "trim":
		case o.Blocked != "":
			blocked = append(blocked, o)
		default:
			run = append(run, o.ID)
		}
	}
	return run, blocked
}

// save schreibt das Protokoll als JSON und Text nach outDir und liefert die JSON-Datei und die Zahl der Fehler.
func (rep *hwReport) save(outDir string) (string, int, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", 0, err
	}
	name := fmt.Sprintf("fpt-hwtest-%s-%s", time.Now().Format("20060102-150405"), safeName(rep.Model+"-"+rep.Serial))
	jb, _ := json.MarshalIndent(rep, "", "  ")
	jp := filepath.Join(outDir, name+".json")
	if err := writeOutput(jp, jb, 0o644); err != nil {
		return "", 0, err
	}
	var tb strings.Builder
	line := func(s string) { tb.WriteString(s + "\r\n") }
	line(ui.Tf("Hardware-Prüfprotokoll – %s %s", rep.Tool, rep.Version))
	if rep.Source != "" {
		line(ui.Tf("Quellcode-Stand: %s", rep.Source))
	}
	line(ui.Tf("Datum: %s, System: %s", rep.Date.Format("02.01.2006 15:04"), rep.System))
	line(ui.Tf("Gerät: %s – %s, SN %s, FW %s, %s, %s", rep.Device, rep.Model, shortSerial(rep.Serial), rep.Firmware, rep.Protocol, ui.SI(rep.Size)))
	line(ui.Tf("Schreibende Tests: %s", jaNein(rep.Destructive)) + "\r\n")
	failed := 0
	for _, s := range rep.Steps {
		line(fmt.Sprintf("%-50s %-18s %s", ui.TE(s.Name), ui.T(s.Status), ui.TE(s.Detail)))
		if s.Status == "FEHLER" {
			failed++
		}
	}
	tp := filepath.Join(outDir, name+".txt")
	_ = writeOutput(tp, []byte(tb.String()), 0o644)
	ui.Println()
	ui.OK("Prüfprotokoll: %s, %s", jp, tp)
	keepOnStick(stickReports, jp)
	caseFile("Hardware-Prüfprotokoll", jp, map[string]string{"fehler": fmt.Sprint(failed)})
	return jp, failed, nil
}

// identify erkennt Protokoll, Modell und Firmware.
func (t *hwTest) identify() (string, string, interface{}) {
	if c, err := ata.NVMeIdentifyController(t.d); err == nil {
		t.rep.Protocol, t.rep.Model, t.rep.Serial, t.rep.Firmware = "NVMe", c.Model, c.Serial, c.Firmware
		return "OK", fmt.Sprintf("NVMe: %s, FW %s", c.Model, c.Firmware), map[string]interface{}{"controller": c, "raw": c.Raw}
	}
	if i, err := ata.IdentifyATA(t.d); err == nil {
		t.id = i
		t.rep.Protocol, t.rep.Model, t.rep.Serial, t.rep.Firmware = "ATA", i.Model, i.Serial, i.Firmware
		return "OK", fmt.Sprintf(ui.N("ATA: %s, FW %s, %d Sektoren à %d Byte"), i.Model, i.Firmware, i.Sectors, i.LogicalSector), map[string]interface{}{"identify": i, "raw": i.Raw}
	} else {
		t.rep.Protocol = "SCSI/USB"
		return "WARNUNG", fmt.Sprintf(ui.N("weder NVMe noch ATA erreichbar (USB-Adapter ohne Durchreichung?): %v"), err), nil
	}
}

// smartLine fasst den Zustand zusammen; was das Laufwerk nicht meldet, steht nicht als Wert da.
func smartLine(r *smart.Report) string {
	switch {
	case r.TemperatureC < 0 && r.PowerOnHours <= 0:
		return fmt.Sprintf(ui.N("%s, Temperatur und Betriebsstunden meldet das Laufwerk nicht"), r.Health)
	case r.TemperatureC < 0:
		return fmt.Sprintf(ui.N("%s, Temperatur unbekannt, %d Betriebsstunden"), r.Health, r.PowerOnHours)
	}
	return fmt.Sprintf(ui.N("%s, %d °C, %d Betriebsstunden"), r.Health, r.TemperatureC, r.PowerOnHours)
}

// smart liest den Zustand.
func (t *hwTest) smart() (string, string, interface{}) {
	r, err := smart.Read(t.d)
	if err != nil {
		return "NICHT UNTERSTÜTZT", err.Error(), nil
	}
	return healthStatus(r.Health), smartLine(r), r
}

// healthStatus: Ein krankes Laufwerk besteht die Prüfung nicht.
func healthStatus(health string) string {
	switch health {
	case "SCHLECHT":
		return "FEHLER"
	case "VORSICHT":
		return "WARNUNG"
	}
	return "OK"
}

// eraseMethods fragt ab, welche Löschbefehle das Laufwerk anbietet.
func (t *hwTest) eraseMethods() (string, string, interface{}) {
	c, err := sanitize.Detect(t.d)
	if err != nil {
		return "FEHLER", err.Error(), nil
	}
	t.caps = c
	var av, blocked, unverified []string
	reason := ""
	for _, o := range c.Options {
		if !o.Available || o.ID == "trim" {
			continue
		}
		if o.Blocked != "" {
			blocked = append(blocked, o.ID)
			reason = o.Blocked
			continue
		}
		if o.Unverified {
			unverified = append(unverified, o.ID)
			continue
		}
		av = append(av, o.ID)
	}
	switch {
	case len(av) == 0 && len(blocked) == 0 && len(unverified) > 0:
		return "WARNUNG", fmt.Sprintf(ui.N("nicht bestätigt: %s – das Gerät beantwortet die Abfrage nicht (typisch für USB-Sticks); kein Hardware-Löschen nachweisbar, überschreiben verwenden"), strings.Join(unverified, ", ")), c.Options
	case len(av) == 0 && len(blocked) > 0:
		// Vorhanden, aber gesperrt (meist „frozen“ durch das BIOS) – das ist kein fehlendes Verfahren.
		return "WARNUNG", fmt.Sprintf(ui.N("vorhanden, aber gesperrt: %s – %s"), strings.Join(blocked, ", "), reason), c.Options
	case len(av) == 0:
		return "WARNUNG", ui.N("kein Verfahren nutzbar (Laufwerk meldet keine Löschbefehle)"), c.Options
	case len(blocked) > 0:
		return "OK", fmt.Sprintf(ui.N("%s; gesperrt: %s – %s"), strings.Join(av, ", "), strings.Join(blocked, ", "), reason), c.Options
	}
	return "OK", strings.Join(av, ", "), c.Options
}

// hiddenAreas meldet versteckte Bereiche.
func (t *hwTest) hiddenAreas() (string, string, interface{}) {
	if t.caps == nil || t.caps.HPA == nil {
		return "NICHT UNTERSTÜTZT", ui.N("nur bei ATA"), nil
	}
	h, dco := t.caps.HPA.Describe()
	if t.caps.HPA.Error != "" {
		return "WARNUNG", h, t.caps.HPA
	}
	return "OK", fmt.Sprintf("HPA %s; DCO %s", h, dco), t.caps.HPA
}

// opal fragt die Selbstverschlüsselung ab.
func (t *hwTest) opal() (string, string, interface{}) {
	o, err := ata.OpalDiscovery(t.d)
	if err != nil {
		return "NICHT UNTERSTÜTZT", err.Error(), nil
	}
	return "OK", fmt.Sprintf(ui.N("%v, Sperre %v"), o.SSC, o.LockingEnabled), o
}

// directRead vergleicht Direktlesen und normales Lesen.
func (t *hwTest) directRead() (string, string, interface{}) {
	x, err := ata.NewDirect(t.d, 5*time.Second)
	if err != nil {
		return "NICHT UNTERSTÜTZT", err.Error(), nil
	}
	ss := int64(t.d.SectorSize())
	last := (t.d.Size()/ss - 1) * ss
	for _, off := range []int64{0, last} {
		a, b := make([]byte, ss), make([]byte, ss)
		if _, err := x.ReadAt(a, off); err != nil {
			return "FEHLER", fmt.Sprintf(ui.N("Direktlesen bei %d: %v"), off, err), nil
		}
		if _, err := t.d.ReadAt(b, off); err != nil {
			return "FEHLER", fmt.Sprintf(ui.N("Normallesen bei %d: %v"), off, err), nil
		}
		if !bytes.Equal(a, b) {
			return "FEHLER", fmt.Sprintf(ui.N("Direkt- und Normallesen liefern bei %d Verschiedenes"), off), nil
		}
	}
	return "OK", ui.N("erster und letzter Sektor identisch"), nil
}

// writeRead schreibt zufällige Blöcke und liest sie zurück.
func (t *hwTest) writeRead() (string, string, interface{}) {
	n, err := fillRandom(t.d, 32)
	if err != nil {
		return "FEHLER", err.Error(), nil
	}
	return "OK", fmt.Sprintf(ui.N("%d zufällige Blöcke geschrieben und identisch gelesen"), n), nil
}

// setHPA versteckt kurz 2048 Sektoren und gibt sie wieder frei.
func (t *hwTest) setHPA() (string, string, interface{}) {
	if t.id == nil || !t.id.HPASupported {
		return "NICHT UNTERSTÜTZT", ui.N("Laufwerk ohne HPA-Funktion"), nil
	}
	if t.caps != nil && t.caps.HPA != nil && t.caps.HPA.HPAActive {
		return "ÜBERSPRUNGEN", ui.N("HPA ist bereits aktiv – nichts verändert"), nil
	}
	native := t.id.Sectors
	if err := ata.SetMaxSectors(t.d, t.id, native-2048, false); err != nil {
		return "FEHLER", fmt.Sprintf(ui.N("HPA setzen: %v"), err), nil
	}
	id2, err := ata.IdentifyATA(t.d)
	if err != nil || id2.Sectors != native-2048 {
		return "FEHLER", ui.N("Kapazität nach HPA-Setzen nicht verringert"), nil
	}
	h := sanitize.CheckHPA(t.d, id2)
	if !h.HPAActive {
		return "FEHLER", ui.N("gesetzte HPA wird nicht erkannt"), h
	}
	if err := sanitize.RemoveHPA(t.d, id2, h, false); err != nil {
		return "FEHLER", fmt.Sprintf(ui.N("HPA entfernen: %v"), err), nil
	}
	id3, err := ata.IdentifyATA(t.d)
	if err != nil || id3.Sectors != native {
		return "FEHLER", ui.N("Kapazität nach dem Entfernen nicht wiederhergestellt"), nil
	}
	return "OK", ui.N("2048 Sektoren versteckt, erkannt und wieder freigegeben (flüchtig)"), nil
}

// erase löscht mit Verfahren m und sucht danach nach vorher geschriebenen Testfotos.
func (t *hwTest) erase(m string) (string, string, interface{}) {
	if _, err := fillRandom(t.d, 64); err != nil { // Altdaten für die Fingerabdruck-Kontrolle
		return "FEHLER", fmt.Sprintf(ui.N("Testdaten schreiben: %v"), err), nil
	}
	planted, err := plantTestFiles(t.d, 16) // echte Fotos für die Gegenprobe
	if err != nil {
		return "FEHLER", fmt.Sprintf(ui.N("Testdateien schreiben: %v"), err), nil
	}
	if n, err := findPlanted(t.d, planted); err != nil || n < len(planted) {
		return "FEHLER", fmt.Sprintf(ui.N("Gegenprobe nicht möglich: vor der Löschung nur %d von %d Testdateien auffindbar"), n, len(planted)), nil
	}
	r := sanitize.RunVerified(t.d, t.caps, m, "", 1)
	if !r.Success {
		status, detail := eraseFailure(unverifiedMethod(t.caps, m), r)
		return status, detail, r
	}
	if r.Checked == 0 {
		return "WARNUNG", ui.N("Löschung gemeldet, aber nichts zu vergleichen"), r
	}
	left, err := findPlanted(t.d, planted)
	if err != nil {
		return "WARNUNG", fmt.Sprintf(ui.N("in %s; %d Stichproben alle verändert; Gegenprobe nicht durchführbar: %v"), ui.Duration(r.Finished.Sub(r.Started)), r.Checked, err), r
	}
	if left > 0 {
		return "FEHLER", fmt.Sprintf(ui.N("Gegenprobe: %d von %d Testdateien nach der Löschung noch auffindbar – Löschung unwirksam"), left, len(planted)), r
	}
	return "OK", fmt.Sprintf(ui.N("in %s; %d Stichproben alle verändert; Gegenprobe: 0 von %d Testdateien auffindbar"), ui.Duration(r.Finished.Sub(r.Started)), r.Checked, len(planted)), r
}

// eraseFailure ordnet eine gescheiterte Hardware-Löschung ein. Nur wenn das Gerät das Verfahren nie bestätigt
// hat und schon den Startbefehl ablehnt, fehlt ihm die Funktion (USB-Sticks, Issue #21). Alles andere bleibt ein
// Fehler – vor allem „Erfolg gemeldet, Daten noch da“ und ein Abbruch nach dem Start.
func eraseFailure(unverified bool, r *sanitize.Result) (status, detail string) {
	if unverified && r.Refused && r.Checked == 0 {
		return "NICHT UNTERSTÜTZT", fmt.Sprintf(ui.N("Gerät lehnt den Befehl ab: %s"), r.Error)
	}
	return "FEHLER", r.Error
}

// unverifiedMethod sagt, ob das Gerät das Löschverfahren auf Nachfrage nicht bestätigt hat.
func unverifiedMethod(c *sanitize.Caps, id string) bool {
	if c == nil {
		return false
	}
	for _, o := range c.Options {
		if o.ID == id {
			return o.Unverified
		}
	}
	return false
}

// fillRandom schreibt n zufällige 64-KiB-Blöcke an zufällige Stellen und liest sie zurück.
func fillRandom(d disk.Device, n int) (int, error) {
	const bs = 64 << 10
	blocks := d.Size() / bs
	if blocks < 1 {
		return 0, fmt.Errorf("Laufwerk zu klein")
	}
	w, r := disk.AlignedBuf(bs), disk.AlignedBuf(bs)
	for i := 0; i < n; i++ {
		_, _ = rand.Read(w)
		off := wipe.RandIndex(blocks) * bs
		if _, err := d.WriteAt(w, off); err != nil {
			return i, fmt.Errorf("Schreiben bei %d: %v", off, err)
		}
		if err := d.Sync(); err != nil {
			return i, fmt.Errorf("Speichern bei %d: %v", off, err)
		}
		if _, err := d.ReadAt(r, off); err != nil {
			return i, fmt.Errorf("Lesen bei %d: %v", off, err)
		}
		if !bytes.Equal(w, r) {
			return i, fmt.Errorf("gelesene Daten weichen bei %d ab", off)
		}
	}
	return n, nil
}
