package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/sysrepair"
)

// Was die Oberfläche über eine Untersuchung oder Reparatur wissen muss. Aus dem Text der Ausgabe lässt sich das nicht
// sicher lesen (sieben Sprachen), deshalb schreibt fpt im Auftrag der Oberfläche eigene Zeilen.
const sysRepairPrefix = "\x1eFPT-SYSREPAIR "

type sysRepairReport struct {
	Kind   string   `json:"kind,omitempty"` // linux, windows, choice (eines von mehreren); leer: Fehler des Auftrags
	Name   string   `json:"name,omitempty"`
	Part   int      `json:"part,omitempty"`  // bei choice: Nummer der Partition für --part
	State  string   `json:"state,omitempty"` // fine, faults, stuck (nicht ersetzbar), repaired, partly, undone
	Faults []string `json:"faults,omitempty"`
	Stuck  []string `json:"stuck,omitempty"` // beschädigt, aber fpt kann es nicht ersetzen
	Sick   bool     `json:"sick,omitempty"`  // das Laufwerk selbst zeigt Zeichen eines Defekts
	Files  bool     `json:"files,omitempty"` // windows: Systemdateien oder Registry zerstört, dafür gibt es den Reparatur-Stick
	Error  string   `json:"error,omitempty"` // Grund aus sysRepairCode
}

// winSystemFiles sagt, ob bei einem Windows Systemdateien oder die Registry zerstört sind. Die ersetzt fpt von Linux aus
// nicht, das macht der Windows-Reparatur-Stick (anders als bei einer fehlenden EFI-Partition).
func winSystemFiles(systems []sysrepair.WinRoot, uefi bool) bool {
	for _, s := range systems {
		if len(s.KernelFaults(uefi)) > 0 {
			return true
		}
	}
	return false
}

// sysRepairSeen hört mit, wenn das Textmenü wissen muss, was gefunden wurde.
var sysRepairSeen func(sysRepairReport)

func reportSysRepair(r sysRepairReport) {
	sysRunNow.reports = append(sysRunNow.reports, r)
	if sysRepairSeen != nil {
		sysRepairSeen(r)
	}
	if os.Getenv("FPT_GUI") == "" {
		return
	}
	data, _ := json.Marshal(r)
	fmt.Printf("%s%s\n", sysRepairPrefix, data)
}

// codedError gibt einem Fehler einen Grund, den die Oberfläche versteht. Der Text bleibt, wie er ist.
type codedError struct {
	code string
	error
}

func (e codedError) Unwrap() error { return e.error }

func coded(code string, err error) error { return codedError{code, err} }

// errSysAborted: Der Besitzer hat Nein gesagt.
var errSysAborted = errors.New("abgebrochen")

// sysErrorCode ist der Grund eines Fehlers für Oberfläche und Bericht; leer: keiner der bekannten.
func sysErrorCode(err error) string {
	var c codedError
	switch {
	case errors.Is(err, pkgrepo.ErrOffline):
		return "offline"
	case errors.As(err, &c):
		return c.code
	}
	return ""
}
