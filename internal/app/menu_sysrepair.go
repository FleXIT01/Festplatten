package app

import (
	"errors"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// „System startet nicht mehr“ im Textmenü (vor allem für den Live-Stick): dieselben Schritte wie in der Oberfläche –
// untersuchen (liest nur), Ergebnis lesen, erst dann fragen. Repariert und zurückgenommen wird mit dem Befehl selbst,
// samt seiner Rückfrage.

// sysRepairCommand ist „fpt sysrepair“, für Tests austauschbar.
var sysRepairCommand = func(args []string) error {
	atomicReset()
	return safeRun(find("sysrepair"), args)
}

func menuSysRepair() {
	if runtime.GOOS != "linux" {
		runSub("sysrepair") // sagt selbst, dass es den Live-Stick braucht
		return
	}
	ui.Println()
	for i, t := range []string{"Untersuchen und reparieren", "Letzte Reparatur zurücknehmen", "Ergebnis auf GitHub melden"} {
		ui.Printf("  %d) %s\n", i+1, ui.T(t))
	}
	ch := strings.TrimSpace(ui.ReadLine(ui.T("\nAuswahl: ")))
	if ch == "3" {
		runSysRepair("--submit")
		ui.ReadLine(ui.Dim(ui.T("\n[Eingabe] weiter ...")))
		return
	}
	if ch != "1" && ch != "2" {
		return
	}
	dev := pickDevice("Welches Laufwerk startet nicht?")
	if dev == "" {
		return
	}
	if ch == "1" {
		menuRepair(dev)
	} else {
		runSysRepair(dev, "--undo")
	}
	ui.ReadLine(ui.Dim(ui.T("\n[Eingabe] weiter ...")))
}

// runSysRepair führt den Befehl aus, zeigt Fehler und sagt, was er dabei gemeldet hat.
func runSysRepair(args ...string) (reports []sysRepairReport) {
	sysRepairSeen = func(r sysRepairReport) { reports = append(reports, r) }
	defer func() { sysRepairSeen = nil }()
	if err := sysRepairCommand(args); err != nil {
		ui.Err("%v", err)
		if errors.Is(err, pkgrepo.ErrOffline) {
			ui.Warn("Das Internet fehlt. Zuerst im Menü Punkt %d „Netzwerk & WLAN“ wählen und verbinden, danach hier noch einmal.",
				menuNumber("Netzwerk & WLAN (Kabel, Adresse, fehlende Treiber · im Live-System mit WLAN verbinden)"))
		}
	}
	return reports
}

// menuNumber ist die Nummer des Menüpunkts mit diesem Text.
func menuNumber(label string) int {
	for i, s := range menuItems {
		if s == label {
			return i + 1
		}
	}
	return 0
}

func anyReport(l []sysRepairReport, is func(sysRepairReport) bool) bool {
	for _, r := range l {
		if is(r) {
			return true
		}
	}
	return false
}

// menuRepair untersucht dev und fragt erst danach, ob repariert werden soll.
func menuRepair(dev string) {
	args := []string{dev}
	reports := runSysRepair(args...)
	if anyReport(reports, func(r sysRepairReport) bool { return r.Kind == "choice" }) {
		n, err := strconv.Atoi(ui.Ask(ui.T("Partition mit dem System (Nummer, leer = zurück)"), ""))
		if err != nil {
			return
		}
		args = append(args, "--part", strconv.Itoa(n))
		reports = runSysRepair(args...)
	}
	if !anyReport(reports, func(r sysRepairReport) bool { return r.State == "faults" }) {
		return
	}
	if anyReport(reports, func(r sysRepairReport) bool { return r.Sick }) {
		ui.Warn("Das Laufwerk selbst zeigt Zeichen eines Defekts. Zuerst die Daten retten (Menüpunkt %d), erst danach reparieren.",
			menuNumber("Defektes Laufwerk retten (Image mit Fehlerumgehung)"))
		return
	}
	if yesNo("Jetzt reparieren?", false) {
		reports = runSysRepair(append(args, "--apply")...)
		done := anyReport(reports, func(r sysRepairReport) bool { return r.State == "repaired" || r.State == "partly" })
		if done && yesNo("Ergebnis jetzt auf GitHub melden?", false) {
			runSysRepair("--submit")
		}
	}
}
