//go:build windows

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

// ReadPassword liest ohne Echo aus der Konsole.
func ReadPassword(prompt string) string {
	Printf("%s", prompt)
	k32 := syscall.NewLazyDLL("kernel32.dll")
	get, set := k32.NewProc("GetConsoleMode"), k32.NewProc("SetConsoleMode")
	h := os.Stdin.Fd()
	var mode uint32
	if r, _, _ := get.Call(h, uintptr(unsafe.Pointer(&mode))); r != 0 {
		set.Call(h, uintptr(mode&^0x0004)) // ENABLE_ECHO_INPUT aus
		defer func() { set.Call(h, uintptr(mode)); Printf("\n") }()
	}
	s, _ := stdin.ReadString('\n')
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// IsTerminal meldet, ob f eine Konsole ist.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
