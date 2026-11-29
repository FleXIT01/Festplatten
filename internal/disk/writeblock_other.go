//go:build !linux && !windows

package disk

import "errors"

// SetReadOnly: macOS bietet keinen Software-Schreibschutz für Programme – Live-System verwenden.
func SetReadOnly(string, bool) ([]string, error) {
	return nil, errors.New("Software-Schreibschutz gibt es unter macOS nicht – das fpt-Live-System oder einen Hardware-Schreibblocker verwenden")
}

// IsReadOnly ist unter macOS nicht verfügbar.
func IsReadOnly(string) (bool, error) { return false, errors.New("nicht verfügbar") }
