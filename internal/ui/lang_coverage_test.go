package ui

import (
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Jeder englische Programmtext hat in jeder weiteren Sprache eine Übersetzung, und keine
// Sprache enthält Einträge, deren englischer Text es nicht mehr gibt. Schlägt der Test fehl,
// zeigt er die fehlenden bzw. veralteten Einträge je Sprache (in internal/ui/lang_xx.go ändern).
func TestOtherLanguagesComplete(t *testing.T) {
	english := map[string]bool{}
	for _, e := range en {
		if strings.TrimSpace(e) != "" {
			english[e] = true
		}
	}
	for _, l := range Langs {
		lang := l[0]
		if lang == "de" || lang == "en" {
			continue
		}
		m, ok := others[lang]
		if !ok {
			t.Errorf("%s: kein Wörterbuch registriert (lang_%s.go)", lang, lang)
			continue
		}
		var missing, stale, empty []string
		for e := range english {
			x, ok := m[e]
			switch {
			case !ok:
				missing = append(missing, "\t{"+strconv.Quote(e)+", \"\"},")
			case strings.TrimSpace(x) == "":
				empty = append(empty, strconv.Quote(e))
			}
		}
		for e := range m {
			if !english[e] {
				stale = append(stale, strconv.Quote(e))
			}
		}
		sort.Strings(missing)
		sort.Strings(stale)
		sort.Strings(empty)
		if len(missing) > 0 {
			t.Errorf("%s: %d englische Texte ohne Übersetzung – in internal/ui/lang_%s.go ergänzen:\n%s", lang, len(missing), lang, strings.Join(missing, "\n"))
		}
		if len(empty) > 0 {
			t.Errorf("%s: %d leere Übersetzungen:\n%s", lang, len(empty), strings.Join(empty, "\n"))
		}
		if len(stale) > 0 {
			t.Errorf("%s: %d veraltete Einträge (englischer Text existiert nicht mehr) – aus lang_%s.go entfernen:\n%s", lang, len(stale), lang, strings.Join(stale, "\n"))
		}
	}
}
