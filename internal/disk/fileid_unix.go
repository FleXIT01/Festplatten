//go:build !windows

package disk

import (
	"fmt"
	"os"
	"syscall"
)

// FileID liefert eine dauerhafte Kennung einer Datei (Gerät:Inode). Eine verschobene und an gleicher Stelle
// neu angelegte Datei hat eine andere Kennung. Leer, wenn unbekannt.
func FileID(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", s.Dev, s.Ino)
	}
	return ""
}
