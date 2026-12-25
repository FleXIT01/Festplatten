//go:build !windows

package wipe

import "syscall"

func fullError() error { return syscall.ENOSPC }
