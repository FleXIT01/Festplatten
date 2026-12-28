//go:build windows

package disk

import (
	"syscall"
	"unsafe"
)

// MountUsage liefert belegte und gesamte Bytes des unter dir eingehängten Dateisystems (z. B. "C:").
func MountUsage(dir string) (used, total int64, ok bool) {
	if len(dir) == 2 && dir[1] == ':' {
		dir += `\` // „C:“ allein meint das aktuelle Verzeichnis auf C:
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, false
	}
	var avail, all, free uint64
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&all)), uintptr(unsafe.Pointer(&free)))
	if r == 0 || all == 0 || free > all {
		return 0, 0, false
	}
	return int64(all - free), int64(all), true
}

// FreeSpace liefert den Platz, der unter dir noch für neue Daten frei ist.
func FreeSpace(dir string) (int64, bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var avail uint64
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), 0, 0)
	return int64(avail), r != 0
}
