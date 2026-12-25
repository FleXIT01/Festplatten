package disk

import (
	"os"
	"syscall"
	"unsafe"
)

const msInvalidate = 0x2

// dropCache verwirft die gepufferten Seiten der Datei: F_NOCACHE gilt nur für neue Zugriffe, bereits gepufferte Seiten
// liefert macOS weiter aus dem Speicher.
func dropCache(f *os.File) error {
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return err
	}
	m, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return err
	}
	defer syscall.Munmap(m)
	if _, _, e := syscall.Syscall(syscall.SYS_MSYNC, uintptr(unsafe.Pointer(&m[0])), uintptr(len(m)), msInvalidate); e != 0 {
		return e
	}
	return nil
}
