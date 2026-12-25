package backup

import "syscall"

func bootSession() string {
	s, _ := syscall.Sysctl("kern.bootsessionuuid")
	return s
}
