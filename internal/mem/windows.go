//go:build windows

package mem

import (
	"syscall"
	"unsafe"
)

var globalMemoryStatusEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func system() (state, bool) {
	var m struct { // MEMORYSTATUSEX
		length, load                                                                   uint32
		totalPhys, availPhys, totalPage, availPage, totalVirt, availVirt, availExtVirt uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return state{}, false
	}
	s := state{total: int64(m.totalPhys), avail: int64(m.availPhys)}
	if m.availPage > m.availPhys {
		s.swap = int64(m.availPage - m.availPhys)
	}
	return s, true
}
