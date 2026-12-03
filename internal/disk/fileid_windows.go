//go:build windows

package disk

// FileID: unter Windows ohne zusätzliche Systemaufrufe nicht verfügbar – dann greift die Prüfung
// „Ziel neu angelegt, Map aber mit Fortschritt“.
func FileID(path string) string { return "" }
