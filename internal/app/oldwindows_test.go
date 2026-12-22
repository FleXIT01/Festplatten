package app

import (
	"runtime"
	"strings"
	"testing"
)

func TestOldWindows(t *testing.T) {
	for _, c := range []struct {
		major, minor uint32
		want         string
	}{{0, 0, ""}, {6, 1, "Windows 7"}, {6, 2, "Windows 8 "}, {6, 3, "Windows 8.1"}, {6, 0, "Windows (6.0)"}, {10, 0, ""}, {11, 0, ""}} {
		got := oldWindowsName(c.major, c.minor)
		if (c.want == "") != (got == "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%d.%d: %q, erwartet %q", c.major, c.minor, got, c.want)
		}
	}
	t.Setenv("FPT_SIM_WINDOWS", "")
	major, _ := windowsVersion()
	if (runtime.GOOS == "windows") != (major > 0) {
		t.Errorf("Windows-Version auf %s: %d", runtime.GOOS, major)
	}
	if err := remoteAllowed(); err != nil && (runtime.GOOS != "windows" || major >= 10) {
		t.Errorf("Fernbedienung hier zu Unrecht gesperrt: %v", err)
	}
}

// Auf Windows 7/8 darf die Fernbedienung gar nicht erst einen Port öffnen.
func TestRemoteBlockedOnOldWindows(t *testing.T) {
	t.Setenv("FPT_SIM_WINDOWS", "Windows 7 / Server 2008 R2")
	err := cmdGUI([]string{"--remote", "--listen", "127.0.0.1:0"})
	if err == nil || !strings.Contains(err.Error(), "Windows 7") || !strings.Contains(err.Error(), "Live-Stick") {
		t.Fatalf("Fernbedienung nicht gesperrt: %v", err)
	}
}
