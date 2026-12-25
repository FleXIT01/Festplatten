package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// simContent liest Anfang, Mitte und Ende eines simulierten Laufwerks (zum Vergleich vorher/nachher).
func simContent(t *testing.T, dev string) []byte {
	t.Helper()
	d, inf := openSim(dev)
	var out []byte
	for _, off := range []int64{0, inf.Size / 2, inf.Size - 1<<20} {
		b := make([]byte, 1<<20)
		if _, err := d.ReadAt(b, off); err != nil {
			t.Fatal(err)
		}
		out = append(out, b...)
	}
	return out
}

// swapSim tauscht das Laufwerk hinter einem simulierten Pfad gegen eines mit anderer Seriennummer – wie
// ein umgesteckter Wechselrahmen, nachdem die Oberfläche das alte Laufwerk angezeigt und bestätigt hat.
func swapSim(t *testing.T, dev, serial string) {
	t.Helper()
	simMu.Lock()
	defer simMu.Unlock()
	simDrives[dev].Serial = serial
}

// Bestätigt wurde SIM0000001 – unter demselben Pfad steckt inzwischen ein anderes Laufwerk.
// Löschen und Hardware-Löschung müssen vor dem ersten Schreibzugriff abbrechen und nichts verändern.
func TestDestructiveRefusesSwappedDrive(t *testing.T) {
	releaseSimsAfter(t)
	for _, c := range []struct {
		name string
		dev  string
		args []string
	}{
		{"wipe", "sim:ata:swapw", []string{"wipe", "sim:ata:swapw", "--method", "zero", "--cert-dir", ""}},
		{"wipe-quick", "sim:ata:swapq", []string{"wipe", "sim:ata:swapq", "--quick"}},
		{"sanitize", "sim:nvme:swaps", []string{"sanitize", "sim:nvme:swaps", "--cert-dir", ""}},
		{"clean", "sim:ata:swapc", []string{"clean", "sim:ata:swapc", "--cert-dir", ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(expectEnv, "")
			_, inf := openSim(c.dev)
			before := simContent(t, c.dev)
			swapSim(t, c.dev, "WD-ANDERES123")
			code, out := runFpt(t, append([]string{"--expect", fmt.Sprintf("%s=SIM0000001:%d", c.dev, inf.Size)}, c.args...)...)
			if code == 0 {
				t.Fatalf("getauschtes Laufwerk wurde bearbeitet:\n%s", out)
			}
			if !strings.Contains(out, "anderes Laufwerk als bestätigt") || !strings.Contains(out, "WD-ANDERES123") {
				t.Errorf("Meldung nennt den Tausch nicht:\n%s", out)
			}
			if !bytes.Equal(before, simContent(t, c.dev)) {
				t.Fatal("auf das falsche Laufwerk wurde geschrieben")
			}
		})
	}
}

// Passt die Identität, läuft die Löschung wie gewohnt (kein Fehlalarm).
func TestDestructiveAcceptsSameDrive(t *testing.T) {
	releaseSimsAfter(t)
	t.Setenv(expectEnv, "")
	dev := "sim:ata:samew"
	_, inf := openSim(dev)
	before := simContent(t, dev)
	code, out := runFpt(t, "--expect", fmt.Sprintf("%s=SIM0000001:%d", dev, inf.Size), "wipe", dev, "--method", "zero", "--cert-dir", "")
	if code != 0 {
		t.Fatalf("Löschung des bestätigten Laufwerks abgelehnt:\n%s", out)
	}
	if bytes.Equal(before, simContent(t, dev)) {
		t.Fatal("Löschung hat nichts geschrieben")
	}
	// Eine Erwartung für ein anderes Ziel betrifft dieses nicht.
	t.Setenv(expectEnv, "sim:ata:anderes=XYZ:1")
	if code, out := runFpt(t, "wipe", dev, "--quick"); code != 0 {
		t.Fatalf("Erwartung für fremden Pfad blockiert:\n%s", out)
	}
}

// Zwischen Anzeige und Schreiben getauscht – auch ohne Oberfläche: Seriennummer und Größe aus der Anzeige.
func TestEnsureSameDriveAgainstShownInfo(t *testing.T) {
	releaseSimsAfter(t)
	t.Setenv("FPT_SIM", "1")
	t.Setenv(expectEnv, "")
	dev := "sim:ata:shown"
	d, shown := openSim(dev)
	if err := ensureSameDrive(dev, d, shown); err != nil {
		t.Fatalf("gleiches Laufwerk abgelehnt: %v", err)
	}
	swapSim(t, dev, "ZZ999")
	if err := ensureSameDrive(dev, d, shown); !errors.Is(err, ErrOtherDrive) {
		t.Fatalf("Tausch nicht erkannt: %v", err)
	}
	swapSim(t, dev, "")
	resized := *shown
	resized.Serial = "SIM0000001"
	resized.Size = shown.Size * 2
	if err := ensureSameDrive(dev, d, &resized); err == nil || !strings.Contains(err.Error(), "Größe") {
		t.Fatalf("andere Größe nicht erkannt: %v", err)
	}
	// Image-Dateien werden nicht verglichen.
	f := randomFile(t, "img.bin", 4096)
	if err := ensureSameDrive(f, nil, &disk.Info{Serial: "X", Size: 1}); err != nil {
		t.Fatalf("Image-Datei geprüft: %v", err)
	}
}

func TestParseExpect(t *testing.T) {
	for _, c := range []struct {
		in     string
		path   string
		serial string
		size   int64
		inst   string
		bad    bool
	}{
		{in: "/dev/sdb=WD-123:500107862016", path: "/dev/sdb", serial: "WD-123", size: 500107862016},
		{in: `\\.\PhysicalDrive2=S4EV:NE0:1000204886016`, path: `\\.\PhysicalDrive2`, serial: "S4EV:NE0", size: 1000204886016},
		{in: "/dev/sdc=:16008609792", path: "/dev/sdc", serial: "", size: 16008609792},
		{in: "/dev/sdc=:16008609792@s42", path: "/dev/sdc", serial: "", size: 16008609792, inst: "s42"},
		{in: "/dev/sdb", bad: true},
		{in: "/dev/sdb=WD:groß", bad: true},
		{in: "=WD:1", bad: true},
	} {
		p, id, err := parseExpect(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("%q: ungültig, aber angenommen", c.in)
			}
			continue
		}
		if err != nil || p != c.path || id.Serial != c.serial || id.Size != c.size || id.Instance != c.inst {
			t.Errorf("%q → %q %+v %v", c.in, p, id, err)
		}
	}
	if !sameSerial(" WD-123 ", "wd-123") || sameSerial("WD-123", "WD-124") {
		t.Error("Seriennummern-Vergleich")
	}
	if code, out := runFpt(t, "--expect", "kaputt", "wipe", "sim:ata:x"); code == 0 || !strings.Contains(out, "PFAD=SERIENNUMMER:GRÖSSE") {
		t.Errorf("ungültiges --expect angenommen: %d\n%s", code, out)
	}
}

// Die Oberfläche darf die bestätigte Identität an den Auftrag geben.
func TestJobEnvAllowsExpect(t *testing.T) {
	out, err := jobEnvVars(map[string]string{expectEnv: "/dev/sdb=WD:1"})
	if err != nil || len(out) != 1 || out[0] != expectEnv+"=/dev/sdb=WD:1" {
		t.Fatalf("%v %v", out, err)
	}
}

// Baugleiche Sticks ohne (oder mit derselben) Seriennummer unterscheidet nur die Kennung des Ansteckens.
func TestBaugleicherStickErkannt(t *testing.T) {
	for _, serial := range []string{"", "0123456789ABCDEF"} {
		a := disk.Info{Path: "/dev/sdb", Serial: serial, Size: 16008609792, Instance: "s20"}
		_, want, err := parseExpect(expectArg(a))
		if err != nil {
			t.Fatal(err)
		}
		if diff := want.differs(idOf(&a)); diff != "" {
			t.Errorf("%q: dasselbe Laufwerk abgelehnt: %s", serial, diff)
		}
		a.Instance = "s23"
		if want.differs(idOf(&a)) == "" {
			t.Errorf("%q: getauschter Stick nicht erkannt", serial)
		}
	}
}

// Nach dem Umstecken heißt das Laufwerk anders: Der Fortsetzungsstand kommt mit, ein fremder bleibt liegen.
func TestWipeStateFolgtDemLaufwerk(t *testing.T) {
	dir := t.TempDir()
	alt := wipeStateFile(dir, "WD-1", "sdb")
	if err := os.WriteFile(alt, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f := wipeStateFile(dir, "WD-12", "sdc"); fileExists(f) {
		t.Error("Stand eines fremden Laufwerks übernommen")
	}
	if f := wipeStateFile(dir, "", "sdc"); fileExists(f) {
		t.Error("ohne Seriennummer übernommen")
	}
	if f := wipeStateFile(dir, "WD-1", "sdc"); !fileExists(f) || fileExists(alt) {
		t.Error("Stand nach dem Umstecken nicht gefunden")
	}
}
