//go:build linux || darwin

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

// ReadPassword liest ohne Echo (Terminal); ohne Terminal normal.
func ReadPassword(prompt string) string {
	Printf("%s", prompt)
	fd := os.Stdin.Fd()
	var t syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlGetTermios, uintptr(unsafe.Pointer(&t))); e != 0 {
		return ReadLine("")
	}
	old := t
	t.Lflag &^= syscall.ECHO
	syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlSetTermios, uintptr(unsafe.Pointer(&t)))
	defer func() {
		syscall.Syscall(syscall.SYS_IOCTL, fd, ioctlSetTermios, uintptr(unsafe.Pointer(&old)))
		Printf("\n")
	}()
	s, _ := stdin.ReadString('\n')
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// IsTerminal meldet, ob f ein Terminal ist (z. B. nicht bei Start per Doppelklick).
func IsTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), ioctlGetTermios, uintptr(unsafe.Pointer(&t)))
	return e == 0
}
