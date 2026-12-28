package app

import (
	"fmt"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Selbsttest des Laufwerks: starten, auf Wunsch zusehen und das Ergebnis nennen.

// selfTestPoll: So oft fragt fpt nach dem Fortschritt.
var selfTestPoll = 3 * time.Second

// selfTestStart: So lange darf es dauern, bis das Laufwerk den Test als laufend meldet.
const selfTestStart = 6

func smartTest(d disk.Device, kind string, wait bool) error {
	ctrl, err := ata.NVMeIdentifyController(d)
	nvme := err == nil
	if kind == "" {
		return watchSelfTest(d, nvme, false)
	}
	if err := startSelfTest(d, ctrl, kind); err != nil {
		return err
	}
	switch {
	case kind == "abort":
		ui.OK("Laufender Selbsttest abgebrochen.")
	case wait:
		return watchSelfTest(d, nvme, true)
	default:
		ui.OK("Selbsttest gestartet, das Laufwerk bleibt nutzbar. Zusehen und Ergebnis: fpt smart %s --wait", d.Path())
	}
	return nil
}

// startSelfTest startet einen Selbsttest oder bricht ihn ab. ctrl ist nil bei ATA.
func startSelfTest(d disk.Device, ctrl *ata.NVMeController, kind string) error {
	if ctrl != nil {
		code := map[string]int{"short": 1, "kurz": 1, "long": 2, "lang": 2, "abort": 0xF}[kind]
		switch {
		case !ctrl.SelfTest:
			return fmt.Errorf("Controller unterstützt keine Selbsttests")
		case code == 0:
			return fmt.Errorf("unbekannter Test %q", kind)
		}
		return ata.NVMeSelfTest(d, code)
	}
	sub := map[string]byte{"short": 1, "kurz": 1, "long": 2, "lang": 2, "conveyance": 3, "abort": 127}[kind]
	if sub == 0 {
		return fmt.Errorf("unbekannter Test %q", kind)
	}
	return ata.SMARTSelfTest(d, sub)
}

// watchSelfTest wartet, bis der Selbsttest fertig ist. started: Er wurde gerade gestartet – dann zählt ein Ergebnis
// erst, wenn das Laufwerk ihn einmal als laufend gemeldet hat; sonst wäre es vielleicht das vom letzten Mal.
func watchSelfTest(d disk.Device, nvme, started bool) error {
	poll := selfTestPoll
	if disk.SimulatedFd(d.Fd()) && poll > 50*time.Millisecond {
		poll = 50 * time.Millisecond
	}
	var p *ui.Progress
	defer func() {
		if p != nil {
			p.Finish()
		}
	}()
	seen, fails := false, 0
	for i := 0; ; i++ {
		st, err := ata.ReadSelfTest(d, nvme)
		switch {
		case err != nil:
			if fails++; fails == 5 {
				return fmt.Errorf("Stand des Selbsttests nicht lesbar: %v", err)
			}
		case st != nil && st.Running:
			fails = 0
			if !seen {
				seen = true
				ui.Info("Der Test läuft im Laufwerk. Abbrechen beendet nur das Zusehen, nicht den Test.")
				p = ui.NewPercent("Selbsttest")
			}
			p.Set(int64(st.Percent) * 100)
		case seen && st != nil:
			p.Finish()
			p = nil
			return selfTestVerdict(st)
		case !started:
			ui.Info("Es läuft kein Selbsttest.")
			if st == nil || !nvme && !ata.SelfTestLogged(d) {
				return nil // noch nie einer: Dann stünde hier fälschlich „bestanden“
			}
			ui.Info("Ergebnis des letzten Selbsttests:")
			return selfTestVerdict(st)
		case i >= selfTestStart:
			return fmt.Errorf("Das Laufwerk meldet keinen laufenden Selbsttest – Ergebnis unklar. Später nachsehen mit: fpt smart %s --log", d.Path())
		}
		for t := time.Duration(0); t < poll; t += 50 * time.Millisecond {
			if stopped() {
				ui.Info("Der Selbsttest läuft im Laufwerk weiter. Wieder zusehen: fpt smart %s --wait", d.Path())
				return fmt.Errorf("abgebrochen")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func selfTestVerdict(st *ata.SelfTestState) error {
	switch {
	case st.Passed:
		ui.OK("Selbsttest bestanden: Das Laufwerk hat bei sich keinen Fehler gefunden.")
		return nil
	case st.Aborted:
		return fmt.Errorf("Selbsttest ohne Ergebnis: %s. Bitte noch einmal starten", ui.T(st.Result))
	}
	ui.Header("Ergebnis des Selbsttests")
	return fmt.Errorf("Selbsttest NICHT bestanden: %s. Wichtige Daten gleich sichern und das Laufwerk ersetzen", ui.T(st.Result))
}
