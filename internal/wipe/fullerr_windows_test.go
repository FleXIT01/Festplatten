package wipe

import "syscall"

func fullError() error { return syscall.Errno(112) }
