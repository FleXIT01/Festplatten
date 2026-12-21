package ui

import (
	"os"
	"strings"
)

// DetectLang ermittelt die Sprache des Systems: unterstützte Sprachen direkt, jede andere echte
// Sprache (z. B. Japanisch) als Englisch; ohne Angabe bzw. bei „C“/„POSIX“ bleibt es bei Deutsch.
func DetectLang() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return langOf(v)
		}
	}
	if v := os.Getenv("LANGUAGE"); v != "" { // GNU: Liste wie "fr:en"
		return langOf(strings.Split(v, ":")[0])
	}
	return langOf(systemLocale())
}

func langOf(v string) string {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	if low == "" || low == "c" || low == "posix" || strings.HasPrefix(low, "c.") {
		return "de"
	}
	if l := NormLang(v); l != "" {
		return l
	}
	return "en"
}

// StartLang wählt die Sprache beim Programmstart: FPT_LANG, falls gesetzt (auch leer = Deutsch),
// sonst die Systemsprache.
func StartLang() string {
	if v, ok := os.LookupEnv("FPT_LANG"); ok {
		return v
	}
	return DetectLang()
}
