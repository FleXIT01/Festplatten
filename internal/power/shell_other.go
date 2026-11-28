//go:build !windows

package power

import "os/exec"

func shellCmd(s string) *exec.Cmd { return exec.Command("sh", "-c", s) }
