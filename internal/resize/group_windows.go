package resize

import (
	"os/exec"
	"syscall"
)

// ownGroup schützt ein Hilfsprogramm vor Strg+C, das die Konsole sonst an alle Programme schickt.
func ownGroup(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	return c
}
