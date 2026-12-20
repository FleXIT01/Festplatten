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
	rep := &hwReport{Tool: fpt.AppName, Version: fpt.Version, Source: sourceRevision(), System: runtime.GOOS + "/" + runtime.GOARCH,
		Date: time.Now(), Device: pos[0], Size: d.Size(), Destructive: *destructive}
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
	step := func(name string, f func() (string, string, interface{})) {
		t0 := time.Now()
		st, det, data := f()
		s := hwStep{Name: name, Status: st, Detail: det, Data: data, Millis: time.Since(t0).Milliseconds()}
		rep.Steps = append(rep.Steps, s)
		mark := map[string]string{"OK": ui.Green("✔"), "WARNUNG": ui.Yellow("⚠"), "FEHLER": ui.Red("✖")}[st]
		if mark == "" {
			mark = ui.Dim("–")
		}
		ui.Printf("%s %-48s %s %s\n", mark, name, ui.Bold(st), det)
	}
	ui.Header("Hardware-Prüfung: " + pos[0])

	// ---------- lesende Prüfungen ----------
	var id *ata.Identify
	var caps *sanitize.Caps
	step("Identifikation", func() (string, string, interface{}) {
		if c, err := ata.NVMeIdentifyController(d); err == nil {
			rep.Protocol, rep.Model, rep.Serial, rep.Firmware = "NVMe", c.Model, c.Serial, c.Firmware
			return "OK", fmt.Sprintf("NVMe: %s, FW %s", c.Model, c.Firmware), map[string]interface{}{"controller": c, "raw": c.Raw}
		}
		if i, err := ata.IdentifyATA(d); err == nil {
			id = i
			rep.Protocol, rep.Model, rep.Serial, rep.Firmware = "ATA", i.Model, i.Serial, i.Firmware
			return "OK", fmt.Sprintf("ATA: %s, FW %s, %d Sektoren à %d Byte", i.Model, i.Firmware, i.Sectors, i.LogicalSector), map[string]interface{}{"identify": i, "raw": i.Raw}
		} else {
			rep.Protocol = "SCSI/USB"
			return "WARNUNG", "weder NVMe noch ATA erreichbar (USB-Adapter ohne Durchreichung?): " + err.Error(), nil
		}
	})
	if inf != nil {
		if h := raidControllerHint(inf.Model, inf.Vendor); h != "" {
			step("RAID-Controller", func() (string, string, interface{}) { return "WARNUNG", h, nil })
		}
	}
	step("SMART / Health", func() (string, string, interface{}) {
		r, err := smart.Read(d)
		if err != nil {
			return "NICHT UNTERSTÜTZT", err.Error(), nil
		}
		return "OK", fmt.Sprintf("%s, %d °C, %d Betriebsstunden", r.Health, r.TemperatureC, r.PowerOnHours), r
	})
	step("Hardware-Löschverfahren", func() (string, string, interface{}) {
		c, err := sanitize.Detect(d)
		if err != nil {
			return "FEHLER", err.Error(), nil
		}
		caps = c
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
			return "WARNUNG", "nicht bestätigt: " + strings.Join(unverified, ", ") + " – das Gerät beantwortet die Abfrage nicht (typisch für USB-Sticks); kein Hardware-Löschen nachweisbar, überschreiben verwenden", c.Options
		case len(av) == 0 && len(blocked) > 0:
			// Vorhanden, aber gesperrt (meist „frozen“ durch das BIOS) – das ist kein fehlendes Verfahren.
			return "WARNUNG", fmt.Sprintf("vorhanden, aber gesperrt: %s – %s", strings.Join(blocked, ", "), reason), c.Options
		case len(av) == 0:
			return "WARNUNG", "kein Verfahren nutzbar (Laufwerk meldet keine Löschbefehle)", c.Options
		case len(blocked) > 0:
			return "OK", fmt.Sprintf("%s; gesperrt: %s – %s", strings.Join(av, ", "), strings.Join(blocked, ", "), reason), c.Options
		}
		return "OK", strings.Join(av, ", "), c.Options
	})
	step("HPA / DCO", func() (string, string, interface{}) {
		if caps == nil || caps.HPA == nil {
			return "NICHT UNTERSTÜTZT", "nur bei ATA", nil
		}
		h, dco := caps.HPA.Describe()
		if caps.HPA.Error != "" {
			return "WARNUNG", h, caps.HPA
		}
		return "OK", "HPA " + h + "; DCO " + dco, caps.HPA
	})
	step("TCG Opal", func() (string, string, interface{}) {
		o, err := ata.OpalDiscovery(d)
		if err != nil {
			return "NICHT UNTERSTÜTZT", err.Error(), nil
		}
		return "OK", fmt.Sprintf("%v, Sperre %v", o.SSC, o.LockingEnabled), o
	})
	step("Direktes Lesen (ohne Betriebssystem-Treiberpfad)", func() (string, string, interface{}) {
		x, err := ata.NewDirect(d, 5*time.Second)
		if err != nil {
			return "NICHT UNTERSTÜTZT", err.Error(), nil
		}
		ss := int64(d.SectorSize())
		last := (d.Size()/ss - 1) * ss
		for _, off := range []int64{0, last} {
			a, b := make([]byte, ss), make([]byte, ss)
			if _, err := x.ReadAt(a, off); err != nil {
				return "FEHLER", fmt.Sprintf("Direktlesen bei %d: %v", off, err), nil
			}
			if _, err := d.ReadAt(b, off); err != nil {
				return "FEHLER", fmt.Sprintf("Normallesen bei %d: %v", off, err), nil
			}
			if !bytes.Equal(a, b) {
				return "FEHLER", fmt.Sprintf("Direkt- und Normallesen liefern bei %d Verschiedenes", off), nil
			}
		}
		return "OK", "erster und letzter Sektor identisch", nil
	})

	// ---------- schreibende Prüfungen ----------
	if *destructive {
		ui.Println("\n  Ziel: " + describe(inf))
		if !ui.ConfirmDestructive("Hardware-Prüfung mit Löschen von "+pos[0], "LÖSCHEN") {
			return fmt.Errorf("abgebrochen")
		}
		step("Schreiben und Zurücklesen", func() (string, string, interface{}) {
			n, err := fillRandom(d, 32)
			if err != nil {
				return "FEHLER", err.Error(), nil
			}
			return "OK", fmt.Sprintf("%d zufällige Blöcke geschrieben und identisch gelesen", n), nil
		})
		step("HPA setzen und wieder entfernen", func() (string, string, interface{}) {
			if id == nil || !id.HPASupported {
				return "NICHT UNTERSTÜTZT", "Laufwerk ohne HPA-Funktion", nil
			}
			if caps != nil && caps.HPA != nil && caps.HPA.HPAActive {
				return "ÜBERSPRUNGEN", "HPA ist bereits aktiv – nichts verändert", nil
			}
			native := id.Sectors
			if err := ata.SetMaxSectors(d, id, native-2048, false); err != nil {
				return "FEHLER", "HPA setzen: " + err.Error(), nil
			}
			id2, err := ata.IdentifyATA(d)
			if err != nil || id2.Sectors != native-2048 {
				return "FEHLER", "Kapazität nach HPA-Setzen nicht verringert", nil
			}
			h := sanitize.CheckHPA(d, id2)
			if !h.HPAActive {
				return "FEHLER", "gesetzte HPA wird nicht erkannt", h
			}
			if err := sanitize.RemoveHPA(d, id2, h, false); err != nil {
				return "FEHLER", "HPA entfernen: " + err.Error(), nil
			}
			id3, err := ata.IdentifyATA(d)
			if err != nil || id3.Sectors != native {
				return "FEHLER", "Kapazität nach dem Entfernen nicht wiederhergestellt", nil
			}
			return "OK", "2048 Sektoren versteckt, erkannt und wieder freigegeben (flüchtig)", nil
		})
		var methods []string
		if caps != nil {
			for _, o := range caps.Options {
				if o.Available && o.Blocked == "" && o.ID != "trim" && (*allMethods || o.ID == *method || (*method == "auto" && o.ID == caps.Recommend)) {
					methods = append(methods, o.ID)
				}
			}
		}
		if len(methods) == 0 {
			step("Hardware-Löschung", func() (string, string, interface{}) {
				return "NICHT UNTERSTÜTZT", "kein nutzbares Verfahren", nil
			})
		}
		for _, m := range methods {
			m := m
			step("Hardware-Löschung "+m, func() (string, string, interface{}) {
				if _, err := fillRandom(d, 64); err != nil { // Altdaten für die Fingerabdruck-Kontrolle
					return "FEHLER", "Testdaten schreiben: " + err.Error(), nil
				}
				planted, err := plantTestFiles(d, 16) // echte Fotos für die Gegenprobe
				if err != nil {
					return "FEHLER", "Testdateien schreiben: " + err.Error(), nil
				}
				if n, err := findPlanted(d, planted); err != nil || n < len(planted) {
					return "FEHLER", fmt.Sprintf("Gegenprobe nicht möglich: vor der Löschung nur %d von %d Testdateien auffindbar", n, len(planted)), nil
				}
				r := sanitize.RunVerified(d, caps, m, "", 1)
				if !r.Success {
					return "FEHLER", r.Error, r
				}
				if r.Checked == 0 {
					return "WARNUNG", "Löschung gemeldet, aber nichts zu vergleichen", r
				}
				left, err := findPlanted(d, planted)
				if err != nil {
					return "WARNUNG", fmt.Sprintf("in %s; %d Stichproben alle verändert; Gegenprobe nicht durchführbar: %v", ui.Duration(r.Finished.Sub(r.Started)), r.Checked, err), r
				}
				if left > 0 {
					return "FEHLER", fmt.Sprintf("Gegenprobe: %d von %d Testdateien nach der Löschung noch auffindbar – Löschung unwirksam", left, len(planted)), r
				}
				return "OK", fmt.Sprintf("in %s; %d Stichproben alle verändert; Gegenprobe: 0 von %d Testdateien auffindbar", ui.Duration(r.Finished.Sub(r.Started)), r.Checked, len(planted)), r
			})
		}
	}

	// ---------- Protokoll ----------
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	name := fmt.Sprintf("fpt-hwtest-%s-%s", time.Now().Format("20060102-150405"), safeName(rep.Model+"-"+rep.Serial))
	jb, _ := json.MarshalIndent(rep, "", "  ")
	jp := filepath.Join(*outDir, name+".json")
	if err := writeOutput(jp, jb, 0o644); err != nil {
		return err
	}
	var tb strings.Builder
	fmt.Fprintf(&tb, "Hardware-Prüfprotokoll – %s %s\r\n", rep.Tool, rep.Version)
	if rep.Source != "" {
		fmt.Fprintf(&tb, "Quellcode-Stand: %s\r\n", rep.Source)
	}
	fmt.Fprintf(&tb, "Datum: %s, System: %s\r\nGerät: %s – %s, SN %s, FW %s, %s, %s\r\nSchreibende Tests: %v\r\n\r\n",
		rep.Date.Format("02.01.2006 15:04"), rep.System, rep.Device, rep.Model, shortSerial(rep.Serial), rep.Firmware, rep.Protocol, ui.SI(rep.Size), rep.Destructive)
	failed := 0
	for _, s := range rep.Steps {
		fmt.Fprintf(&tb, "%-50s %-18s %s\r\n", s.Name, s.Status, s.Detail)
		if s.Status == "FEHLER" {
			failed++
		}
	}
	tp := filepath.Join(*outDir, name+".txt")
	_ = writeOutput(tp, []byte(tb.String()), 0o644)
	ui.Println()
	ui.OK("Prüfprotokoll: %s, %s", jp, tp)
	caseFile("Hardware-Prüfprotokoll", jp, map[string]string{"fehler": fmt.Sprint(failed)})
	ui.Info("Bitte gern einreichen – so wird fpt auf weiterer Hardware bestätigt (später erneut: fpt hwtest submit).")
	showHWSubmission(rep, jp, *noOpen)
	if failed > 0 {
		return fmt.Errorf("%d Prüfschritt(e) fehlgeschlagen", failed)
	}
	return nil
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
		_ = d.Sync()
		if _, err := d.ReadAt(r, off); err != nil {
			return i, fmt.Errorf("Lesen bei %d: %v", off, err)
		}
		if !bytes.Equal(w, r) {
			return i, fmt.Errorf("gelesene Daten weichen bei %d ab", off)
		}
	}
	return n, nil
}
