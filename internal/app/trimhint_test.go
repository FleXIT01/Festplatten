package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// Suche nach Gelöschtem auf einer SSD: vorher Hinweis auf TRIM; ist die Fläche großteils genullt,
// nennt fpt den Anteil. Festplatten und Image-Dateien bekommen keinen Hinweis.
func TestTrimWarningOnSSD(t *testing.T) {
	releaseSimsAfter(t)
	out := mustOK(t, "carve", "sim:nvme:trim1", filepath.Join(t.TempDir(), "o"), "--dry-run")
	if !strings.Contains(out, "TRIM") || !strings.Contains(out, "NVMe-SSD") {
		t.Fatalf("kein TRIM-Hinweis bei NVMe:\n%s", out)
	}
	if strings.Contains(out, "nur Nullen") {
		t.Fatalf("Zufallsdaten als genullt gemeldet:\n%s", out)
	}
	// Genullte SSD (wie nach TRIM): Anteil wird genannt.
	d, inf := openSim("sim:nvme:trim2")
	if _, err := d.WriteAt(make([]byte, inf.Size), 0); err != nil {
		t.Fatal(err)
	}
	out = mustOK(t, "carve", "sim:nvme:trim2", filepath.Join(t.TempDir(), "o"), "--dry-run")
	if !strings.Contains(out, "100 % der durchsuchten Fläche enthält nur Nullen") {
		t.Fatalf("genullte SSD ohne Hinweis:\n%s", out)
	}
	for _, src := range []string{"sim:ata:hdd:trim3", randomFile(t, "bild.img", 1<<20)} {
		if out := mustOK(t, "carve", src, filepath.Join(t.TempDir(), "o"), "--dry-run"); strings.Contains(out, "TRIM") {
			t.Fatalf("%s: TRIM-Hinweis ohne SSD:\n%s", src, out)
		}
	}
	if code, out := runFpt(t, "undelete", "sim:ata:trim4"); !strings.Contains(out, "TRIM") {
		t.Fatalf("undelete auf SSD ohne Hinweis (Exit %d):\n%s", code, out)
	}
}
