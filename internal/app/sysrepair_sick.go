//go:build linux || windows

package app

import (
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

// driveSick sagt, ob das Laufwerk selbst am Ende ist. Dann ist jede Reparatur gefährlich.
func driveSick(path string) bool {
	d, err := openRead(path, false)
	if err != nil {
		return false
	}
	defer d.Close()
	s, err := smart.Read(d)
	if err != nil || s == nil {
		ui.Info("Gesundheitswerte gibt dieses Laufwerk nicht heraus.")
		return false
	}
	if s.Health == "SCHLECHT" {
		ui.Err("Das Laufwerk selbst ist krank (%s). Zuerst die Daten sichern.", ui.T(s.Health))
		return true
	}
	return false
}
