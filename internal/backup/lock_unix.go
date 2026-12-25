//go:build !windows

package backup

import (
	"os"
	"strings"
	"syscall"
)

// bootID kennzeichnet diesen Rechner seit dem letzten Start ("": nicht feststellbar). Unter Linux gehört der
// Prozess-Namensraum dazu: In einem Container (Flatpak, Docker) bezeichnet dieselbe Nummer einen anderen Prozess.
func bootID() string {
	if b, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		ns, err := os.Readlink("/proc/self/ns/pid")
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b)) + " " + ns
	}
	return bootSession()
}

// processGone meldet nur dann true, wenn es den Prozess sicher nicht mehr gibt.
func processGone(pid int) bool { return syscall.Kill(pid, 0) == syscall.ESRCH }
