//go:build windows

package app

import (
	"os"
	"os/exec"
)

// restartSelf: Windows kennt kein exec – Port freigeben, neue Fassung starten, alte beenden.
func restartSelf(exe string, args, env []string, release func()) error {
	release()
	cmd := exec.Command(exe, args[1:]...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
