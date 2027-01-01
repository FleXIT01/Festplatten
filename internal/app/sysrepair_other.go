//go:build !linux

package app

import (
	"errors"
	"runtime"
)

var errRepairLinux = errors.New("die Systemreparatur läuft nur unter Linux – am einfachsten vom fpt-Live-Stick")

func cmdSysRepair(args []string) error {
	if runtime.GOOS == "windows" {
		return repairWindowsHere(args)
	}
	return errRepairLinux
}

func repairWindowsBoot(string, bool) error { return errRepairLinux }
