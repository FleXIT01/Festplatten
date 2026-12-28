package sanitize

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
)

func fakeSys(t *testing.T, state, sleep string) string {
	t.Helper()
	sys := t.TempDir()
	for f, v := range map[string]string{"power/state": state, "power/mem_sleep": sleep, "class/rtc/rtc0/wakealarm": "", "power/suspend_stats/last_failed_dev": "sdk\n",
		"power/suspend_stats/last_failed_step": "suspend\n"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(sys, f)), 0o755)
		if err := os.WriteFile(filepath.Join(sys, f), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return sys
}

func TestUnfreezeStandby(t *testing.T) {
	wakeWait = 0
	get := func(sys, f string) string { b, _ := os.ReadFile(filepath.Join(sys, f)); return string(b) }

	sys := fakeSys(t, "freeze mem disk\n", "[s2idle] deep\n")
	if err := unfreeze(sys, 5); err != nil {
		t.Fatal(err)
	}
	if get(sys, "power/state") != "mem" || get(sys, "class/rtc/rtc0/wakealarm") != "+5" || get(sys, "power/mem_sleep") != "s2idle" {
		t.Errorf("state=%q alarm=%q mem_sleep=%q", get(sys, "power/state"), get(sys, "class/rtc/rtc0/wakealarm"), get(sys, "power/mem_sleep"))
	}
	// Kann es nicht klappen, wird der Bildschirm gar nicht erst schwarz.
	for _, c := range [][2]string{{"freeze disk\n", "[deep]\n"}, {"freeze mem\n", "[s2idle]\n"}, {"", ""}} {
		sys := fakeSys(t, c[0], c[1])
		if err := unfreeze(sys, 5); err == nil || !strings.Contains(err.Error(), "von Hand") {
			t.Errorf("%q: %v", c, err)
		}
		if get(sys, "power/state") != c[0] || get(sys, "class/rtc/rtc0/wakealarm") != "" {
			t.Errorf("%q: Standby trotzdem ausgelöst", c)
		}
	}
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		return // Schreibfehler lässt sich als root nicht über Rechte nachstellen
	}
	sys = fakeSys(t, "mem\n", "[deep]\n")
	_ = os.Chmod(filepath.Join(sys, "power/state"), 0o400)
	if err := unfreeze(sys, 5); err == nil || !strings.Contains(err.Error(), "sdk") || get(sys, "class/rtc/rtc0/wakealarm") != "0" {
		t.Errorf("Fehler: %v", err)
	}
}

func TestFrozenOnlyWhenLocked(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*ata.SimDrive)
		auto bool
	}{
		{"frei", nil, false},
		{"gesperrt", func(s *ata.SimDrive) { s.Frozen = true }, true},
		{"gesperrt, nur Security Erase", func(s *ata.SimDrive) {
			s.Frozen, s.SanCrypto, s.SanBlock, s.SanOverwrite = true, false, false, false
		}, true},
		{"Stick", func(s *ata.SimDrive) { s.NoATA = true }, false},
		{"kann nichts", func(s *ata.SimDrive) {
			s.SanCrypto, s.SanBlock, s.SanOverwrite, s.SecuritySupported, s.Enhanced = false, false, false, false, false
		}, false},
	} {
		caps, err := Detect(newSim(t, "ata", c.set))
		if err != nil {
			t.Fatal(err)
		}
		if caps.Frozen("auto") != c.auto {
			t.Errorf("%s: Frozen=%v, erwartet %v", c.name, !c.auto, c.auto)
		}
	}
}
