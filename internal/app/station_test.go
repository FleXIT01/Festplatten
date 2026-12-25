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
	neu := disk.Info{Path: "sim:ata:station1", Serial: "SIM0000001", Size: 64 << 20, Model: "FPT Simulated ata"}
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

// Ausgenommene Geräte (--exclude) und Systemlaufwerke rührt die Löschstation nie an, auch wenn sie erst nach dem
// Start auftauchen. Schlägt eine Löschung fehl, endet die Station mit Fehler.
func TestStationVerschont(t *testing.T) {
	st := &station{settle: 0, exe: "gibt-es-nicht", initial: map[string]bool{"sim:ata:ausgenommen": true}, slots: map[string]*stationSlot{}}
	st.scan([]disk.Info{
		{Path: "sim:ata:ausgenommen", Serial: "A", Size: 1 << 20},
		{Path: "sim:ata:system", Serial: "B", Size: 1 << 20, System: true},
		{Path: "sim:ata:leer", Serial: "C"}, // Kartenleser ohne Karte
	})
	if len(st.slots) != 0 {
		t.Fatalf("%d Laufwerke angefasst, erwartet keines", len(st.slots))
	}
	if err := st.summary(); err != nil {
		t.Fatal(err)
	}
	st.scan([]disk.Info{{Path: "sim:ata:neu", Serial: "D", Size: 1 << 20}})
	st.wg.Wait()
	if s := st.slots["sim:ata:neu|D|"]; s == nil || s.state != "fehler" {
		t.Fatalf("nicht startbarer Löschauftrag nicht als Fehler vermerkt: %+v", s)
	}
	if err := st.summary(); err == nil {
		t.Fatal("fehlgeschlagene Löschung nicht gemeldet")
	}
}

// Über den Befehl: --exclude gilt für ein Gerät, das erst nach dem Start angesteckt wird.
func TestStationExclude(t *testing.T) {
	old := stationDisks
	defer func() { stationDisks = old }()
	var calls int32
	stationDisks = func() ([]disk.Info, error) {
		switch n := atomic.AddInt32(&calls, 1); {
		case n == 1:
			return nil, nil
		case n > 4:
			atomic.StoreInt32(&Stop, 1)
		}
		return []disk.Info{{Path: "sim:ata:tabu", Serial: "T", Size: 64 << 20}}, nil
	}
	defer atomic.StoreInt32(&Stop, 0)
	out := mustOK(t, "station", "--confirm-station", "--cert-dir", t.TempDir(), "--settle", "0", "--interval", "20ms", "--exclude", "sim:ata:tabu")
	if strings.Contains(out, "erkannt") || !strings.Contains(out, "0 Laufwerk(e) gelöscht") {
		t.Fatalf("ausgenommenes Laufwerk angefasst:\n%s", out)
	}
}

// Wackelkontakt: Ein beim Start vorhandenes Laufwerk verschwindet kurz und heißt danach anders. Es darf nie gelöscht
// werden – auch nicht, wenn es keine Seriennummer meldet oder diese erst später kommt.
func TestStationSchuetztNeuAngestecktes(t *testing.T) {
	st := &station{initial: map[string]bool{"/dev/sdb": true, "/dev/sdc": true}, told: map[string]bool{}, slots: map[string]*stationSlot{}, settle: 3600,
		guarded: []disk.Info{{Path: "/dev/sdb", Serial: "WD-1", Model: "Elements", Size: 2000}, {Path: "/dev/sdc", Model: "Flash Disk", Size: 500}}}
	st.scan([]disk.Info{
		{Path: "/dev/sdd", Serial: "WD-1", Model: "Elements", Size: 2000, Instance: "s9"},
		{Path: "/dev/sde", Model: "Elements", Size: 2000, Instance: "s10"}, // Seriennummer noch nicht da
		{Path: "/dev/sdf", Model: "Flash Disk", Size: 500, Instance: "s11"},
		{Path: "/dev/sdg", Serial: "WD-2", Model: "Elements", Size: 2000, Instance: "s12"}, // wirklich neu
	})
	if len(st.slots) != 1 {
		t.Fatalf("%d Laufwerke vorgemerkt, erwartet nur das neue: %v", len(st.slots), st.slots)
	}
	for k := range st.slots {
		if !strings.HasPrefix(k, "/dev/sdg|WD-2") {
			t.Errorf("falsches Laufwerk vorgemerkt: %s", k)
		}
	}
}

// Meldet ein USB-Adapter nach dem Umstecken eine andere Seriennummer, bleibt das vermisste Laufwerk geschützt.
func TestStationSchuetztBeiWechselnderSeriennummer(t *testing.T) {
	g := disk.Info{Path: "/dev/sdb", Serial: "PORT-1", Model: "Elements", Size: 2000, Instance: "s5"}
	d := disk.Info{Path: "/dev/sdc", Serial: "PORT-4", Model: "Elements", Size: 2000, Instance: "s9"}
	st := &station{guarded: []disk.Info{g}}
	if !st.isGuarded(d, []disk.Info{d}) {
		t.Error("vermisstes Laufwerk mit neuer Seriennummer würde gelöscht")
	}
	if st.isGuarded(d, []disk.Info{g, d}) {
		t.Error("baugleiches neues Laufwerk abgelehnt, obwohl das geschützte noch steckt")
	}
}
