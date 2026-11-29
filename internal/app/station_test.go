package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Löschstation: vorhandene Laufwerke bleiben, ein neu angeschlossenes wird gelöscht (mit Zertifikat
// und Etikett), ein vor Ablauf der Wartezeit wieder entferntes bleibt unberührt.
func TestStation(t *testing.T) {
	t.Setenv("FPT_TEST_MAIN", "1")
	t.Setenv("FPT_SIM", "1")
	old, oldDisks := stationExe, stationDisks
	defer func() { stationExe, stationDisks = old, oldDisks }()
	stationExe = os.Executable
	var calls int32
	existing := disk.Info{Path: "sim:ata:vorhanden", Serial: "ALT", Size: 64 << 20, Model: "Alt"}
	quick := disk.Info{Path: "sim:ata:kurz", Serial: "KURZ", Size: 64 << 20, Model: "Kurz"}
	neu := disk.Info{Path: "sim:ata:station1", Serial: "SIM-ST1", Size: 64 << 20, Model: "FPT Simulated ata"}
	stationDisks = func() ([]disk.Info, error) {
		n := atomic.AddInt32(&calls, 1)
		switch {
		case n == 1:
			return []disk.Info{existing}, nil
		case n <= 3: // kurz angesteckt und wieder entfernt
			return []disk.Info{existing, quick}, nil
		default:
			return []disk.Info{existing, neu}, nil
		}
	}
	dir := t.TempDir()
	if code, out := runFpt(t, "station", "--cert-dir", dir, "--method", "zero"); code == 0 || !strings.Contains(out, "--confirm-station") {
		t.Fatalf("ohne Bestätigung gestartet:\n%s", out)
	}
	atomic.StoreInt32(&calls, 0)
	out := mustOK(t, "station", "--confirm-station", "--cert-dir", dir, "--method", "zero", "--settle", "1", "--interval", "200ms", "--count", "1")
	for _, want := range []string{"sim:ata:kurz entfernt – nicht gelöscht", "sim:ata:station1 erkannt", "Löschen beginnt", "1 Laufwerk(e) gelöscht"} {
		if !strings.Contains(out, want) {
			t.Errorf("fehlt %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sim:ata:vorhanden erkannt") {
		t.Error("vorhandenes Laufwerk angefasst")
	}
	certs, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	labels, _ := filepath.Glob(filepath.Join(dir, "fpt-etikett-*.html"))
	if len(certs) != 1 || len(labels) != 1 {
		t.Fatalf("%d Zertifikate, %d Etiketten", len(certs), len(labels))
	}
	b, _ := os.ReadFile(certs[0])
	if !strings.Contains(string(b), "ERFOLGREICH") {
		t.Fatal("Zertifikat nicht erfolgreich")
	}
}
