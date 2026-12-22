//go:build !windows

package app

func windowsVersion() (major, minor uint32) { return 0, 0 }
