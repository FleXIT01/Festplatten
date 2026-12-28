//go:build !windows

package app

import (
	"os"
	"syscall"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// hardLinks sagt, unter wie vielen Namen die Datei liegt.
func hardLinks(_ string, st os.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Nlink)
	}
	return 1
}

// keepOwner gibt der neuen Datei Besitzer und Rechte der alten.
func keepOwner(path string, old os.FileInfo) error {
	if s, ok := old.Sys().(*syscall.Stat_t); ok {
		now, err := os.Stat(path)
		if err != nil {
			return err
		}
		if n, ok := now.Sys().(*syscall.Stat_t); ok && (n.Uid != s.Uid || n.Gid != s.Gid) {
			if err := os.Chown(path, int(s.Uid), int(s.Gid)); err != nil {
				return err
			}
		}
	}
	return os.Chmod(path, old.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky))
}

// replaceFile setzt die fertige Datei an die Stelle der alten.
func replaceFile(tmp, path string) error { return atomicfile.Finish(tmp, path) }
