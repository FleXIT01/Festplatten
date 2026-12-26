package app

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func TestShortSerial(t *testing.T) {
	for in, want := range map[string]string{"S4EWNX0R123456": "S4E…56", "ABC": "…", "": "", " WD-WCC4E1234567 ": "WD-…67"} {
		if got := shortSerial(in); got != want {
			t.Errorf("shortSerial(%q) = %q, erwartet %q", in, got, want)
		}
	}
}

// Der Bericht enthält nie die vollständige Seriennummer, passt in eine GitHub-Adresse und trägt den
// maschinenlesbaren Teil für docs/HARDWARE.md.
func TestHWIssue(t *testing.T) {
	rep := &hwReport{Tool: "fpt", Version: "2.9.0", System: "linux/amd64", Model: "Samsung SSD 870 EVO 1TB", Serial: "S6PTNM0T123456X",
		Firmware: "SVT02B6Q", Protocol: "ATA", Size: 1000204886016, Destructive: true, Bridge: "USB ASMedia"}
	for i := 0; i < 40; i++ { // viele lange Schritte: die Adresse muss trotzdem passen
		rep.Steps = append(rep.Steps, hwStep{Name: "Schritt mit langem Namen", Status: "OK", Detail: strings.Repeat("Einzelheit S6PTNM0T123456X | <b>x</b> ", 20)})
	}
	title, body, link := hwIssue(rep)
	if n := len(loginURL(link)); n > hwLoginMax {
		t.Fatalf("Adresse überlebt die Anmeldung bei GitHub nicht: %d", n)
	}
	u, err := url.Parse(link)
	if err != nil || u.Host != "github.com" || u.Path != "/FleXIT01/Festplatten/issues/new" {
		t.Fatalf("falsche Adresse: %s", link)
	}
	if u.Query().Get("body") != body || u.Query().Get("title") != title || u.Query().Get("template") != "hardware-protokoll.md" {
		t.Fatal("Adresse enthält Titel/Text/Vorlage nicht")
	}
	if u.Query().Has("labels") {
		t.Fatal("labels ergibt für Fremde 404")
	}
	if strings.Contains(body, "S6PTNM0T123456X") || strings.Contains(title, "S6PTNM0T123456X") {
		t.Fatal("vollständige Seriennummer im Bericht")
	}
	if strings.Contains(body, "<b>") {
		t.Fatal("HTML nicht entschärft")
	}
	i := strings.Index(body, "```json\n")
	j := strings.LastIndex(body, "\n```")
	var s hwSummary
	if i < 0 || j < i || json.Unmarshal([]byte(body[i+8:j]), &s) != nil || s.Format != hwIssueMarker || s.Serial != "S6P…6X" || len(s.Steps) != 40 {
		t.Fatalf("maschinenlesbarer Teil fehlt oder falsch: %+v", s)
	}
}

func TestRaidControllerHint(t *testing.T) {
	for _, m := range []string{"PERC H730P Mini", "LOGICAL VOLUME", "MR9361-8i", "ServeRAID M5015"} {
		if raidControllerHint(m, "") == "" {
			t.Errorf("%q nicht als RAID-Controller erkannt", m)
		}
	}
	for _, m := range []string{"Samsung SSD 870 EVO 1TB", "WDC WD40EFRX-68N32N0", "VMware Virtual disk", "QEMU HARDDISK"} {
		if h := raidControllerHint(m, "ATA"); h != "" {
			t.Errorf("%q fälschlich als RAID-Controller erkannt", m)
		}
	}
}

// Gegenprobe: die Test-Fotos sind vor der Löschung auffindbar, danach nicht mehr.
func TestGegenprobeTestdateien(t *testing.T) {
	m := &memDisk{b: make([]byte, 16<<20)}
	offs, err := plantTestFiles(m, 16)
	if err != nil || len(offs) != 16 {
		t.Fatal(err)
	}
	if n, err := findPlanted(m, offs); err != nil || n != 16 {
		t.Fatalf("vor der Löschung %d von 16 gefunden (%v)", n, err)
	}
	for i := range m.b {
		m.b[i] = 0
	}
	if n, err := findPlanted(m, offs); err != nil || n != 0 {
		t.Fatalf("nach der Löschung noch %d gefunden (%v)", n, err)
	}
}

// Einreichen aus einem gespeicherten Protokoll (wie der Knopf in der Oberfläche).
func TestHWSubmitAusDatei(t *testing.T) {
	out := t.TempDir()
	mustOK(t, "hwtest", "sim:ata:hw3", "--destructive", "--out", out)
	o := mustOK(t, "hwtest", "submit", "--out", out)
	if !strings.Contains(o, hwLinkPrefix+hwRepo+"/issues/new?") || !strings.Contains(o, "Submit new issue") {
		t.Fatalf("keine Einreichadresse:\n%s", o)
	}
	files, _ := filepath.Glob(filepath.Join(out, "*.txt"))
	if len(files) != 1 {
		t.Fatal("kein Textprotokoll")
	}
	if code, o := runFpt(t, "hwtest", "submit", filepath.Join(out, "gibtsnicht.json")); code == 0 {
		t.Fatalf("fehlende Datei nicht gemeldet:\n%s", o)
	}
	if code, _ := runFpt(t, "hwtest", "submit", "--out", t.TempDir()); code == 0 {
		t.Fatal("leerer Ordner nicht gemeldet")
	}
	_ = os.Remove(files[0])
}

// Ein voller Bericht mit allen Löschverfahren passt durch die Anmeldung, und die Gegenprobe bleibt erhalten.
func TestHWIssueGegenprobeBleibt(t *testing.T) {
	rep := &hwReport{Tool: "fpt", Version: "2.11.0", System: "windows/amd64", Model: "BEISPIEL NVME 1TB", Firmware: "AB12", Protocol: "NVMe", Size: 1e12, Destructive: true}
	for i := 0; i < 9; i++ {
		rep.Steps = append(rep.Steps, hwStep{Name: "Direktes Lesen (ohne Betriebssystem-Treiberpfad)", Status: "OK", Detail: strings.Repeat("Größe geprüft, ", 12)})
	}
	for _, m := range []string{"nvme-sanitize-crypto", "nvme-sanitize-block", "nvme-sanitize-overwrite", "nvme-format-crypto", "nvme-format-erase"} {
		rep.Steps = append(rep.Steps, hwStep{Name: "Hardware-Löschung " + m, Status: "OK", Detail: "in 12 s; 64 Stichproben alle verändert; Gegenprobe: 0 von 16 Testdateien auffindbar"})
	}
	_, body, link := hwIssue(rep)
	if n := len(loginURL(link)); n > hwLoginMax {
		t.Fatalf("zu lang: %d", n)
	}
	i, j := strings.Index(body, "```json\n"), strings.LastIndex(body, "\n```")
	var s hwSummary
	if i < 0 || j < i || json.Unmarshal([]byte(body[i+8:j]), &s) != nil {
		t.Fatal("maschinenlesbarer Teil fehlt")
	}
	n := 0
	for _, st := range s.Steps {
		if strings.Contains(st.Detail, "Gegenprobe: 0 von 16") {
			n++
		}
	}
	if n != 5 {
		t.Fatalf("Gegenprobe in %d von 5 Verfahren erhalten", n)
	}
}

// Läuft fpt nicht auf Deutsch, ist der lesbare Teil englisch. Der maschinenlesbare Teil bleibt gleich,
// sonst fehlt der Bericht in docs/HARDWARE.md.
func TestHWIssueEnglisch(t *testing.T) {
	alt := ui.Lang
	defer ui.SetLang(alt)
	rep := &hwReport{Tool: "fpt", Version: "2.14.1", System: "windows/amd64", Model: "EXAMPLE SSD", Firmware: "1", Protocol: "ATA", Size: 1e12, Bridge: "usb", Destructive: true,
		Steps: []hwStep{{Name: "Identifikation", Status: "OK", Detail: "ATA: EXAMPLE SSD, FW 1, 1953125 Sektoren à 512 Byte"},
			{Name: "Hardware-Löschverfahren", Status: "WARNUNG", Detail: "kein Verfahren nutzbar (Laufwerk meldet keine Löschbefehle)"},
			{Name: "HPA / DCO", Status: "NICHT UNTERSTÜTZT", Detail: "nur bei ATA"},
			{Name: "SMART / Health", Status: "OK", Detail: "GUT, 37 °C, 1473 Betriebsstunden"},
			{Name: "HPA setzen und wieder entfernen", Status: "ÜBERSPRUNGEN", Detail: "HPA ist bereits aktiv – nichts verändert"},
			{Name: "Hardware-Löschung ata-secure-erase", Status: "OK", Detail: "in 2m 5s; 320 Stichproben alle verändert; Gegenprobe: 0 von 16 Testdateien auffindbar"},
			{Name: "Hardware-Löschung ata-sanitize-block", Status: "FEHLER", Detail: "Gegenprobe: 3 von 16 Testdateien nach der Löschung noch auffindbar – Löschung unwirksam"}}}
	teile := func(lang string) (title, text, machine string) {
		ui.SetLang(lang)
		title, body, _ := hwIssue(rep)
		i := strings.Index(body, "```json")
		return title, body[:i], body[i:]
	}
	_, deutsch, maschine := teile("de")
	for _, lang := range []string{"en", "fr", "pl"} {
		title, text, m := teile(lang)
		if m != maschine {
			t.Errorf("%s: maschinenlesbarer Teil weicht ab:\n%s", lang, m)
		}
		if title != "Hardware check: EXAMPLE SSD" || !strings.Contains(text, "counter-check: 0 of 16 test files found") || !strings.Contains(text, "| FAILED |") {
			t.Errorf("%s: Bericht nicht englisch: %s\n%s", lang, title, text)
		}
		if strings.ContainsAny(text, "äöüÄÖÜß") || strings.Contains(text, "Laufwerk") || strings.Contains(text, "Sektoren") || strings.Contains(text, "GUT,") {
			t.Errorf("%s: deutscher Text im Bericht:\n%s", lang, text)
		}
	}
	if !strings.Contains(deutsch, "| FEHLER |") || !strings.Contains(deutsch, "Gegenprobe: 0 von 16") {
		t.Errorf("deutscher Bericht verändert:\n%s", deutsch)
	}
}

// Lange Angaben werden erst übersetzt und dann gekürzt – umgekehrt bliebe der Rest im englischen Bericht deutsch.
func TestHWIssueUebersetztVorDemKuerzen(t *testing.T) {
	defer ui.SetLang(ui.Lang)
	ui.SetLang("en")
	ataErr := &ata.ATAError{Status: 0x51, Err: 0x04}
	rep := &hwReport{Tool: "fpt", Version: "2.14.1", Model: "X", Serial: "ABCDEFGH1234", Steps: []hwStep{
		{Name: "TCG Opal", Status: "NICHT UNTERSTÜTZT", Detail: "Laufwerk unterstützt keine TCG-Sicherheitsbefehle (kein Opal/SED) – PIO: " + ataErr.Error()},
		{Name: "SMART / Health", Status: "OK", Detail: smartLine(&smart.Report{Health: "UNBEKANNT", TemperatureC: -1})},
	}}
	_, body, _ := hwIssue(rep)
	table := body[:strings.Index(body, "```json")]
	for _, bad := range []string{"unterstützt", "abgewiesen", "Laufwerk", "-1", "Betriebsstunden"} {
		if strings.Contains(table, bad) {
			t.Errorf("%q in der englischen Tabelle:\n%s", bad, table)
		}
	}
	if !strings.Contains(body[len(table):], "Laufwerk unterstützt keine") {
		t.Error("maschinenlesbarer Teil muss deutsch bleiben")
	}
}
