//go:build !windows

package app

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// stayAwake verhindert Ruhezustand und automatisches Abschalten, solange ein langer Auftrag läuft:
// Geht der Rechner mitten im Klonen schlafen, werden USB-Laufwerke zurückgesetzt und der Auftrag bricht ab.
// Linux: systemd-inhibit (sofern vorhanden), macOS: caffeinate. Gibt die Freigabe zurück.
func stayAwake(why string) func() {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("caffeinate"); err == nil {
			cmd = exec.Command(p, "-i", "-s", "-w", fmt.Sprint(os.Getpid()))
		}
	case "linux":
		// tail --pid endet von selbst, falls fpt hart beendet wird – die Sperre bleibt dann nicht hängen
		if p, err := exec.LookPath("systemd-inhibit"); err == nil {
			if t, err := exec.LookPath("tail"); err == nil {
				cmd = exec.Command(p, "--what=sleep:idle:handle-lid-switch", "--who=Festplatten-Toolkit", "--why="+why, "--mode=block",
					t, fmt.Sprintf("--pid=%d", os.Getpid()), "-f", "/dev/null")
			}
		}
	}
	if cmd == nil || cmd.Start() != nil {
		return func() {}
	}
	return func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
}
