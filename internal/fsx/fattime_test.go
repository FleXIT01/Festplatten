package fsx

import (
	"testing"
	"time"
)

// FAT-Zeiten sind Ortszeit ohne Zeitzone: Ein Foto von 14:15 muss in Wien als 14:15 erscheinen, nicht als
// 15:15 (Fehler, wenn man sie als UTC liest und dann in Ortszeit anzeigt). Geprüft je Zeitzone, ohne die
// globale time.Local umzustellen (das wäre ein Datenrennen mit laufenden Timern anderer Tests).
func TestFATTimeIsLocalWallClock(t *testing.T) {
	d := uint16((2008-1980)<<9 | 12<<5 | 23) // 23.12.2008 14:15:30 im FAT-Format
	tm := uint16(14<<11 | 15<<5 | 30/2)
	for _, zone := range []*time.Location{time.FixedZone("MEZ", 3600), time.FixedZone("MESZ", 7200), time.FixedZone("EST", -5*3600), time.UTC} {
		got := fatTimeIn(d, tm, zone).In(zone).Format("02.01.2006 15:04:05")
		if got != "23.12.2008 14:15:30" {
			t.Errorf("Zone %s: angezeigt %s, auf der Karte stand 23.12.2008 14:15:30", zone, got)
		}
	}
	if fatTime(d, tm).Location() != time.Local {
		t.Error("fatTime liest nicht als Ortszeit des Rechners")
	}
}
