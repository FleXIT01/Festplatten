//go:build !windows

package wipe

import (
	"errors"
	"syscall"
)

// diskFull: Das Dateisystem (oder das Kontingent) ist voll – beim Füllen das erwartete Ende.
func diskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
