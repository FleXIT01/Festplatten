//go:build linux && !arm

package disk

import "syscall"

// fadviseDontNeed verwirft gecachte Seiten einer Datei (POSIX_FADV_DONTNEED = 4).
func fadviseDontNeed(fd uintptr) error {
	_, _, e := syscall.Syscall6(syscall.SYS_FADVISE64, fd, 0, 0, 4, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
