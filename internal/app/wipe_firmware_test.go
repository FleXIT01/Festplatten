package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Nach einem Stromausfall mitten im Security Erase ist das Laufwerk mit fpts eigenem Kennwort gesperrt.
func TestSanitizeAfterPowerLoss(t *testing.T) {
	dir := t.TempDir()
	const dev = "sim:ata:gesperrt:pl1"
	code, out := runFpt(t, "wipe", dev, "--yes", "--cert-dir", dir)
	if code == 0 || !strings.Contains(out, "mit einem Kennwort gesperrt") {
		t.Fatalf("wipe muss die Sperre erklären (Exit %d):\n%s", code, out)
	}
	for _, m := range []string{"auto", "ata-secure-erase"} {
		d := dev + m
		if code, out = runFpt(t, "sanitize", d, "--method", m, "--yes", "--cert-dir", dir); code != 0 {
			t.Fatalf("%s (Exit %d):\n%s", m, code, out)
		}
	}
	// Ein fremdes Kennwort errät fpt nicht, mit --password geht es.
	const other = "sim:ata:fremdpw:pl2"
	if code, out = runFpt(t, "sanitize", other, "--method", "ata-secure-erase", "--yes", "--cert-dir", dir); code == 0 || !strings.Contains(out, "--password") {
		t.Fatalf("fremdes Kennwort (Exit %d):\n%s", code, out)
	}
	if code, out = runFpt(t, "sanitize", other, "--method", "ata-secure-erase", "--password", "falsch", "--yes", "--cert-dir", dir); code == 0 {
		t.Fatalf("falsches Kennwort angenommen:\n%s", out)
	}
	if code, out = runFpt(t, "sanitize", other, "--method", "ata-secure-erase", "--password", "geheim", "--yes", "--cert-dir", dir); code != 0 {
		t.Fatalf("richtiges Kennwort (Exit %d):\n%s", code, out)
	}
	// Ein eigenes Kennwort steht nirgends im Klartext, auch nicht im Zertifikat.
	pwDir := t.TempDir()
	code, out = runFpt(t, "sanitize", "sim:ata:pl3", "--method", "ata-secure-erase", "--password", "MeinGeheimnis7", "--yes", "--cert-dir", pwDir)
	files, _ := filepath.Glob(filepath.Join(pwDir, "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		out += string(b)
	}
	if code != 0 || len(files) == 0 || strings.Contains(out, "MeinGeheimnis7") {
		t.Fatalf("Kennwort im Klartext (Exit %d, %d Dateien)", code, len(files))
	}
}

// Meldet die Firmware Erfolg und danach ist keine Kontrollstelle lesbar, ist nichts nachgewiesen: fpt überschreibt.
func TestWipeFirmwareUnproven(t *testing.T) {
	dir := t.TempDir()
	code, out := runFpt(t, "wipe", "sim:ata:stumm:un1", "--yes", "--cert-dir", dir)
	c := certText(t, dir)
	if code != 0 || strings.Contains(c, "NIST SP 800-88 Purge") || !strings.Contains(c, "Firmware-Löschung fehlgeschlagen") {
		t.Fatalf("Ersatzweg mit Stufe Clear erwartet (Exit %d):\n%s\n%s", code, out, c)
	}
}

// Das Zertifikat nennt die Stufe des Verfahrens, das wirklich lief.
func TestWipeFirmwareClass(t *testing.T) {
	ssd := driveKind{ID: "ssd", Flash: true}
	for hw, want := range map[string]string{"ata-secure-erase": "Clear", "ata-enhanced-erase": "Purge", "ata-sanitize-block": "Purge",
		"nvme-format-erase": "Clear/Purge (herstellerabhängig)", "nvme-format-crypto": "Purge"} {
		if got := (&wipePlan{Class: ssd, Hardware: hw}).nist(true); got != want {
			t.Errorf("%s: %q statt %q", hw, got, want)
		}
	}
	if got := (&wipePlan{Class: driveKind{ID: "hdd"}, Hardware: "ata-secure-erase"}).nist(true); got != "Purge" {
		t.Errorf("HDD: %q", got)
	}
}
