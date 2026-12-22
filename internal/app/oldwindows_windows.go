package app

import (
	"syscall"
	"unsafe"
)

// windowsVersion liest die echte Windows-Version. GetVersion würde ab Windows 8.1 ohne passendes
// Manifest immer 6.2 melden – RtlGetVersion nicht.
func windowsVersion() (major, minor uint32) {
	var v struct {
		size, major, minor, build, platform uint32
		csd                                 [128]uint16
	}
	v.size = uint32(unsafe.Sizeof(v))
	proc := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
	if proc.Find() != nil {
		return 0, 0
	}
	if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&v))); r != 0 {
		return 0, 0
	}
	return v.major, v.minor
}
