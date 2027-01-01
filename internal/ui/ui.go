// Package ui enthält Terminal-Hilfen: Farben, Fortschrittsanzeige,
// Sicherheitsabfragen, Tabellen und Größenformatierung.
package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	colorEnabled = detectColor()
	// AssumeYes überspringt einfache Ja/Nein-Abfragen (nicht die Systemplatten-Sperre).
	AssumeYes bool
	// Quiet unterdrückt Fortschrittsausgaben.
	Quiet bool
	stdin = bufio.NewReader(os.Stdin)
	outMu sync.Mutex
)

func detectColor() bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	fi, err := os.Stdout.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	return enableVT()
}

// SetColor schaltet Farben explizit an/aus.
func SetColor(on bool) { colorEnabled = on }

func wrap(code, s string) string {
	if !colorEnabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func Red(s string) string    { return wrap("31;1", s) }
func Green(s string) string  { return wrap("32;1", s) }
func Yellow(s string) string { return wrap("33;1", s) }
func Blue(s string) string   { return wrap("34;1", s) }
func Cyan(s string) string   { return wrap("36", s) }
func Bold(s string) string   { return wrap("1", s) }
func Dim(s string) string    { return wrap("2", s) }

// Printf schreibt threadsicher auf stdout.
// Vorlage und feste Texte werden bei --lang en übersetzt.
func Printf(format string, a ...interface{}) { printRaw(T(format), targs(a)...) }

func printRaw(format string, a ...interface{}) {
	outMu.Lock()
	defer outMu.Unlock()
	fmt.Printf(format, a...)
}

// Println gibt Texte (übersetzt) mit Zeilenumbruch aus.
func Println(a ...interface{}) { printRaw("%s", fmt.Sprintln(targs(a)...)) }

// MessagesToStderr: Bei --json gehört stdout allein dem Ergebnis. Hinweise dazwischen machen es
// unlesbar (die Oberfläche zeigte bei verschlüsselten Laufwerken deshalb 0 Dateien).
var MessagesToStderr bool

// onMessage sieht jede Meldung (✔ ⚠ » ✖, ohne Farbe) in der eingestellten Sprache mit; outMu gehört dazu.
var onMessage func(mark, text string)

// OnMessage lässt fn jede Meldung mitlesen, etwa für den Bericht über einen Auftrag. fn darf selbst nichts ausgeben.
// Geliefert wird, was vorher eingestellt war.
func OnMessage(fn func(mark, text string)) (old func(mark, text string)) {
	outMu.Lock()
	defer outMu.Unlock()
	old, onMessage = onMessage, fn
	return old
}

func tap(mark, format string, a []interface{}) {
	if onMessage != nil {
		onMessage(mark, fmt.Sprintf(T(format), targs(a)...))
	}
}

func message(mark string, color func(string) string, format string, a []interface{}) {
	outMu.Lock()
	defer outMu.Unlock()
	tap(mark, format, a)
	w := os.Stdout
	if MessagesToStderr {
		w = os.Stderr
	}
	fmt.Fprintf(w, color(mark+" ")+T(format)+"\n", targs(a)...)
}

func Info(format string, a ...interface{}) { message("»", Cyan, format, a) }
func OK(format string, a ...interface{})   { message("✔", Green, format, a) }
func Warn(format string, a ...interface{}) { message("⚠", Yellow, format, a) }
func Err(format string, a ...interface{}) {
	outMu.Lock()
	defer outMu.Unlock()
	tap("✖", format, a)
	fmt.Fprintf(os.Stderr, Red("✖ ")+T(format)+"\n", targs(a)...)
}

// Header gibt eine Abschnittsüberschrift aus.
func Header(title string) {
	title = TE(title)
	line := strings.Repeat("─", len([]rune(title))+4)
	printRaw("\n%s\n%s\n%s\n", Blue(line), Bold("  "+title), Blue(line))
}

// InputClosed: die Standardeingabe ist zu Ende (z. B. /dev/null, Pipe geschlossen).
var InputClosed bool

// ResetInput liest ab jetzt vom aktuellen os.Stdin.
func ResetInput() { stdin = bufio.NewReader(os.Stdin) }

// ReadLine liest eine Zeile von stdin.
func ReadLine(prompt string) string {
	printRaw("%s", T(prompt))
	s, err := stdin.ReadString('\n')
	if err != nil && s == "" {
		InputClosed = true
	}
	return strings.TrimSpace(s)
}

// Ask fragt mit Vorgabewert.
func Ask(prompt, def string) string {
	p := T(prompt)
	if def != "" {
		p += " [" + def + "]"
	}
	s := ReadLine(p + ": ")
	if s == "" {
		return def
	}
	return s
}

// Confirm stellt eine Ja/Nein-Frage.
func Confirm(prompt string) bool {
	if AssumeYes {
		return true
	}
	yn := " [j/N]: "
	if English {
		yn = " [y/N]: "
	}
	s := strings.ToLower(ReadLine(T(prompt) + yn))
	return s == "j" || s == "ja" || s == "y" || s == "yes"
}

// ---------- Größen und Zeiten ----------

// Bytes formatiert eine Byte-Anzahl (SI, wie Hersteller-Angaben) mit IEC in Klammern.
func Bytes(n int64) string {
	return SI(n)
}

// SI formatiert dezimal (1 GB = 10^9).
func SI(n int64) string {
	f := float64(n)
	units := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

// IEC formatiert binär (1 GiB = 2^30).
func IEC(n int64) string {
	f := float64(n)
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

// ParseSize liest Angaben wie 512, 4k, 1M, 2GiB, 10G, 1.5T.
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, fmt.Errorf("leere Größenangabe")
	}
	mult := int64(1)
	type suf struct {
		s string
		m int64
	}
	sufs := []suf{
		{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"TIB", 1 << 40},
		{"KB", 1000}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12},
		{"K", 1 << 10}, {"M", 1 << 20}, {"G", 1 << 30}, {"T", 1 << 40},
		{"S", 512}, {"B", 1},
	}
	for _, x := range sufs {
		if strings.HasSuffix(s, x.s) {
			mult = x.m
			s = strings.TrimSpace(strings.TrimSuffix(s, x.s))
			break
		}
	}
	if strings.HasPrefix(s, "0X") {
		v, err := strconv.ParseInt(s[2:], 16, 64)
		return v * mult, err
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("ungültige Größe %q", s)
	}
	return int64(f * float64(mult)), nil
}

// Duration formatiert eine Dauer kompakt.
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d.Seconds())
	h, m, sec := s/3600, (s%3600)/60, s%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, m, sec)
	}
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, sec)
	}
	return fmt.Sprintf("%ds", sec)
}

// ---------- Tabellen ----------

// rawMark kennzeichnet Tabellenzellen, die nie übersetzt werden (Namen).
const rawMark = "\x00"

// Raw markiert einen Tabellenwert als Eigenname: Table übersetzt ihn nicht.
func Raw(s string) string { return rawMark + s }

// Table druckt eine einfache ausgerichtete Tabelle.
func Table(w io.Writer, header []string, rows [][]string) {
	unraw := func(c string) (string, bool) {
		if strings.HasPrefix(c, rawMark) {
			return c[len(rawMark):], true
		}
		return c, false
	}
	{
		tr := make([][]string, len(rows))
		for i, r := range rows {
			tr[i] = make([]string, len(r))
			for j, c := range r {
				v, raw := unraw(c)
				if English && !raw {
					v = T(v)
				}
				tr[i][j] = v
			}
		}
		rows = tr
	}
	if English {
		h := make([]string, len(header))
		for i, c := range header {
			h[i] = T(c)
		}
		header = h
	}
	widths := make([]int, len(header))
	for i, h := range header {
		widths[i] = len([]rune(h))
	}
	for _, r := range rows {
		for i, c := range r {
			if i < len(widths) && len([]rune(stripANSI(c))) > widths[i] {
				widths[i] = len([]rune(stripANSI(c)))
			}
		}
	}
	pr := func(cells []string, bold bool) {
		var b strings.Builder
		for i, c := range cells {
			if i >= len(widths) {
				break
			}
			pad := widths[i] - len([]rune(stripANSI(c)))
			if bold {
				c = Bold(c)
			}
			b.WriteString(c)
			if i < len(cells)-1 {
				b.WriteString(strings.Repeat(" ", pad+2))
			}
		}
		fmt.Fprintln(w, b.String())
	}
	pr(header, true)
	total := 0
	for _, x := range widths {
		total += x + 2
	}
	fmt.Fprintln(w, Dim(strings.Repeat("─", total)))
	for _, r := range rows {
		pr(r, false)
	}
}

func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	in := false
	for _, r := range s {
		if r == 0x1b {
			in = true
			continue
		}
		if in {
			if r == 'm' {
				in = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
