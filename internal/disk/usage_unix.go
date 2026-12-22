//go:build !windows

package disk

import "syscall"

// MountUsage liefert belegte und gesamte Bytes des unter dir eingehängten Dateisystems.
func MountUsage(dir string) (used, total int64, ok bool) {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil || st.Blocks == 0 {
		return 0, 0, false
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks-st.Bfree) * bs, int64(st.Blocks) * bs, true
}
