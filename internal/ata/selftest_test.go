package ata

import "testing"

// Ergebnisse nach der NVMe-Spezifikation: 5 bis 7 sind Fehler, kein Abbruch.
func TestSelfTestStates(t *testing.T) {
	for st := 0; st < 15; st++ {
		s := finishedState(nvmeSelfTestResult(st), st == 0)
		aborted := st >= 1 && st <= 4 || st == 8 || st == 9
		if s.Passed != (st == 0) || s.Aborted != aborted || s.Result == "" {
			t.Errorf("NVMe %d: %+v", st, s)
		}
		s = finishedState(SelfTestResultName(byte(st)), st == 0)
		if s.Passed != (st == 0) || s.Aborted != (st == 1 || st == 2) {
			t.Errorf("ATA %d: %+v", st, s)
		}
	}
}
