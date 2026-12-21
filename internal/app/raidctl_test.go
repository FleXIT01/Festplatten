package app

import (
	"strings"
	"testing"
)

// Logisches Laufwerk hinter einem Hardware-RAID-Controller: fpt erkennt es, löscht nur
// überschreibend mit voller Prüfung, nennt die Grenzen und erklärt den JBOD/HBA-Weg.
func TestWipePlanRAIDVolume(t *testing.T) {
	out := mustOK(t, "wipe", "sim:ata:raid1:perc", "--plan")
	for _, want := range []string{"Logisches Laufwerk eines RAID-Controllers", "Broadcom/LSI MegaRAID", "Hot Spare",
		"storcli64 /c0 set jbod=on", "perccli64", "smartctl -a -d megaraid,N"} {
		if !strings.Contains(out, want) {
			t.Errorf("fehlt %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Firmware-Löschung „") {
		t.Errorf("Firmware-Löschung bei RAID-Volume geplant:\n%s", out)
	}
	info := mustOK(t, "info", "sim:ata:raid1:perc")
	if !strings.Contains(info, "RAID-Controller") || !strings.Contains(info, "logisches Laufwerk") {
		t.Errorf("info ohne RAID-Hinweis:\n%s", info)
	}
}
