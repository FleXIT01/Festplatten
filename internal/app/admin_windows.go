//go:build windows

package app

import "syscall"

// isAdmin prüft, ob ein physisches Laufwerk lesend geöffnet werden kann.
func isAdmin() bool {
	p, _ := syscall.UTF16PtrFromString(`\\.\PhysicalDrive0`)
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false
	}
	syscall.CloseHandle(h)
	return true
}
