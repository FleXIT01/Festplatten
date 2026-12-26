package ui

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sprache der Ausgaben. Standard ist (österreichisches) Deutsch. Weitere Sprachen: Englisch,
// Französisch, Italienisch, Spanisch, Niederländisch, Polnisch – gewählt mit --lang, FPT_LANG oder
// automatisch nach der Systemsprache (DetectLang). Übersetzt wird zweistufig: das Wörterbuch en
// (Schlüssel = deutscher Text bzw. Formatvorlage, exakt wie im Code) liefert die englische Fassung,
// die Wörterbücher der übrigen Sprachen (lang_xx.go) übersetzen diese englische Fassung weiter.
// Fehlt ein Eintrag, bleibt der englische Text (fehlt auch dieser: der deutsche) stehen.

// Lang ist die gewählte Sprache ("de", "en", "fr", "it", "es", "nl", "pl").
var Lang = "de"

// English ist gesetzt, wenn Ausgaben nicht auf Deutsch erscheinen (Englisch oder eine weitere Sprache,
// die über das Englische übersetzt wird).
var English bool

// Langs sind die unterstützten Sprachen mit ihrem eigenen Namen, in der Reihenfolge der Auswahl.
var Langs = [][2]string{{"de", "Deutsch"}, {"en", "English"}, {"fr", "Français"}, {"it", "Italiano"}, {"es", "Español"}, {"nl", "Nederlands"}, {"pl", "Polski"}}

// others: Wörterbücher der weiteren Sprachen, Schlüssel = englischer Text (siehe lang_xx.go).
var others = map[string]map[string]string{}

func register(lang string, pairs [][2]string) {
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		m[p[0]] = p[1]
	}
	others[lang] = m
}

// NormLang macht aus "fr_FR.UTF-8", "FR", "fr-CA" usw. das Kürzel einer unterstützten Sprache;
// "" bei unbekannter Sprache.
func NormLang(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if i := strings.IndexAny(l, "_-.@"); i >= 0 {
		l = l[:i]
	}
	for _, x := range Langs {
		if l == x[0] {
			return l
		}
	}
	return ""
}

// SetLang wählt die Sprache: "en…" = Englisch, "fr…" = Französisch usw., alles andere = Deutsch.
func SetLang(l string) {
	Lang = NormLang(l)
	if Lang == "" {
		Lang = "de"
	}
	English = Lang != "de"
}

// N markiert einen Text, der unverändert (deutsch) gespeichert wird – etwa in signierten
// Zertifikatsdaten – und erst bei der Anzeige mit TE übersetzt wird. Der Übersetzungstest erfasst ihn.
func N(s string) string { return s }

// T übersetzt einen festen Text bzw. eine Formatvorlage.
func T(s string) string {
	if !English || s == "" {
		return s
	}
	return tlang(Lang, s)
}

func tlang(lang, s string) string {
	if e, ok := en[s]; ok {
		return other(lang, e)
	}
	// führende/abschließende Zeilenumbrüche und Leerzeichen gehören nicht zum Schlüssel
	core := strings.TrimSpace(s)
	if core != s && core != "" {
		if e, ok := en[core]; ok {
			i := strings.Index(s, core)
			return s[:i] + other(lang, e) + s[i+len(core):]
		}
	}
	if m := colored.FindStringSubmatch(s); m != nil {
		return m[1] + tlang(lang, m[2]) + m[3]
	}
	return s
}

// colored: Text, der als Ganzes eingefärbt ist – übersetzt wird, was zwischen den Farbzeichen steht.
var colored = regexp.MustCompile(`(?s)^((?:\x1b\[[0-9;]*m)+)([^\x1b]+)((?:\x1b\[0m)+)$`)

// other übersetzt einen englischen Text in eine weitere Sprache (sonst bleibt er englisch).
func other(lang, e string) string {
	if lang == "en" {
		return e
	}
	if x, ok := others[lang][e]; ok {
		return x
	}
	return e
}

// kept sind Angaben des Nutzers (Pfade, Namen), die in Meldungen unverändert bleiben.
var (
	keptMu sync.RWMutex
	kept   map[string]bool
)

// Keep merkt sich die Angaben eines Befehls. Ein Ordner „gerettet“ darf im englischen fpt nicht „recovered“ heißen,
// sonst sucht man seine Dateien am falschen Ort.
func Keep(args ...string) {
	m := map[string]bool{}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			i := strings.IndexByte(a, '=')
			if i < 0 {
				continue
			}
			a = a[i+1:]
		}
		if a != "" {
			m[a] = true
		}
	}
	keptMu.Lock()
	kept = m
	keptMu.Unlock()
}

func isKept(s string) bool {
	keptMu.RLock()
	defer keptMu.RUnlock()
	return kept[s]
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
			if isKept(x) {
				out[i] = x
				continue
			}
			out[i] = TE(x)
		case error:
			out[i] = TE(x.Error())
		default:
			out[i] = v
		}
	}
	return out
}

// TList übersetzt jeden Eintrag und verbindet sie mit Komma.
func TList(l []string) string {
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = TE(s)
	}
	return strings.Join(out, ", ")
}

// Tf ist fmt.Sprintf mit übersetzter Vorlage und übersetzten Argumenten.
func Tf(format string, a ...interface{}) string {
	return fmt.Sprintf(T(format), targs(a)...)
}

type pattern struct {
	re     *regexp.Regexp
	greedy *regexp.Regexp // dieselbe Vorlage mit gierigen Platzhaltern – zweite Lesart bei Klammern u. Ä.
	prefix string         // fester Anfang – schneller Vorfilter vor dem regulären Ausdruck
	tmpl   []tmplPart
	lit    int
}

type tmplPart struct {
	text  string
	group int // >0: Platzhalter für Gruppe group
}

var (
	patMu sync.Mutex
	pats  = map[string][]pattern{} // je Sprache
)

var verbRE = regexp.MustCompile(`%(\[(\d+)\])?[-+# 0]*[\d.*]*[a-zA-Z%]`)

func compilePatterns(lang string) []pattern {
	var pats []pattern
	for de, e := range en {
		e = other(lang, e)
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
		g, _ := regexp.Compile("(?s)" + strings.ReplaceAll(re.String(), "(.*?)", "(.*)"))
		p := pattern{re: r, greedy: g, lit: lit}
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
	return pats
}

func patternsFor(lang string) []pattern {
	patMu.Lock()
	defer patMu.Unlock()
	p, ok := pats[lang]
	if !ok {
		p = compilePatterns(lang)
		pats[lang] = p
	}
	return p
}

// TE übersetzt eine fertig zusammengesetzte Meldung (z. B. Fehlertext) anhand der
// Formatvorlagen im Wörterbuch; eingebettete Teilmeldungen werden mitübersetzt.
func TE(msg string) string {
	if !English || msg == "" {
		return msg
	}
	return te(Lang, msg, 0)
}

// TEFor übersetzt wie TE, aber für eine ausdrücklich gewählte Sprache statt der Prozesseinstellung –
// für Antworten der Oberfläche an einen Browser, der eine andere Sprache als der Server anzeigt.
func TEFor(lang, msg string) string {
	lang = NormLang(lang)
	if lang == "" || lang == "de" || msg == "" {
		return msg
	}
	return te(lang, msg, 0)
}

// TFor übersetzt wie T, aber für eine ausdrücklich gewählte Sprache.
func TFor(lang, s string) string {
	lang = NormLang(lang)
	if lang == "" || lang == "de" || s == "" {
		return s
	}
	return tlang(lang, s)
}

func te(lang, msg string, depth int) string {
	if depth > 0 && isKept(msg) { // Platzhalter mit einer Angabe des Nutzers
		return msg
	}
	if e, ok := en[msg]; ok {
		return other(lang, e)
	}
	if depth > 4 {
		return msg
	}
	if m := colored.FindStringSubmatch(msg); m != nil {
		return m[1] + te(lang, m[2], depth+1) + m[3]
	}
	for _, p := range patternsFor(lang) {
		if !strings.HasPrefix(msg, p.prefix) {
			continue
		}
		m := p.re.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		// Kurze (nicht gierige) Platzhalter teilen „Nullen (1 Durchgang) (zero)“ an der ersten
		// Klammer. Passt die gierige Lesart besser zu bekannten Texten, gilt sie.
		if p.greedy != nil {
			if g := p.greedy.FindStringSubmatch(msg); g != nil && known(g) > known(m) {
				m = g
			}
		}
		var b strings.Builder
		for _, t := range p.tmpl {
			if t.group == 0 {
				b.WriteString(t.text)
			} else if t.group < len(m) {
				b.WriteString(te(lang, m[t.group], depth+1))
			}
		}
		return b.String()
	}
	return msg
}

// known bewertet eine Lesart: Platzhalterwerte, die genau im Wörterbuch stehen, zählen
// plus; Werte mit unausgeglichenen Klammern („1 Durchgang) (zero“) zählen minus.
func known(m []string) int {
	n := 0
	for _, a := range m[1:] {
		if _, ok := en[a]; ok {
			n += 2
		}
		d, bad := 0, false
		for _, c := range a {
			switch c {
			case '(':
				d++
			case ')':
				d--
				bad = bad || d < 0
			}
		}
		if bad || d != 0 {
			n -= 3
		}
	}
	return n
}
