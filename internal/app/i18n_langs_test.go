package app

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// jsString erkennt ein JavaScript-Stringliteral in '…' oder "…".
var jsString = `('(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")`

// jsUnquote liefert den Inhalt eines JavaScript-Stringliterals.
func jsUnquote(t *testing.T, lit string) string {
	t.Helper()
	if strings.HasPrefix(lit, "'") {
		in := lit[1 : len(lit)-1]
		var b strings.Builder
		for i := 0; i < len(in); i++ {
			switch {
			case in[i] == '\\' && i+1 < len(in) && in[i+1] == '\'':
				b.WriteByte('\'')
				i++
			case in[i] == '"':
				b.WriteString(`\"`)
			case in[i] == '\\' && i+1 < len(in):
				b.WriteByte('\\')
				b.WriteByte(in[i+1])
				i++
			default:
				b.WriteByte(in[i])
			}
		}
		lit = `"` + b.String() + `"`
	}
	s, err := strconv.Unquote(lit)
	if err != nil {
		t.Fatalf("Stringliteral %s: %v", lit, err)
	}
	return s
}

// guiEnglish sammelt alle englischen Texte der Oberfläche aus web/i18n.js: die Werte des
// Wörterbuchs EN und die Ersatztexte aus EN_RE/EN_PART.
func guiEnglish(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("web/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	out := map[string]bool{"$1 of $2": true, "$1 of $2 · $3 left": true}
	a := strings.Index(src, "const EN = {")
	e := strings.Index(src[a:], "\n};")
	if a < 0 || e < 0 {
		t.Fatal("Wörterbuch EN in i18n.js nicht gefunden")
	}
	pair := regexp.MustCompile(jsString + `\s*:\s*` + jsString)
	for _, m := range pair.FindAllStringSubmatch(src[a:a+e], -1) {
		out[jsUnquote(t, m[2])] = true
	}
	r0 := strings.Index(src, "const EN_RE")
	r1 := strings.Index(src, "function tr(")
	if r0 < 0 || r1 < r0 {
		t.Fatal("EN_RE/tr in i18n.js nicht gefunden")
	}
	repl := regexp.MustCompile(`/[gimsu]*,\s*` + jsString + `\]`)
	for _, m := range repl.FindAllStringSubmatch(src[r0:r1], -1) {
		out[jsUnquote(t, m[1])] = true
	}
	return out
}

// Jeder englische Text der Oberfläche hat in jeder weiteren Sprache (web/i18n-xx.js) eine
// Übersetzung; veraltete Einträge werden gemeldet.
func TestGUILanguagesComplete(t *testing.T) {
	english := guiEnglish(t)
	if len(english) < 500 {
		t.Fatalf("nur %d englische Oberflächentexte gefunden – Auswertung von i18n.js kaputt?", len(english))
	}
	for _, lang := range []string{"fr", "it", "es", "nl", "pl"} {
		b, err := os.ReadFile("web/i18n-" + lang + ".js")
		if err != nil {
			t.Errorf("%s: %v", lang, err)
			continue
		}
		src := string(b)
		a := strings.Index(src, "window.FPT_XL = ")
		e := strings.LastIndex(src, "};")
		if a < 0 || e < a {
			t.Errorf("%s: window.FPT_XL nicht gefunden", lang)
			continue
		}
		var xl map[string]string
		if err := json.Unmarshal([]byte(src[a+len("window.FPT_XL = "):e+1]), &xl); err != nil {
			t.Errorf("%s: i18n-%s.js ist kein gültiges Wörterbuch: %v", lang, lang, err)
			continue
		}
		var missing, stale, empty []string
		for s := range english {
			x, ok := xl[s]
			switch {
			case !ok:
				missing = append(missing, strconv.Quote(s))
			case strings.TrimSpace(x) == "" && strings.TrimSpace(s) != "":
				empty = append(empty, strconv.Quote(s))
			}
		}
		for s := range xl {
			if !english[s] {
				stale = append(stale, strconv.Quote(s))
			}
		}
		sort.Strings(missing)
		sort.Strings(stale)
		sort.Strings(empty)
		if len(missing) > 0 {
			t.Errorf("%s: %d Oberflächentexte ohne Übersetzung (web/i18n-%s.js):\n%s", lang, len(missing), lang, strings.Join(missing, "\n"))
		}
		if len(empty) > 0 {
			t.Errorf("%s: %d leere Übersetzungen:\n%s", lang, len(empty), strings.Join(empty, "\n"))
		}
		if len(stale) > 0 {
			t.Errorf("%s: %d veraltete Einträge in web/i18n-%s.js:\n%s", lang, len(stale), lang, strings.Join(stale, "\n"))
		}
	}
}
