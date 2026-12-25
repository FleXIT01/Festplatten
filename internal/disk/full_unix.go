//go:build !windows

package disk

import (
	"errors"
	"syscall"
)

// IsFull: Das Dateisystem (oder das Kontingent) ist voll – beim Füllen das erwartete Ende.
func IsFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
