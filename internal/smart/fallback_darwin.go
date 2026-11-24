//go:build darwin

package smart

import (
	"os/exec"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// fallback liest den SMART-Gesamtstatus über diskutil (Teil von macOS).
func fallback(d disk.Device, r *Report) (*Report, error) {
	out, err := exec.Command("diskutil", "info", "-plist", d.Path()).Output()
	if err != nil {
		return nil, err
	}
	v, err := disk.ParsePlist(out)
	if err != nil {
		return nil, err
	}
	m, _ := v.(map[string]interface{})
	st := disk.PlistString(m, "SMARTStatus")
	r.Protocol = "macOS-SMART-Status"
	r.Model = disk.PlistString(m, "MediaName")
	r.Note = "macOS liefert nur den Gesamtstatus; für Details fpt vom Linux-Live-Stick starten"
	switch strings.ToLower(st) {
	case "verified":
		r.SmartPassed = boolp(true)
		r.Health = "GUT"
	case "failing":
		r.SmartPassed = boolp(false)
		r.Health = "SCHLECHT"
		r.Reasons = append(r.Reasons, "macOS meldet SMART: Failing")
	default:
		r.Note = "SMART-Status: " + st
	}
	return r, nil
}
