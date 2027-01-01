package main

import (
	"bytes"
	"strings"
	"testing"
)

const sysBody = "**Rechner:** egal\n\n- [ ] startet wieder / boots again\n- [ ] startet nicht / does not boot\n\n```json\n" +
	`{"format":"fpt-reparatur-v1","version":"2.18.0","arch":"arm64","machine":"Raspberry Pi 4 | <b>","boot":"UEFI","action":"apply","systems":[{"kind":"linux","name":"Ubuntu 24.04","state":"repaired"}]}` + "\n```\n"

// Das Kästchen, das nach dem Neustart angetippt wird, entscheidet über das Ergebnis.
func TestReparierteSysteme(t *testing.T) {
	yes := strings.Replace(sysBody, "[ ] startet wieder", "[x] startet wieder", 1)
	no := strings.Replace(sysBody, "[ ] startet nicht", "[X] startet nicht", 1)
	both := strings.Replace(yes, "[ ] startet nicht", "[x] startet nicht", 1)
	for body, want := range map[string]string{sysBody: resRepair, yes: resBoots, no: resDead, both: resRepair} {
		var b bytes.Buffer
		renderSystems(&b, []issue{{Number: 50, Body: body}}, nil)
		if !strings.Contains(b.String(), "| Ubuntu 24.04 | Raspberry Pi 4 \\| &lt;b&gt; · arm64 · UEFI | "+want+" | 2.18.0 | [#50]") {
			t.Errorf("erwartet %q:\n%s", want, b.String())
		}
	}
}

func TestEintragen(t *testing.T) {
	form := map[string]string{"ART": "system", "NAME": " Mint 22 ", "RECHNER": "Lenovo T14", "ERGEBNIS": "startet wieder", "VERSION": "v2.18.0", "ISSUE": "#51"}
	env := func(k string) string { return form[k] }
	data, l, err := addEntry([]byte("[]"), env)
	if err != nil || len(l) != 1 {
		t.Fatal(l, err)
	}
	form["ERGEBNIS"] = "startet nicht" // derselbe Rechner noch einmal: ersetzt
	if data, l, err = addEntry(data, env); err != nil || len(l) != 1 {
		t.Fatal(l, err)
	}
	form["ART"], form["NAME"], form["ERGEBNIS"], form["GROESSE"], form["ISSUE"] = "laufwerk", "WD Blue", "Löschung bestanden", "1 TB", ""
	if data, l, err = addEntry(data, env); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	if l, err = manual(data); err != nil || len(l) != 2 {
		t.Fatal("geschriebene Datei nicht lesbar:", err)
	}
	var b bytes.Buffer
	render(&b, nil, l)
	for _, want := range []string{"1 Berichte", "| WD Blue | 1 TB | Lenovo T14 | ✅ bestanden", "| Mint 22 | Lenovo T14 | " + resDead + " | 2.18.0 | [#51]"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("fehlt %q:\n%s", want, b.String())
		}
	}
	for k, v := range map[string]string{"NAME": "", "ERGEBNIS": "startet wieder", "ISSUE": "abc", "ART": "x"} {
		old := form[k]
		form[k] = v
		if _, _, err := addEntry([]byte("[]"), env); err == nil {
			t.Errorf("%s=%q angenommen", k, v)
		}
		form[k] = old
	}
	if _, err := manual(eintraege); err != nil {
		t.Error(err)
	}
}
