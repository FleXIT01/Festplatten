package ui

import "syscall"

// systemLocale: Sprache der Windows-Oberfläche (GetUserDefaultUILanguage, primäre Sprach-ID).
func systemLocale() string {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage")
	if proc.Find() != nil {
		return ""
	}
	r, _, _ := proc.Call()
	switch r & 0x3ff {
	case 0x07:
		return "de"
	case 0x09:
		return "en"
	case 0x0c:
		return "fr"
	case 0x10:
		return "it"
	case 0x0a:
		return "es"
	case 0x13:
		return "nl"
	case 0x15:
		return "pl"
	case 0:
		return ""
	}
	return "en" // andere Sprache: Englisch
}
