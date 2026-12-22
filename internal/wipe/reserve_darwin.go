package wipe

import "syscall"

func hiddenReserve(string, *syscall.Statfs_t) int64 { return 0 }
