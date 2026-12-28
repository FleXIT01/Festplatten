package app

import (
	"os"
	"syscall"
	"unsafe"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// hardLinks sagt, unter wie vielen Namen die Datei liegt.
func hardLinks(path string, _ os.FileInfo) int {
	f, err := os.Open(path)
	if err != nil {
		return 1
	}
	defer f.Close()
	var i syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &i) != nil {
		return 1
	}
	return int(i.NumberOfLinks)
}

// keepOwner: Unter Windows übernimmt replaceFile die Zugriffsrechte beim Umbenennen.
func keepOwner(string, os.FileInfo) error { return nil }

// replaceFile setzt die fertige Datei an die Stelle der alten; deren Zugriffsrechte bleiben (ReplaceFile). Geht
// das auf diesem Dateisystem nicht, wird wie sonst umbenannt.
func replaceFile(tmp, path string) error {
	to, err1 := syscall.UTF16PtrFromString(path)
	from, err2 := syscall.UTF16PtrFromString(tmp)
	if _, err := os.Stat(path); err == nil && err1 == nil && err2 == nil {
		if f, err := os.OpenFile(tmp, os.O_WRONLY, 0); err == nil {
			err = f.Sync()
			if e := f.Close(); err == nil {
				err = e
			}
			if err != nil {
				return atomicfile.Named(err, tmp, path)
			}
			proc := syscall.NewLazyDLL("kernel32.dll").NewProc("ReplaceFileW")
			if r, _, _ := proc.Call(uintptr(unsafe.Pointer(to)), uintptr(unsafe.Pointer(from)), 0, 0, 0, 0); r != 0 {
				return nil
			}
		}
	}
	return atomicfile.Finish(tmp, path)
}
