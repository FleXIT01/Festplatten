package app

import (
	"fmt"
	"path/filepath"
	"strings"
)

// safeJoin hängt einen Pfad aus fremden Daten (Dateisystem eines Images, Archiv, Server-Antwort) an
// einen Zielordner – ohne dass er ihn verlassen kann. Jedes Segment wird einzeln geprüft (beide
// Trennzeichen „/“ und „\“): leere Segmente und „.“ fallen weg, „..“ wird zu „__“, Laufwerksbuchstaben,
// Steuer- und Windows-Sonderzeichen werden ersetzt, Windows-Gerätenamen (CON, NUL, COM1 …) bekommen
// einen Unterstrich davor. Zum Schluss wird das Ergebnis noch einmal gegen den Zielordner geprüft.
func safeJoin(base, rel string) (string, error) {
	var segs []string
	for _, s := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		s = strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`:*?"<>|`, r) {
				return '_'
			}
			return r
		}, s)
		// Windows entfernt Punkte und Leerzeichen am Ende – „.. “ oder „...“ wären sonst wieder „..“
		t := strings.TrimRight(s, ". ")
		switch {
		case s == "" || s == ".":
			continue
		case t == "" || s == "..":
			s = strings.Repeat("_", len(s))
		case winReserved(t):
			s = "_" + s
		}
		segs = append(segs, s)
	}
	if len(segs) == 0 {
		segs = []string{"_"}
	}
	dst := filepath.Join(append([]string{base}, segs...)...)
	r, err := filepath.Rel(filepath.Clean(base), dst)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", fmt.Errorf("unzulässiger Pfad %q", rel)
	}
	return dst, nil
}

func winReserved(s string) bool {
	n := strings.ToUpper(s)
	if i := strings.IndexByte(n, '.'); i >= 0 {
		n = n[:i]
	}
	switch n {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(n) == 4 && (strings.HasPrefix(n, "COM") || strings.HasPrefix(n, "LPT")) && n[3] >= '1' && n[3] <= '9'
}
