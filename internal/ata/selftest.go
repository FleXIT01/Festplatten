package ata

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// SelfTestState ist der Stand des Selbsttests im Laufwerk: läuft noch, oder das Ergebnis des letzten.
type SelfTestState struct {
	Running bool   `json:"running"`
	Percent int    `json:"percent"` // erledigt, nur solange er läuft
	Passed  bool   `json:"passed"`
	Aborted bool   `json:"aborted"` // kein Ergebnis: abgebrochen oder unterbrochen
	Result  string `json:"result,omitempty"`
}

// ataSelfTestResults: Ergebnisse nach ATA (oberes Halbbyte des Status).
var ataSelfTestResults = map[byte]string{0: "ohne Fehler", 1: "abgebrochen (Host)", 2: "unterbrochen (Reset)", 3: "fataler Fehler", 4: "Fehler (unbekannt)",
	5: "Fehler (elektrisch)", 6: "Fehler (Servo/Suche)", 7: "Fehler (Lesen)", 8: "Fehler (Handhabung)", 15: "läuft"}

// SelfTestResultName benennt das Ergebnis eines ATA-Selbsttests.
func SelfTestResultName(st byte) string {
	if n, ok := ataSelfTestResults[st]; ok {
		return n
	}
	return fmt.Sprintf("unbekannt (%d)", st)
}

// nvmeSelfTestResults: Ergebnisse nach der NVMe-Spezifikation (Device Self-test Result, Bits 3:0).
var nvmeSelfTestResults = []string{"ohne Fehler", "abgebrochen (Befehl)", "abgebrochen (Reset)", "abgebrochen (Namespace)", "abgebrochen (Formatierung)",
	"fataler Fehler", "Fehler (unbekanntes Segment)", "Fehler (Segment)", "abgebrochen (unbekannt)", "abgebrochen (Sanitize)"}

func nvmeSelfTestResult(st int) string {
	if st < len(nvmeSelfTestResults) {
		return nvmeSelfTestResults[st]
	}
	return fmt.Sprintf("unbekannt (%d)", st)
}

func finishedState(result string, ok bool) *SelfTestState {
	return &SelfTestState{Passed: ok, Result: result, Aborted: strings.HasPrefix(result, "abgebrochen") || strings.HasPrefix(result, "unterbrochen")}
}

// ReadSelfTest fragt das Laufwerk nach seinem Selbsttest. nil ohne Fehler: Es ist noch keiner verzeichnet (NVMe).
func ReadSelfTest(d disk.Device, nvme bool) (*SelfTestState, error) {
	if nvme {
		cur, done, res, err := NVMeSelfTestLog(d)
		switch {
		case err != nil:
			return nil, err
		case cur != 0:
			return &SelfTestState{Running: true, Percent: done}, nil
		case len(res) == 0:
			return nil, nil
		}
		return finishedState(res[0].Result, res[0].Status == 0), nil
	}
	b, err := SMARTReadData(d)
	if err != nil {
		return nil, err
	}
	// Byte 363: oben das Ergebnis (15 = läuft), unten der Rest in Zehnteln
	st, rest := b[363]>>4, int(b[363]&0xF)
	if st == 15 {
		if rest > 10 {
			rest = 10
		}
		return &SelfTestState{Running: true, Percent: 100 - rest*10}, nil
	}
	return finishedState(SelfTestResultName(st), st == 0), nil
}

// SelfTestLogged: Im ATA-Protokoll steht mindestens ein Selbsttest.
func SelfTestLogged(d disk.Device) bool {
	b, err := SMARTReadLog(d, 0x06, 1)
	return err == nil && b[508] != 0
}
