package disk

import (
	"errors"
	"strings"
)

// IsFull: Das Dateisystem (oder das Kontingent) ist voll – beim Füllen das erwartete Ende.
func IsFull(err error) bool {
	for _, n := range fullErrors {
		if errors.Is(err, n) {
			return true
		}
	}
	return false
}

// SaysFull ist wie IsFull, erkennt es aber auch am Text: Übersetzte Meldungen enthalten vom ursprünglichen Fehler nur den Text.
func SaysFull(err error) bool {
	if err == nil {
		return false
	}
	for _, n := range fullErrors {
		if strings.Contains(err.Error(), n.Error()) {
			return true
		}
	}
	return IsFull(err)
}
