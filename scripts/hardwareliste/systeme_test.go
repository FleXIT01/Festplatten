package main

import (
	"bytes"
	"os"
	"regexp"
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
	form := map[string]string{"NAME": " Mint 22 ", "RECHNER": "Lenovo T14", "ERGEBNIS": "System: startet wieder", "VERSION": "v2.18.0", "ISSUE": "#51",
		"PROZESSOR": "Intel/AMD (64 Bit)", "START": "UEFI", "GERAET": "echtes Gerät", "SCHADEN": "Kernel | gelöscht", "VERSCHLUESSELUNG": "LUKS", "LAUFWERK": "–", "AKTION": "eintragen"}
	env := func(k string) string { return form[k] }
	step := func(data []byte, want int) ([]byte, []entry) {
		t.Helper()
		out, l, err := change(data, env)
		if err != nil || len(l) != want {
			t.Fatal(l, err)
		}
		return out, l
	}
	data, _ := step([]byte("[]"), 1)
	form["ERGEBNIS"] = "System: startet nicht" // derselbe Rechner noch einmal: ersetzt
	data, _ = step(data, 1)
	form["GERAET"] = virtual // anderes Gerät: eigene Zeile
	data, _ = step(data, 2)

	form["AKTION"], form["GERAET"], form["RECHNER"] = "löschen", "–", ""
	if _, _, err := change(data, env); err == nil || !strings.Contains(err.Error(), "mehrmals") {
		t.Errorf("mehrdeutiges Löschen: %v", err)
	}
	form["GERAET"] = virtual
	data, _ = step(data, 1)
	if _, _, err := change(data, env); err == nil {
		t.Error("nicht vorhandener Eintrag gelöscht")
	}

	form = map[string]string{"NAME": "WD Blue", "ERGEBNIS": "Laufwerk: Löschung bestanden", "GROESSE": "1 TB", "LAUFWERK": "Festplatte (SATA)", "VERFAHREN": "ATA Secure Erase", "NOTIZ": "Dell T40"}
	data, _ = step(data, 2)
	l, err := manual(data)
	if err != nil || len(l) != 2 {
		t.Fatal("geschriebene Datei nicht lesbar:", err)
	}
	var b bytes.Buffer
	render(&b, nil, l)
	for _, want := range []string{"1 Berichte", "| WD Blue<br><sub>Dell T40</sub> | 1 TB | Festplatte (SATA) | ✅ bestanden / passed<br>ATA Secure Erase |",
		"| Mint 22<br><sub>Kernel \\| gelöscht · LUKS</sub> | Lenovo T14 · Intel/AMD (64 Bit) · UEFI | " + resDead + " | 2.18.0 | [#51]"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("fehlt %q:\n%s", want, b.String())
		}
	}
	for k, v := range map[string]string{"NAME": "", "ERGEBNIS": "startet wieder", "ISSUE": "abc"} {
		old := form[k]
		form[k] = v
		if _, _, err := change([]byte("[]"), env); err == nil {
			t.Errorf("%s=%q angenommen", k, v)
		}
		form[k] = old
	}
	if _, err := manual(eintraege); err != nil {
		t.Error(err)
	}
}

// Jede Auswahl im Formular muss das Programm auch annehmen.
func TestFormularErgebnisse(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/hardware.yml")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range regexp.MustCompile(`- '((?:System|Laufwerk): [^']+)'`).FindAllStringSubmatch(string(b), -1) {
		n++
		if _, err := formEntry(func(k string) string { return map[string]string{"NAME": "x", "ERGEBNIS": m[1]}[k] }); err != nil {
			t.Error(err)
		}
	}
	if want := len(entryResults["system"]) + len(entryResults["laufwerk"]); n != want {
		t.Errorf("%d Ergebnisse im Formular, %d im Programm", n, want)
	}
}

// Die Kurzfassung aus dem QR-Code des Live-Systems. Dieselben Titel erzeugt TestSysQuickLink in internal/app.
func TestKurzfassung(t *testing.T) {
	ticked := "- [x] startet wieder / boots again\n- [ ] startet nicht / does not boot\n"
	for title, want := range map[string]string{
		"Systemreparatur: Ubuntu 24.04 / Raspberry Pi 4 Model B (fpt 2.18.0 arm64 UEFI linux repaired)": "| Ubuntu 24.04 | Raspberry Pi 4 Model B · arm64 · UEFI | " + resBoots + " | 2.18.0 | [#7]",
		"System repair: Void / - (fpt 2.18.0 amd64 - linux repaired virtual)":                           "| Void | amd64 · virtuell / virtual | " + resBoots + " | 2.18.0 | [#7]",
		"Systemreparatur: X / Y (fpt 2.18.0 amd64 - linux erfunden)":                                    "Noch keine Berichte",
		"Systemreparatur: ": "Noch keine Berichte",
	} {
		var b bytes.Buffer
		renderSystems(&b, []issue{{Number: 7, Title: title, Body: ticked}}, nil)
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q: erwartet %q:\n%s", title, want, b.String())
		}
	}
}
