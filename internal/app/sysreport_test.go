package app

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// Der Bericht nennt Systempfade, aber nichts über den Besitzer, und passt durch die GitHub-Anmeldung.
func TestSysReport(t *testing.T) {
	run := sysRun{reports: []sysRepairReport{
		{Kind: "linux", Name: "Ubuntu 24.04", State: "faults", Faults: []string{"/boot/vmlinuz-6.8 fehlt", "„/home/felix/Geheim.txt“ beschädigt", "UUID 1b4e28ba-2fa1-11d2-883f-0016d3cca427"}},
		{Kind: "linux", Name: "Ubuntu 24.04", State: "repaired"}}}
	for i := 0; i < 200; i++ {
		run.done = append(run.done, "linux-image: 1 Dateien ersetzt, "+strings.Repeat("lang ", 20))
	}
	rep := newSysReport("apply", run, nil, 125*time.Second)
	if rep == nil || len(rep.Systems) != 1 || rep.Systems[0].State != "repaired" || len(rep.Systems[0].Faults) != 3 {
		t.Fatalf("%+v", rep)
	}
	for _, lang := range []string{"de", "en", "fr"} {
		old := ui.Lang
		ui.Lang = lang
		title, body, link := sysIssue(rep)
		ui.Lang = old
		for _, bad := range []string{"felix", "Geheim", "1b4e28ba"} {
			if strings.Contains(body, bad) {
				t.Errorf("[%s] %q steht im Bericht:\n%s", lang, bad, body)
			}
		}
		for _, want := range []string{"/boot/vmlinuz-6.8", sysBootsYes, sysBootsNo, sysIssueMarker, "2:05"} {
			if !strings.Contains(body, want) {
				t.Errorf("[%s] %q fehlt:\n%s", lang, want, body)
			}
		}
		if len(loginURL(link)) > hwLoginMax || !strings.Contains(title, "Ubuntu 24.04") {
			t.Errorf("[%s] Adresse %d Zeichen, Titel %q", lang, len(loginURL(link)), title)
		}
		if u, err := url.Parse(link); err != nil || u.Query().Get("body") != body {
			t.Errorf("[%s] Text kommt nicht unverändert an: %v", lang, err)
		}
	}
}

func TestSysReportWann(t *testing.T) {
	one := func(state string) sysRun {
		return sysRun{reports: []sysRepairReport{{Kind: "linux", Name: "X", State: state}}}
	}
	for _, c := range []struct {
		name, action string
		run          sysRun
		err          error
		want         bool
	}{
		{"nur Fehler gefunden", "scan", one("faults"), nil, false},
		{"nichts gefunden", "scan", one("fine"), nil, true},
		{"repariert", "apply", one("repaired"), nil, true},
		{"gescheitert", "apply", one("faults"), errors.New("kaputt"), true},
		{"nicht unterstützt", "scan", one(""), errors.New("schreibgeschützter Kern"), true},
		{"abgelehnt", "apply", one("faults"), errSysAborted, false},
		{"ohne Internet", "apply", one("faults"), pkgrepo.ErrOffline, false},
		{"kein System", "scan", sysRun{}, errors.New("nichts"), false},
	} {
		if got := newSysReport(c.action, c.run, c.err, 0) != nil; got != c.want {
			t.Errorf("%s: Bericht %v, erwartet %v", c.name, got, c.want)
		}
	}
}

func TestSysSubmitDatei(t *testing.T) {
	dir := t.TempDir()
	rep := newSysReport("apply", sysRun{reports: []sysRepairReport{{Kind: "windows", Name: "Windows 11", State: "repaired"}}}, nil, 0)
	file, err := saveSysReport(rep, dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if o := mustOK(t, "sysrepair", "--submit", file); !strings.Contains(o, hwLinkPrefix+hwRepo+"/issues/new?") || !strings.Contains(o, "Windows 11") {
		t.Fatalf("keine Einreichadresse:\n%s", o)
	}
	if code, _ := runFpt(t, "sysrepair", "--submit", dir+"/gibtsnicht.json"); code == 0 {
		t.Fatal("fehlende Datei nicht gemeldet")
	}
}

// Im Live-System gibt es keinen Browser: Der QR-Code muss das Ergebnis schon enthalten. Dieselben Titel liest
// TestKurzfassung in scripts/hardwareliste.
func TestSysQuickLink(t *testing.T) {
	long := strings.Repeat("Übergroßer Name ", 8)
	for _, c := range []struct {
		lang string
		rep  sysReport
		want string
	}{
		{"de", sysReport{Version: "2.18.0", Arch: "arm64", Boot: "UEFI", Machine: "Raspberry Pi 4 Model B", Systems: []sysReportEntry{{Kind: "linux", Name: "Ubuntu 24.04", State: "repaired"}}},
			"Systemreparatur: Ubuntu 24.04 / Raspberry Pi 4 Model B (fpt 2.18.0 arm64 UEFI linux repaired)"},
		{"en", sysReport{Version: "2.18.0", Arch: "amd64", Virtual: true, Systems: []sysReportEntry{{Kind: "linux", Name: "Void", State: "repaired"}}},
			"System repair: Void / - (fpt 2.18.0 amd64 - linux repaired virtual)"},
		{"de", sysReport{Version: "2.18.0", Arch: "amd64", Boot: "BIOS", Machine: long, Virtual: true, Systems: []sysReportEntry{{Kind: "windows", Name: long, State: "undone"}}}, ""},
	} {
		old := ui.Lang
		ui.Lang = c.lang
		link := sysQuickLink(&c.rep)
		ui.Lang = old
		if _, err := qr.Encode(link); err != nil {
			t.Errorf("%d Zeichen: %v", len(link), err)
		}
		u, err := url.Parse(link)
		if err != nil || u.Query().Get("template") != "reparatur-protokoll.md" {
			t.Fatal(link, err)
		}
		if got := u.Query().Get("title"); c.want != "" && got != c.want {
			t.Errorf("Titel %q, erwartet %q", got, c.want)
		}
	}
}
