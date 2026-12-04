package app

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/cert"
)

// lastCert liest das zuletzt geschriebene Zertifikat (signiert, geprüft) eines Ordners.
func lastCert(t *testing.T, dir string) (*cert.Payload, string) {
	t.Helper()
	js, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(js)
	if len(js) == 0 {
		t.Fatal("kein Zertifikat geschrieben")
	}
	p, _, err := cert.Verify(js[len(js)-1], "")
	if err != nil {
		t.Fatal(err)
	}
	return p, js[len(js)-1]
}

// Jedes Löschzertifikat nennt die Stufe nach NIST SP 800-88 Rev. 2 und das Verfahren nach IEEE 2883 –
// aber nur so weit, wie das ausgeführte Verfahren es trägt.
func TestCertificateCompliance(t *testing.T) {
	for _, c := range []struct {
		name, level, technique, ieee, note string
		args                               []string
	}{
		{name: "nvme-auto", level: "Purge", technique: "Erase (Firmware)", ieee: cert.IEEERef,
			args: []string{"wipe", "sim:nvme:cmp1", "--method", "auto"}},
		{name: "hdd-zero", level: "Clear", technique: "Overwrite", ieee: cert.IEEERef,
			args: []string{"wipe", "sim:ata:hdd:cmp2", "--method", "zero"}},
		{name: "ssd-overwrite", level: "Clear", technique: "Overwrite", ieee: cert.IEEERef, note: "Over-Provisioning",
			args: []string{"wipe", "sim:ata:cmp3", "--method", "zero"}},
		{name: "teillöschung", level: "", technique: "Overwrite", note: "Teillöschung",
			args: []string{"wipe", "sim:nvme:cmp4", "--range", "1M:2M"}},
		{name: "sanitize-block", level: "Purge", technique: "Block Erase", ieee: cert.IEEERef,
			args: []string{"sanitize", "sim:nvme:cmp5", "--method", "nvme-sanitize-block"}},
		{name: "trim", level: "", note: "TRIM",
			args: []string{"sanitize", "sim:nvme:cmp6", "--method", "trim"}},
		{name: "firmware-lügt", level: "", technique: "", ieee: cert.IEEERef, note: "keine Stufe erreicht",
			args: []string{"sanitize", "sim:ata:lie:cmp7"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			code, out := runFpt(t, append(c.args, "--cert-dir", dir)...)
			p, _ := lastCert(t, dir)
			cp := p.Compliance
			if cp == nil {
				t.Fatalf("keine Einstufung im Zertifikat (Exit %d):\n%s", code, out)
			}
			if cp.Level != c.level {
				t.Errorf("Stufe %q, erwartet %q (Ergebnis %s)", cp.Level, c.level, p.Result)
			}
			if !strings.Contains(cp.Technique, c.technique) {
				t.Errorf("Verfahren %q, erwartet …%s…", cp.Technique, c.technique)
			}
			if cp.IEEE != c.ieee {
				t.Errorf("IEEE-Bezug %q, erwartet %q", cp.IEEE, c.ieee)
			}
			if cp.NIST != "NIST SP 800-88 Rev. 2 (09/2025)" {
				t.Errorf("NIST-Bezug %q", cp.NIST)
			}
			if !strings.Contains(cp.Note, c.note) {
				t.Errorf("Hinweis %q, erwartet …%s…", cp.Note, c.note)
			}
			txt := certText(t, dir)
			if !strings.Contains(txt, "Einstufung (NIST SP 800-88 Rev. 2") {
				t.Errorf("Textfassung ohne Einstufung:\n%s", txt)
			}
			if c.ieee != "" && !strings.Contains(txt, "Verfahren nach IEEE 2883-2022") {
				t.Errorf("Textfassung ohne IEEE-2883-Verfahren:\n%s", txt)
			}
		})
	}
}

// Vernichtung: NIST „Destroy“, aber keine IEEE-2883-Einstufung für bloßes Schreddern; mit einem
// Purge-Löschzertifikat wird die vorherige Löschung als Beleg genannt.
func TestDestroyCompliance(t *testing.T) {
	dir := t.TempDir()
	if code, out := runFpt(t, "destroy", "--method", "shred", "--model", "WD Blue", "--serial", "SIM0000001", "--media", "ssd", "--cert-dir", dir); code != 0 {
		t.Fatalf("destroy: %d\n%s", code, out)
	}
	p, _ := lastCert(t, dir)
	if p.Compliance == nil || p.Compliance.Level != "Destroy" || p.Compliance.IEEE != "" || !strings.Contains(p.Compliance.Note, "Destruct") {
		t.Fatalf("Vernichtung ohne Vorlöschung: %+v", p.Compliance)
	}
	wdir := t.TempDir()
	mustOK(t, "wipe", "sim:nvme:cmp8", "--method", "auto", "--cert-dir", wdir)
	_, wcert := lastCert(t, wdir)
	ddir := t.TempDir()
	mustOK(t, "destroy", "--method", "shred", "--model", "NVMe", "--serial", "SIM0000001", "--media", "ssd", "--wipe-cert", wcert, "--cert-dir", ddir)
	p, _ = lastCert(t, ddir)
	if p.Compliance == nil || !strings.Contains(p.Compliance.Note, "Purge-Löschung per Zertifikat belegt") {
		t.Fatalf("Vorlöschung nicht als Beleg genannt: %+v", p.Compliance)
	}
}

func TestLevelOfIsConservative(t *testing.T) {
	for in, want := range map[string]string{
		"Purge": "Purge", "Clear": "Clear", "Clear (bei Festplatten genügt Überschreiben für die Weitergabe)": "Clear",
		"Purge (HDD) / Clear": "", "Clear/Purge (herstellerabhängig)": "", "– (kein Nachweis)": "", "": "",
	} {
		if got := levelOf(in); got != want {
			t.Errorf("levelOf(%q) = %q, erwartet %q", in, got, want)
		}
	}
}
