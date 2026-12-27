package app

import "syscall"

// Nummern der Windows-Fehler, die Go nicht alle benennt.
var openErrors = []struct {
	problem string
	errs    []error
}{
	{"rechte", []error{syscall.Errno(5)}}, // Zugriff verweigert
	{"weg", []error{syscall.Errno(2), syscall.Errno(3), syscall.Errno(433), syscall.Errno(1112), syscall.Errno(1167)}},
	{"antwort", []error{syscall.Errno(21), syscall.Errno(31), syscall.Errno(121), syscall.Errno(1117)}},
}
