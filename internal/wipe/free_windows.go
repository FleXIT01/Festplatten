//go:build windows

package wipe

import (
	"syscall"
	"unsafe"
)

func freeBytes(dir string) int64 {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&totalFree)))
	if r == 0 {
		return 0
	}
	return int64(free)
}

// unusedBytes: noch freier Platz (GetDiskFreeSpaceEx, unabhängig von Kontingenten).
func unusedBytes(dir string) int64 { return freeBytes(dir) }
