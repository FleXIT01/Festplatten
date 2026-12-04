package app

import (
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// trimRisk meldet, ob eine Quelle eine interne SSD/NVMe ist. Dort gibt das Betriebssystem gelöschte
// Blöcke per TRIM frei, und der Controller liefert für sie meist nur noch Nullen. Image-Dateien und
// USB-Sticks/Karten (TRIM kommt über USB selten an) gelten nicht als gefährdet.
func trimRisk(path string) (*disk.Info, bool) {
	var inf *disk.Info
	switch {
	case simEnabled(path):
		_, inf = openSim(path)
	case disk.IsDeviceTarget(path):
		inf = disk.InfoFor(path)
	default:
		return nil, false
	}
	m := inf.MediaType()
	return inf, m == "SSD" || m == "NVMe-SSD"
}

// warnTrim weist vor der Suche nach gelöschten Dateien auf TRIM hin.
func warnTrim(path string) bool {
	inf, risk := trimRisk(path)
	if !risk {
		return false
	}
	ui.Warn("%s ist eine %s: Nach dem Löschen gibt das Betriebssystem die Blöcke per TRIM frei, die SSD liefert dort meist nur noch Nullen – gelöschte Dateien sind dann nicht mehr rettbar. Laufwerk nicht weiter benutzen; Chancen bieten vor allem Papierkorb, Schattenkopien/Snapshots und Sicherungen.", path, inf.MediaType())
	return true
}

// zeroShareHint: Nach dem Carving auf einer SSD – ist der Großteil der Fläche genullt, war TRIM am Werk.
func zeroShareHint(zero, scanned int64) {
	if scanned <= 0 || zero*2 < scanned {
		return
	}
	ui.Warn("%d %% der durchsuchten Fläche enthält nur Nullen – typisch für TRIM: Gelöschtes ist dort nicht mehr vorhanden, auch nicht mit anderen Programmen.", zero*100/scanned)
}
