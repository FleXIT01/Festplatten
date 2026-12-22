//go:build !windows

package wipe

import "syscall"

func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// unusedBytes: noch freier Platz einschließlich dessen, was das Dateisystem zurückhält.
func unusedBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bfree)*int64(st.Bsize) + hiddenReserve(dir, &st)
}
