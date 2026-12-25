package disk

import (
	"errors"
	"syscall"
)

// IsFull: Das Dateisystem (oder das Kontingent) ist voll – beim Füllen das erwartete Ende.
func IsFull(err error) bool {
	for _, n := range []syscall.Errno{39, 112, 1295} { // ERROR_HANDLE_DISK_FULL, ERROR_DISK_FULL, ERROR_DISK_QUOTA_EXCEEDED
		if errors.Is(err, n) {
			return true
		}
	}
	return false
}
