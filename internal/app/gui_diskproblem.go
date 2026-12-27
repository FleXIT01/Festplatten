package app

import (
	"errors"
	"strings"
)

// diskProblem ordnet einen Fehler beim Öffnen eines Laufwerks ein: "rechte", "weg", "antwort" oder "" (unbekannt).
// internal/disk reicht den Systemfehler teils nur als Text weiter, deshalb wird auch dessen Wortlaut verglichen.
func diskProblem(err error) string {
	for _, g := range openErrors {
		for _, e := range g.errs {
			if errors.Is(err, e) || strings.Contains(err.Error(), e.Error()) {
				return g.problem
			}
		}
	}
	return ""
}
