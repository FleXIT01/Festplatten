//go:build linux && arm

package disk

import "syscall"

// fadviseDontNeed nutzt auf 32-Bit-ARM den Systemaufruf arm_fadvise64_64.
func fadviseDontNeed(fd uintptr) error {
	_, _, e := syscall.Syscall6(syscall.SYS_ARM_FADVISE64_64, fd, 4, 0, 0, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
