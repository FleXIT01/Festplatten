//go:build !linux && !windows

package app

func repairWindowsHere([]string) error { return errRepairLinux }
