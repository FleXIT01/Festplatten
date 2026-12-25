package disk

import (
	"os"
	"syscall"
)

func openUncached(path string) (*os.File, bool, error) {
	if h, err := openHandle(path, syscall.GENERIC_READ, fileFlagNoBuffering); err == nil {
		return os.NewFile(uintptr(h), path), true, nil
	}
	f, err := os.Open(path)
	return f, false, err
}
