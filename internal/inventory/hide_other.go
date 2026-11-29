//go:build !windows

package inventory

import "os/exec"

func hide(*exec.Cmd) {}
