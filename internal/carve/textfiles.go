package carve

import (
	"bytes"
	"strings"
)

// Textdateien ohne Längenangabe: Webseiten, SVG, E-Mails, Kontakte, Kalender. Ihr Ende ist das passende Schlusszeichen
// oder dort, wo der Text aufhört.

// textEnd liefert, wie weit ab off Text steht. Steuerzeichen kommen darin nicht vor, in anderen Daten fast sofort.
func textEnd(r Reader, off, max int64) int64 {
	const chunk = 64 << 10
	for p := int64(0); p < max; p += chunk {
		b := rd(r, off+p, int(min64(chunk, max-p)))
		for i, c := range b {
			if c < ' ' && c != '\n' && c != '\r' && c != '\t' && c != '\f' && c != 0x1B || c == 0x7F {
				return p + int64(i)
			}
		}
		if int64(len(b)) < min64(chunk, max-p) {
			return p + int64(len(b))
		}
	}
	return max
}

// wholeLines kürzt auf ganze Zeilen, wenn hinter dem Text keine Nullen stehen: Dann gehören die letzten Zeichen
// womöglich schon zu fremden Daten.
func wholeLines(r Reader, off, n int64) int64 {
	if b := rd(r, off+n, 1); len(b) == 0 || b[0] == 0 {
		return n
	}
	from := n - min64(n, 64<<10)
	if i := bytes.LastIndexByte(rd(r, off+from, int(n-from)), '\n'); i >= 0 {
		return from + int64(i) + 1
	}
	return n
}

// closing sucht das Schlusszeichen (klein geschrieben) im Text und nimmt den Zeilenumbruch dahinter mit; 0 = keines.
func closing(r Reader, off, n int64, tag string) int64 {
	const chunk = 1 << 20
	for p := int64(0); p < n; p += chunk - 64 {
		b := rd(r, off+p, int(min64(chunk, n-p)))
		if i := bytes.Index(lowerASCII(b), []byte(tag)); i >= 0 {
			e := p + int64(i+len(tag))
			for _, c := range rd(r, off+e, int(min64(2, n-e))) {
				if c != '\r' && c != '\n' {
					break
				}
				if e++; c == '\n' {
					break
				}
			}
			return e
		}
		if len(b) < chunk {
			break
		}
	}
	return 0
}

// lowerASCII macht A–Z klein und lässt alles andere stehen; bytes.ToLower verschiebt bei Nicht-Text die Stellen.
func lowerASCII(b []byte) []byte {
	out := append([]byte(nil), b...)
	for i, c := range out {
		if c >= 'A' && c <= 'Z' {
			out[i] = c + 'a' - 'A'
		}
	}
	return out
}

func htmlLen(r Reader, off, max int64) (int64, string) {
	n := textEnd(r, off, max)
	if e := closing(r, off, n, "</html>"); e > 0 {
		return e, ""
	}
	if n < 200 {
		return 0, ""
	}
	return wholeLines(r, off, n), ""
}

// xmlLen nimmt nur XML, das für sich eine Datei ist, die jemand sucht. Programme und Betriebssysteme haben tausende
// andere.
func xmlLen(r Reader, off, max int64) (int64, string) {
	head := lowerASCII(rd(r, off, 4096))
	first, kind := len(head), ""
	for _, k := range []string{"svg", "gpx", "kml", "musicxml", "fictionbook"} {
		tag := "<" + k
		if k == "musicxml" {
			tag = "<score-partwise"
		}
		if i := bytes.Index(head, []byte(tag)); i >= 0 && i < first {
			first, kind = i, k
		}
	}
	if kind == "" {
		return 0, ""
	}
	tag := map[string]string{"musicxml": "score-partwise"}[kind]
	if tag == "" {
		tag = kind
	}
	if kind == "fictionbook" {
		kind = "fb2"
	}
	return closing(r, off, textEnd(r, off, max), "</"+tag+">"), kind
}

// emlLen: eine E-Mail, wie Thunderbird oder ein Server sie speichert. Am Anfang müssen Kopfzeilen stehen, darunter
// Absender und Datum oder Betreff.
func emlLen(r Reader, off, max int64) (int64, string) {
	head := string(rd(r, off, 64<<10))
	seen := map[string]bool{}
	for i, line := range strings.SplitN(head, "\n", 400) {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			break
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		c := strings.IndexByte(line, ':')
		if c < 1 || strings.IndexFunc(line[:c], func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
			if i < 3 {
				return 0, ""
			}
			break
		}
		seen[strings.ToLower(line[:c])] = true
	}
	if !seen["from"] || !seen["date"] && !seen["subject"] {
		return 0, ""
	}
	return wholeLines(r, off, textEnd(r, off, max)), ""
}

// cardLen: Kontakte und Kalender. Mehrere Einträge hintereinander sind eine Datei.
func cardLen(kind string) func(Reader, int64, int64) (int64, string) {
	begin, end := []byte("BEGIN:"+kind), "end:"+strings.ToLower(kind)
	return func(r Reader, off, max int64) (int64, string) {
		text := textEnd(r, off, max)
		n := int64(0)
		for n < text && bytes.HasPrefix(rd(r, off+n, len(begin)), begin) {
			e := closing(r, off+n, text-n, end)
			if e == 0 {
				break
			}
			n += e
		}
		return n, ""
	}
}
