//go:build !linux

package app

import "errors"

func cmdSysRepair([]string) error {
	return errors.New("die Systemreparatur läuft nur unter Linux – am einfachsten vom fpt-Live-Stick")
}

func repairWindowsBoot(string, bool) error { return cmdSysRepair(nil) }
