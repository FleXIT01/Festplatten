//go:build !windows

package disk

import (
	"os"
	"syscall"
)

// MountUsage liefert belegte und gesamte Bytes des unter dir eingehängten Dateisystems.
func MountUsage(dir string) (used, total int64, ok bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil || st.Blocks == 0 {
		return 0, 0, false
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks-st.Bfree) * bs, int64(st.Blocks) * bs, true
}

// FreeSpace liefert den Platz, der unter dir noch für neue Daten frei ist (als root samt Reserve).
func FreeSpace(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil || st.Blocks == 0 {
		return 0, false
	}
	n := int64(st.Bavail)
	if os.Geteuid() == 0 {
		n = int64(st.Bfree)
	}
	return n * int64(st.Bsize), true
}
