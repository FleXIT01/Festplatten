package app

import (
	"fmt"
	"strings"
	"testing"
)

func certSummary(t *testing.T, dir string) (map[string]interface{}, map[string]string) {
	t.Helper()
	c := certs(t, dir)
	if len(c) != 1 {
		t.Fatalf("%d Zertifikate statt 1", len(c))
	}
	pl := c[0]["payload"].(map[string]interface{})
	kv := map[string]string{}
	for _, x := range pl["summary"].([]interface{}) {
		m := x.(map[string]interface{})
		k := m["k"].(string)
		if kv[k] != "" {
			kv[k] += " | "
		}
		kv[k] += fmt.Sprint(m["v"])
	}
	return pl, kv
}

// Löschplan je Laufwerksart: richtige Wahl, ehrliches Zertifikat, Kontrolle der Firmware.
func TestWipeAutoPerDriveType(t *testing.T) {
	cases := []struct {
		dev, class, nist, steps string
		kind                    string
	}{
		{"sim:ata:hdd:wp1", "Festplatte (HDD)", "Clear", "fpt Secure", "disk-wipe"},
		{"sim:ata:wp2", "SSD (SATA)", "Purge", "Firmware-Löschung „ATA Sanitize – Crypto Scramble“", "sanitize"},
		{"sim:nvme:wp3", "NVMe-SSD", "Purge", "NVMe Sanitize – Crypto Erase", "sanitize"},
		{"sim:ata:usb:wp4", "SSD (über USB-Adapter)", "Purge", "Firmware-Löschung", "sanitize"},
		{"sim:ata:sshd:wp5", "Hybridfestplatte (SSHD)", "Purge", "Enhanced Security Erase", "disk-wipe"},
		{"sim:ata:stick:wp6", "USB-Stick / Speicherkarte", "Clear", "NIST SP 800-88 Clear (Zufall) (1 Durchgang) → TRIM", "disk-wipe"},
		{"sim:ata:nohw:wp7", "SSD (SATA)", "Clear", "→ TRIM", "disk-wipe"},
		{"sim:ata:lie:wp8", "SSD (SATA)", "Clear", "Firmware-Löschung fehlgeschlagen →", "disk-wipe"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		out := mustOK(t, "wipe", c.dev, "--cert-dir", dir)
		pl, kv := certSummary(t, dir)
		if kv["Laufwerksart"] != c.class || !strings.HasPrefix(kv["NIST SP 800-88"], c.nist) || !strings.Contains(kv["Vorgehen"], c.steps) || pl["kind"] != c.kind || pl["result"] != "ERFOLGREICH" {
			t.Errorf("%s: %v %v\n%s", c.dev, pl["kind"], kv, out)
		}
		flash := c.class != "Festplatte (HDD)"
		if flash && c.nist == "Clear" && !strings.Contains(kv["Erfasst"], "NEIN") {
			t.Errorf("%s: Zertifikat verschweigt nicht erfasste Reservebereiche: %s", c.dev, kv["Erfasst"])
		}
		if c.nist == "Purge" && (!strings.Contains(kv["Markerkontrolle"], "64 vorher geschriebene") || !strings.Contains(kv["Markerkontrolle"], ", 0 unverändert")) {
			t.Errorf("%s: Markerkontrolle fehlt: %q", c.dev, kv["Markerkontrolle"])
		}
		if strings.Contains(c.dev, "lie") && !strings.Contains(kv["Hardware-Sanitize"], "NICHT gelöscht") {
			t.Errorf("lügende Firmware nicht erkannt: %v", kv)
		}
	}
}

// Mehrfachdurchgänge auf Flash nur mit ausdrücklicher Freigabe; auf Festplatten wie bisher.
func TestWipeFlashPassesGuard(t *testing.T) {
	code, out := runFpt(t, "wipe", "sim:ata:fg1", "--method", "dod-7", "--cert-dir", "")
	if code == 0 || !strings.Contains(out, "--flash-passes") || !strings.Contains(out, "Durchgänge: 7, geschrieben werden") {
		t.Fatalf("Mehrfachdurchgang auf SSD nicht aufgehalten: %s", out)
	}
	mustOK(t, "wipe", "sim:ata:fg2", "--method", "dod-3", "--flash-passes", "--cert-dir", "")
	mustOK(t, "wipe", "sim:ata:hdd:fg3", "--method", "dod-3", "--cert-dir", "")
	if out := mustOK(t, "wipe", "sim:ata:stick:fg4", "--plan"); !strings.Contains(out, "nichts wurde verändert") || !strings.Contains(out, "USB-Stick") {
		t.Fatalf("%s", out)
	}
}
