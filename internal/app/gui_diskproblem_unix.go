//go:build !windows

package app

import "syscall"

var openErrors = []struct {
	problem string
	errs    []error
}{
	{"rechte", []error{syscall.EACCES, syscall.EPERM}},
	{"weg", []error{syscall.ENOENT, syscall.ENODEV, syscall.ENXIO}},
	{"antwort", []error{syscall.EIO, syscall.ETIMEDOUT}},
}
