package fsx

import (
	"testing"
	"time"
)

// FAT-Zeiten sind Ortszeit ohne Zeitzone: Ein Foto von 14:15 muss in Wien als 14:15 erscheinen, nicht als
// 15:15 (Fehler, wenn man sie als UTC liest und dann in Ortszeit anzeigt).
func TestFATTimeIsLocalWallClock(t *testing.T) {
	old := time.Local
	t.Cleanup(func() { time.Local = old })
	for _, zone := range []*time.Location{time.FixedZone("MEZ", 3600), time.FixedZone("MESZ", 7200), time.FixedZone("EST", -5*3600), time.UTC} {
		time.Local = zone
		// 23.12.2008 14:15:30 im FAT-Format
		d := uint16((2008-1980)<<9 | 12<<5 | 23)
		tm := uint16(14<<11 | 15<<5 | 30/2)
		got := fatTime(d, tm).Local().Format("02.01.2006 15:04:05")
		if got != "23.12.2008 14:15:30" {
			t.Errorf("Zone %s: angezeigt %s, auf der Karte stand 23.12.2008 14:15:30", zone, got)
		}
	}
}
