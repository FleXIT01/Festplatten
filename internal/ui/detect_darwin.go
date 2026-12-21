package ui

import (
	"os/exec"
	"strings"
)

// systemLocale: Programme, die aus dem Finder starten, haben kein LANG – dann gilt die Region der
// Systemeinstellungen (z. B. "de_AT").
func systemLocale() string {
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
