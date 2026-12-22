package app

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readDiagZip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

// Das Paket enthält die erwarteten Dateien, und Geheimnisse aus der Umgebung landen nicht darin.
func TestDiagnosisContentAndSecrets(t *testing.T) {
	const secret = "Sup3rGeheim-xyz"
	for _, k := range []string{"FPT_KEY", "FPT_REPORT", "FPT_GUI_TOKEN", "FPT_FLEET_AUTH", "FPT_PIN"} {
		t.Setenv(k, secret)
	}
	t.Setenv("FPT_LANG", "de")
	var buf bytes.Buffer
	if err := writeDiagnosis(&buf); err != nil {
		t.Fatal(err)
	}
	files := readDiagZip(t, buf.Bytes())
	need := []string{"zusammenfassung.txt", "system.txt", "netzwerk.txt", "laufwerke.txt", "umgebung.txt"}
	if runtime.GOOS == "linux" {
		need = append(need, "hardware.txt", "kernel.txt")
	}
	for _, n := range need {
		if _, ok := files[n]; !ok {
			t.Errorf("%s fehlt im Paket (%v)", n, files)
		}
	}
	for n, c := range files {
		if strings.Contains(c, secret) {
			t.Errorf("Geheimnis steht in %s", n)
		}
	}
	if !strings.Contains(files["umgebung.txt"], "FPT_LANG=de") || !strings.Contains(files["umgebung.txt"], "FPT_KEY=(15 Zeichen, verborgen)") {
		t.Errorf("umgebung.txt: %q", files["umgebung.txt"])
	}
	if !strings.Contains(files["zusammenfassung.txt"], "fpt-Version:") || !strings.Contains(files["zusammenfassung.txt"], "Netzwerk:") {
		t.Errorf("Zusammenfassung unvollständig: %q", files["zusammenfassung.txt"])
	}
}

// Melde-Schlüssel der Zentrale und Ähnliches aus den Startparametern werden verborgen.
func TestMaskCmdline(t *testing.T) {
	in := "BOOT_IMAGE=/vmlinuz quiet fpt.report=https://srv/r?k=abc123 fpt_token=XYZ lang=de fpt.key=99 passwd=hunter2"
	got := maskCmdline(in)
	for _, bad := range []string{"abc123", "XYZ", "=99", "hunter2"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q nicht verborgen: %s", bad, got)
		}
	}
	for _, keep := range []string{"BOOT_IMAGE=/vmlinuz", "quiet", "lang=de", "fpt.report=(", "passwd=(7 Zeichen, verborgen)"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q fehlt: %s", keep, got)
		}
	}
}

// Nachgebautes /sys: WLAN-Karte ohne Treiber, Ethernet mit Treiber, USB-Gerät mit und ohne Treiber.
func TestDiagHardware(t *testing.T) {
	skipOnWindows(t, "/sys-Pfade enthalten Doppelpunkte")
	root := t.TempDir()
	old := sysRoot
	sysRoot = root
	defer func() { sysRoot = old }()
	mk := func(p, c string) {
		full := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		full := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.MkdirAll(filepath.Join(root, "drivers/r8169"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "drivers/ipheth"), 0o755)
	mk("bus/pci/devices/0000:03:00.0/class", "0x020000")
	mk("bus/pci/devices/0000:03:00.0/vendor", "0x10ec")
	mk("bus/pci/devices/0000:03:00.0/device", "0x8168")
	link(filepath.Join(root, "drivers/r8169"), "bus/pci/devices/0000:03:00.0/driver")
	mk("bus/pci/devices/0000:04:00.0/class", "0x028000")
	mk("bus/pci/devices/0000:04:00.0/vendor", "0x14c3")
	mk("bus/pci/devices/0000:04:00.0/device", "0x0717")
	mk("bus/usb/devices/1-2/idVendor", "05ac")
	mk("bus/usb/devices/1-2/idProduct", "12a8")
	mk("bus/usb/devices/1-2/manufacturer", "Apple Inc.")
	mk("bus/usb/devices/1-2/product", "iPhone")
	mk("bus/usb/devices/1-2:1.2/bInterfaceClass", "ff")
	link(filepath.Join(root, "drivers/ipheth"), "bus/usb/devices/1-2:1.2/driver")
	mk("bus/usb/devices/1-3/idVendor", "0bda")
	mk("bus/usb/devices/1-3/idProduct", "b812")
	mk("bus/usb/devices/usb1/idVendor", "1d6b") // Root-Hub: nicht aufführen

	h := diagHardware()
	for _, re := range []string{
		`0000:03:00\.0\s+020000 Ethernet\s+10ec:8168\s+r8169`,
		`0000:04:00\.0\s+028000 WLAN\s+14c3:0717\s+KEIN TREIBER`,
		`1-2\s+05ac:12a8\s+ipheth\s+Apple Inc\. iPhone`,
		`1-3\s+0bda:b812\s+KEIN TREIBER`,
	} {
		if !regexp.MustCompile(re).MatchString(h) {
			t.Errorf("erwartet %q in\n%s", re, h)
		}
	}
	if strings.Contains(h, "1d6b") {
		t.Errorf("Root-Hub aufgeführt:\n%s", h)
	}
}

// Ziel: Ordner → Name automatisch; Datei → genau diese; Name enthält Rechner und Zeit.
func TestSaveDiagnosisTargets(t *testing.T) {
	dir := t.TempDir()
	p, err := saveDiagnosis(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p) != dir || !regexp.MustCompile(`^fpt-diagnose-[A-Za-z0-9._-]+-\d{8}-\d{6}\.zip$`).MatchString(filepath.Base(p)) {
		t.Errorf("Pfad %q", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if files := readDiagZip(t, data); files["zusammenfassung.txt"] == "" {
		t.Error("leeres Paket")
	}
	f := filepath.Join(dir, "eigen.zip")
	if p, err := saveDiagnosis(f, false); err != nil || p != f {
		t.Fatalf("%q %v", p, err)
	}
	if n := diagName(time.Date(2026, 12, 13, 9, 5, 7, 0, time.UTC)); !strings.HasSuffix(n, "-20261213-090507.zip") {
		t.Errorf("Name %q", n)
	}
}
