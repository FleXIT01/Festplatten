package app

import (
	"runtime"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Einschätzung des Lesetempos: Ist es normal für diese Laufwerksart, oder bremst der Anschluss?

// usualRead: übliches Lesetempo am Stück in MB/s. Bewusst weit gefasst – gewarnt wird nur, wenn es deutlich darunter
// liegt. Sticks und Karten haben keine Obergrenze, die etwas aussagt.
var usualRead = map[string][2]float64{"hdd": {80, 290}, "sshd": {80, 290}, "ssd": {350, 560}, "usb-ssd": {200, 1050},
	"nvme": {1200, 14000}, "flash": {10, 400}}

// benchInfo beschreibt das gemessene Laufwerk; bei Images und simulierten Laufwerken ohne Anschluss.
func benchInfo(path string, d disk.Device) *disk.Info {
	if simEnabled(path) {
		_, inf := openSim(path)
		return inf
	}
	if d.IsFile() {
		return nil
	}
	return disk.FindInfo(path)
}

// assessBench trägt Anschluss und Einschätzung ein. slow: Es ginge schneller, oder etwas stimmt nicht.
func assessBench(d disk.Device, inf *disk.Info, r *diag.BenchResult) (slow bool) {
	if inf == nil || r.Cached {
		return false
	}
	cl, _ := classifyDrive(d, inf)
	link := linkOf(d, inf)
	r.Link = link.Name
	r.Assessment, slow = judgeSpeed(cl, link, r.SeqReadMB)
	return slow
}

// linkOf: wie das Laufwerk angebunden ist. Windows verrät das bei SATA nur über das Laufwerk selbst.
func linkOf(d disk.Device, inf *disk.Info) disk.Link {
	link := disk.LinkOf(inf)
	if link.Kind == "" && (inf.Transport == "sata" || inf.Transport == "ata") {
		if id := identifyDrive(d, inf.Path); id != nil {
			link = disk.SATAIdentifyLink(id.Raw)
		}
	}
	return link
}

// identifyDrive fragt IDENTIFY DEVICE ab. Windows lässt das nur über einen Zugriff mit Schreibrecht zu; geschrieben
// wird nichts, und bei eingeschränkten Rechten bleibt er verwehrt. nil: unbekannt, dann wird nichts behauptet.
func identifyDrive(d disk.Device, path string) *ata.Identify {
	id, err := ata.IdentifyATA(d)
	if err != nil && runtime.GOOS == "windows" {
		if w, openErr := disk.Open(path, disk.OpenOptions{Write: true}); openErr == nil {
			defer w.Close()
			id, err = ata.IdentifyATA(w)
		}
	}
	if err != nil {
		return nil
	}
	return id
}

// judgeSpeed vergleicht das gemessene Lesetempo mit dem Anschluss und dem, was für die Laufwerksart üblich ist.
// Leer: Dazu lässt sich nichts sagen.
func judgeSpeed(cl driveKind, link disk.Link, mbs float64) (text string, slow bool) {
	usual, known := usualRead[cl.ID]
	full := link.MBs > 0 && mbs >= 0.7*link.MBs // der Anschluss ist ausgelastet
	switch {
	case full && link.Kind == "usb" && link.Best != "":
		return ui.Tf("Der USB-Anschluss bremst: Er schafft nur rund %.0f MB/s, das Laufwerk kann USB 3. Stecke es an einen schnelleren Anschluss (oft blau oder mit „SS“ beschriftet), ohne altes Kabel oder alten USB-Verteiler dazwischen.", link.MBs), true
	case full && link.OldUSB2:
		return ui.T("Normal: Dieses Laufwerk oder sein Gehäuse kann nur USB 2, schneller geht es damit nicht."), false
	case full && link.Kind == "sata" && link.MBs < 500 && cl.ID == "ssd":
		return ui.Tf("Der Anschluss bremst: Er läuft mit %s, eine SATA-SSD schafft an einem Anschluss mit 6 Gbit/s rund 550 MB/s.", link.Name), true
	case full && link.Kind == "pcie" && link.Best != "":
		return ui.Tf("Der Steckplatz bremst: Er läuft mit %s, das Laufwerk kann %s.", link.Name, link.Best), true
	case !known:
		return "", false
	case mbs >= usual[0] && cl.ID == "flash":
		return ui.T("Das Tempo ist normal für einen USB-Stick oder eine Speicherkarte."), false
	case mbs >= usual[0]:
		return ui.Tf("Das Tempo ist normal für diese Laufwerksart: %s", ui.T(cl.Name)), false
	case full:
		return ui.Tf("Der Anschluss ist ausgelastet (%s), mehr geht hier nicht.", link.Name), false
	case cl.ID == "flash":
		return ui.T("Sehr langsam für einen USB-Stick oder eine Speicherkarte. Mögliche Gründe: Anschluss, Defekt oder eine Fälschung."), true
	}
	return ui.Tf("Langsamer als üblich: %s lesen meist %.0f bis %.0f MB/s. Mögliche Gründe: Anschluss oder Kabel, Hitze, viel Betrieb nebenbei oder ein Defekt.", ui.T(cl.Name), usual[0], usual[1]), true
}

func printAssessment(r *diag.BenchResult, slow bool) {
	if r.Link != "" {
		ui.Printf("  %-26s %s\n", ui.T("Anschluss"), r.Link)
	}
	switch {
	case r.Assessment == "":
	case slow:
		ui.Warn("%s", r.Assessment)
	default:
		ui.OK("%s", r.Assessment)
	}
}
