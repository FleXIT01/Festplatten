//go:build !windows

package resize

import (
	"os/exec"
	"syscall"
)

// ownGroup schützt ein Hilfsprogramm vor Strg+C: Das Terminal schickt es an alle Programme der Gruppe, und ein mitten
// im Verkleinern beendetes resize2fs oder ntfsresize hinterlässt ein beschädigtes Dateisystem.
func ownGroup(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return c
}
