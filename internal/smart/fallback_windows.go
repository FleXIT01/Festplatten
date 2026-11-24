//go:build windows

package smart

import (
	"encoding/binary"

	"github.com/flexit01/festplatten/internal/disk"
)

// fallback nutzt IOCTL_STORAGE_PREDICT_FAILURE (funktioniert auch über
// Treiber, die kein ATA-Pass-Through erlauben).
func fallback(d disk.Device, r *Report) (*Report, error) {
	out := make([]byte, 4+512)
	if _, err := disk.IOCTL(d.Fd(), 0x002D1100, nil, out); err != nil {
		return nil, err
	}
	r.Protocol = "ATA (Windows-Predict-Failure)"
	pass := binary.LittleEndian.Uint32(out) == 0
	r.SmartPassed = boolp(pass)
	r.Attrs = ParseATA(out[4:], nil)
	r.Note = "eingeschränkt: keine Schwellwerte verfügbar"
	r.HealthPct = -1
	// Bewertung ohne Identify-Daten
	evalATAMinimal(r)
	return r, nil
}
