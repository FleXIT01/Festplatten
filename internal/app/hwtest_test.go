package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Ein krankes Laufwerk besteht die Hardware-Prüfung nicht.
func TestHWTestHealth(t *testing.T) {
	s := ata.NewSimDrive("nvme", 8<<20)
	s.NVMeCritical = 0x04
	s.Start()
	defer s.Close()
	if st, det, _ := (&hwTest{d: s}).smart(); st != "FEHLER" || !strings.Contains(det, "SCHLECHT") {
		t.Errorf("krank: %s %s", st, det)
	}
	for health, want := range map[string]string{"GUT": "OK", "VORSICHT": "WARNUNG", "SCHLECHT": "FEHLER"} {
		if got := healthStatus(health); got != want {
			t.Errorf("%s: %s", health, got)
		}
	}
}

// Lässt sich das Geschriebene nicht speichern, ist der Schreibtest nicht bestanden.
func TestHWTestSyncError(t *testing.T) {
	m := testutil.NewMemDisk(8 << 20)
	m.SyncErr = errors.New("kaputt")
	if _, err := fillRandom(m, 4); err == nil || !strings.Contains(err.Error(), "kaputt") {
		t.Fatalf("Speicherfehler verschluckt: %v", err)
	}
}

// Gesperrte Verfahren („frozen“) werden genannt statt als „nicht unterstützt“ zu gelten – und es wird nichts
// auf das Laufwerk geschrieben, wenn ohnehin abgelehnt wird. Tippfehler fallen sofort auf.
func TestHWTestBlockedAndUnknownMethod(t *testing.T) {
	s := ata.NewSimDrive("ata", 8<<20)
	s.Frozen = true
	s.SanCrypto, s.SanBlock, s.SanOverwrite = false, false, false
	s.Start()
	defer s.Close()
	c, err := sanitize.Detect(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"auto", "ata-secure-erase"} {
		run, blocked := selectMethods(c, method, false)
		if len(run) != 0 || len(blocked) == 0 || blocked[0].Blocked == "" {
			t.Errorf("%s: %v %v", method, run, blocked)
		}
	}
	before, after := make([]byte, s.Size()), make([]byte, s.Size())
	if _, err := s.ReadAt(before, 0); err != nil {
		t.Fatal(err)
	}
	if r := sanitize.RunVerified(s, c, "ata-secure-erase", "", 1); r.Success || r.Error == "" {
		t.Fatalf("%+v", r)
	}
	if _, err := s.ReadAt(after, 0); err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("abgelehntes Verfahren hat trotzdem auf das Laufwerk geschrieben")
	}
	for _, o := range c.Options {
		if o.ID != "trim" && sanitize.CheckMethod(o.ID) != nil {
			t.Errorf("Verfahren %s fehlt in der Namensliste", o.ID)
		}
	}
	if sanitize.CheckMethod("nvme-sanitise-block") == nil {
		t.Error("Tippfehler angenommen")
	}
	if err := cmdHWTest([]string{"/dev/gibtsnicht", "--method", "nvme-sanitise-block"}); err == nil || !strings.Contains(err.Error(), "nvme-sanitise-block") {
		t.Errorf("Tippfehler: %v", err)
	}
}
