package atomicfile

import (
	"os"
	"runtime"
	"syscall"
)

// syncFS schreibt alles Ausstehende des Dateisystems, in dem dir liegt, in einem Rutsch. Danach ist das Sichern der
// einzelnen Dateien fast umsonst.
func syncFS(dir string) error {
	nr := map[string]uintptr{"amd64": 306, "386": 344, "arm": 373, "arm64": 267, "riscv64": 267}[runtime.GOARCH]
	if nr == 0 {
		return nil // dann sichert jede Datei für sich
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil // ebenso
	}
	defer f.Close()
	if _, _, e := syscall.Syscall(nr, f.Fd(), 0, 0); e != 0 && e != syscall.ENOSYS {
		return &os.PathError{Op: "syncfs", Path: dir, Err: e}
	}
	return nil
}
