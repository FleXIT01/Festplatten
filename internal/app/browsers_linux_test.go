package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Mit Administratorrechten fehlen die Angaben der Sitzung: fpt holt sie aus einem Programm des Benutzers.
func TestSessionEnv(t *testing.T) {
	proc := t.TempDir()
	put := func(pid string, env ...string) {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		if err := os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(strings.Join(env, "\x00")+"\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("100", "PATH=/bin", "XDG_DATA_DIRS=/falsch") // Dienst ohne grafische Sitzung
	uid := os.Getuid()
	if got := strings.Join(sessionEnv(proc, uid), " "); got != "XDG_DATA_DIRS="+defaultDataDirs {
		t.Error(got)
	}
	put("200", "PATH=/boese", "LD_PRELOAD=/x", "XDG_CURRENT_DESKTOP=ubuntu:GNOME", "XDG_DATA_DIRS=/usr/share:/var/lib/snapd/desktop")
	if got := strings.Join(sessionEnv(proc, uid), " "); got != "XDG_CURRENT_DESKTOP=ubuntu:GNOME XDG_DATA_DIRS=/usr/share:/var/lib/snapd/desktop" {
		t.Error(got)
	}
	if got := strings.Join(sessionEnv(proc, uid+1), " "); got != "XDG_DATA_DIRS="+defaultDataDirs {
		t.Error("fremder Benutzer:", got)
	}
}
