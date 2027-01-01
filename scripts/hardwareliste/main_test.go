package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func body(s summary) string {
	j, _ := json.Marshal(s)
	return "**Laufwerk:** egal\n\n<details><summary>Maschinenlesbar</summary>\n\n```json\n" + string(j) + "\n```\n</details>\n"
}

func TestHardwareliste(t *testing.T) {
	good := summary{Format: "fpt-hwbericht-v1", Version: "2.9.0", System: "linux/amd64", Protocol: "ATA", Model: "Samsung SSD 870 EVO 1TB",
		Firmware: "SVT02B6Q", Size: 1000204886016, Bridge: "USB ASMedia", Destructive: true,
		Steps: []step{{Name: "Identifikation", Status: "OK"}, {Name: "Hardware-Löschung ata-secure-erase", Status: "OK", Detail: "in 2s; Gegenprobe: 0 von 16 Testdateien auffindbar"}}}
	evil := good
	evil.Model = "Böse | <img src=x onerror=alert(1)> [link](https://evil.example) @someone\n# Überschrift"
	issues := []issue{
		{Number: 7, Body: body(good), Labels: []struct {
			Name string `json:"name"`
		}{{"hardware"}, {"bestätigt"}}},
		{Number: 8, Body: body(evil)},
		{Number: 9, Body: "kein JSON"},
		{Number: 10, Body: body(good), Labels: []struct {
			Name string `json:"name"`
		}{{"ungültig"}}},
	}
	var b bytes.Buffer
	render(&b, issues, nil)
	out := b.String()
	for _, want := range []string{"2 Berichte", "Samsung SSD 870 EVO 1TB", "✅ ata-secure-erase", "✅ bestanden", "[#7](https://github.com/FleXIT01/Festplatten/issues/7) ✔ bestätigt", "1 TB", "ATA · USB ASMedia"} {
		if !strings.Contains(out, want) {
			t.Errorf("fehlt %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"<img", "](https://evil", "\n# Über", "@someone", "#10]"} {
		if strings.Contains(out, bad) {
			t.Errorf("nicht entschärft/gefiltert: %q\n%s", bad, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if strings.HasPrefix(line, "| ") && strings.Count(strings.ReplaceAll(line, "\\|", ""), "|") != 10 {
			t.Errorf("Tabellenzeile zerbrochen: %s", line)
		}
	}
}

// Berichte ohne Label zählen auch (GitHub übernimmt Labels aus der Adresse nur bei Mitarbeitenden),
// dazu die von Hand übernommenen aus der Zeit davor.
func TestFruehereBerichte(t *testing.T) {
	old, err := earlier()
	if err != nil || len(old) != 9 {
		t.Fatalf("frueher.json: %d Berichte, %v", len(old), err)
	}
	var b bytes.Buffer
	render(&b, []issue{{Number: 12, Body: body(summary{Format: "fpt-hwbericht-v1", Model: "Ohne Label", Steps: []step{{Name: "SMART", Status: "OK"}}})}}, nil, old...)
	for _, want := range []string{"10 Berichte", "Ohne Label", "Samsung SSD 870 QVO 4TB", "4 TB", "nur lesend geprüft", "issues/1)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("fehlt %q:\n%s", want, b.String())
		}
	}
}
