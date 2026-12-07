//go:build !windows

package app

import "syscall"

// restartSelf ersetzt den laufenden Prozess durch die Programmdatei exe (gleiche Prozessnummer:
// das vom Prozess geöffnete Fenster bleibt). Der Port wird dabei frei (Sockets schließen beim exec).
func restartSelf(exe string, args, env []string, _ func()) error {
	return syscall.Exec(exe, args, env)
}
