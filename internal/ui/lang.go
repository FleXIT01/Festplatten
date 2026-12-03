package ui

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sprache der Ausgaben. Standard ist (österreichisches) Deutsch; Englisch nur auf
// ausdrücklichen Wunsch (--lang en oder FPT_LANG=en). Übersetzt wird über das
// Wörterbuch en (Schlüssel = deutscher Text bzw. Formatvorlage, exakt wie im Code).
// Fehlt ein Eintrag, bleibt der deutsche Text stehen.

// English ist gesetzt, wenn Ausgaben auf Englisch erscheinen sollen.
var English bool

// SetLang wählt die Sprache: "en…" = Englisch, alles andere = Deutsch.
func SetLang(l string) {
	l = strings.ToLower(strings.TrimSpace(l))
	English = strings.HasPrefix(l, "en")
}

// T übersetzt einen festen Text bzw. eine Formatvorlage.
func T(s string) string {
	if !English || s == "" {
		return s
	}
	if e, ok := en[s]; ok {
		return e
	}
	// führende/abschließende Zeilenumbrüche und Leerzeichen gehören nicht zum Schlüssel
	core := strings.TrimSpace(s)
	if core != s && core != "" {
		if e, ok := en[core]; ok {
			i := strings.Index(s, core)
			return s[:i] + e + s[i+len(core):]
		}
	}
	return s
}

// targs übersetzt Argumente: feste deutsche Texte und Fehlermeldungen.
func targs(a []interface{}) []interface{} {
	if !English || len(a) == 0 {
		return a
	}
	out := make([]interface{}, len(a))
	for i, v := range a {
		switch x := v.(type) {
		case string:
			out[i] = TE(x)
		case error:
			out[i] = TE(x.Error())
		default:
			out[i] = v
		}
	}
	return out
}

// Tf ist fmt.Sprintf mit übersetzter Vorlage und übersetzten Argumenten.
func Tf(format string, a ...interface{}) string {
	return fmt.Sprintf(T(format), targs(a)...)
}

type pattern struct {
	re     *regexp.Regexp
	prefix string // fester Anfang – schneller Vorfilter vor dem regulären Ausdruck
	tmpl   []tmplPart
	lit    int
}

type tmplPart struct {
	text  string
	group int // >0: Platzhalter für Gruppe group
}

var (
	patOnce sync.Once
	pats    []pattern
)

var verbRE = regexp.MustCompile(`%(\[(\d+)\])?[-+# 0]*[\d.*]*[a-zA-Z%]`)

func compilePatterns() {
	for de, e := range en {
		if !strings.Contains(de, "%") {
			continue
		}
		var re strings.Builder
		re.WriteString("^")
		last, groups, lit := 0, 0, 0
		for _, m := range verbRE.FindAllStringIndex(de, -1) {
			re.WriteString(regexp.QuoteMeta(de[last:m[0]]))
			lit += m[0] - last
			if de[m[1]-1] == '%' {
				re.WriteString("%")
			} else {
				re.WriteString("(.*?)")
				groups++
			}
			last = m[1]
		}
		re.WriteString(regexp.QuoteMeta(de[last:]))
		lit += len(de) - last
		re.WriteString("$")
		if groups == 0 || lit < 4 {
			continue
		}
		r, err := regexp.Compile("(?s)" + re.String())
		if err != nil {
			continue
		}
		p := pattern{re: r, lit: lit}
		if m := verbRE.FindStringIndex(de); m != nil {
			p.prefix = de[:m[0]]
		}
		last, n := 0, 0
		for _, m := range verbRE.FindAllStringSubmatchIndex(e, -1) {
			p.tmpl = append(p.tmpl, tmplPart{text: e[last:m[0]]})
			if e[m[1]-1] == '%' {
				p.tmpl = append(p.tmpl, tmplPart{text: "%"})
			} else {
				n++
				g := n
				if m[4] >= 0 {
					g, _ = strconv.Atoi(e[m[4]:m[5]])
				}
				p.tmpl = append(p.tmpl, tmplPart{group: g})
			}
			last = m[1]
		}
		p.tmpl = append(p.tmpl, tmplPart{text: e[last:]})
		pats = append(pats, p)
	}
	sort.Slice(pats, func(i, j int) bool { return pats[i].lit > pats[j].lit })
}

// TE übersetzt eine fertig zusammengesetzte Meldung (z. B. Fehlertext) anhand der
// Formatvorlagen im Wörterbuch; eingebettete Teilmeldungen werden mitübersetzt.
func TE(msg string) string {
	if !English || msg == "" {
		return msg
	}
	return te(msg, 0)
}

// TEFor übersetzt wie TE, aber für eine ausdrücklich gewählte Sprache statt der Prozesseinstellung –
// für Antworten der Oberfläche an einen Browser, der eine andere Sprache als der Server anzeigt.
func TEFor(lang, msg string) string {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en") || msg == "" {
		return msg
	}
	return te(msg, 0)
}

func te(msg string, depth int) string {
	if e, ok := en[msg]; ok {
		return e
	}
	if depth > 4 {
		return msg
	}
	patOnce.Do(compilePatterns)
	for _, p := range pats {
		if !strings.HasPrefix(msg, p.prefix) {
			continue
		}
		m := p.re.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		var b strings.Builder
		for _, t := range p.tmpl {
			if t.group == 0 {
				b.WriteString(t.text)
			} else if t.group < len(m) {
				b.WriteString(te(m[t.group], depth+1))
			}
		}
		return b.String()
	}
	return msg
}
