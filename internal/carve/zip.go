package carve

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"io"
)

var le = binary.LittleEndian

// zipLen: Länge und Art eines ZIP-Archivs.
func zipLen(r Reader, off, max int64) (int64, string) {
	l, _ := zipSpan(r, off, max)
	if l <= 0 {
		return 0, ""
	}
	return l, zipKind(rd(r, off, int(min64(l, 1<<20)))) // nur im Archiv selbst nachsehen, nicht in der Datei dahinter
}

// zipSpan läuft die Einträge eines ZIP-Archivs (auch docx/xlsx/odt/jar/apk/epub) ab: lokale
// Köpfe samt Daten, zentrales Verzeichnis, Verzeichnis-Ende. Früher wurde nach dem ersten
// „Verzeichnis-Ende“ irgendwo dahinter gesucht (bis 4 GiB): Bei beschädigten Archiven las das
// riesige Bereiche und lieferte fremde Daten, bei eingebetteten ZIPs ein zu frühes Ende.
// Bricht die Struktur ab, endet die Datei nach dem letzten vollständigen Eintrag.
func zipSpan(r Reader, off, max int64) (int64, string) {
	kind := ""
	end := off + max
	pos, good := off, off
walk:
	for i := 0; i < 1<<20 && pos < end; i++ {
		h := rd(r, pos, 46)
		if len(h) < 4 || h[0] != 'P' || h[1] != 'K' {
			break
		}
		switch string(h[2:4]) {
		case "\x03\x04": // lokaler Kopf
			if len(h) < 30 {
				break walk
			}
			good = pos
			flags, method := le.Uint16(h[6:]), le.Uint16(h[8:])
			csz, usz := int64(le.Uint32(h[18:])), le.Uint32(h[22:])
			nl, el := int64(le.Uint16(h[26:])), int64(le.Uint16(h[28:]))
			data := pos + 30 + nl + el
			if csz == 0xFFFFFFFF || usz == 0xFFFFFFFF { // ZIP64: Größen im Zusatzfeld
				csz = zip64Size(rd(r, pos+30+nl, int(el)), usz == 0xFFFFFFFF, csz == 0xFFFFFFFF, csz)
				if csz < 0 {
					return zipFallback(r, off, pos, end, good, kind)
				}
			}
			if flags&8 == 0 {
				pos = data + csz
				continue
			}
			// Größen stehen erst hinter den Daten (Datenbeschreibung)
			switch {
			case method == 8:
				n := inflatedLen(r, data, end)
				if n < 0 {
					break walk // Daten beschädigt
				}
				pos = data + n
			case csz > 0:
				pos = data + csz
			case method == 0:
				n := storedLen(r, data, end)
				if n < 0 {
					break walk
				}
				pos = data + n
			default: // andere Kompression mit nachgestellter Größe: wie früher suchen
				return zipFallback(r, off, pos, end, good, kind)
			}
			if pos = skipDescriptor(r, pos); pos < 0 {
				return zipFallback(r, off, data, end, good, kind)
			}
		case "\x01\x02": // zentrales Verzeichnis
			if len(h) < 46 {
				break walk
			}
			good = pos
			pos += 46 + int64(le.Uint16(h[28:])) + int64(le.Uint16(h[30:])) + int64(le.Uint16(h[32:]))
		case "\x05\x06": // Verzeichnis-Ende
			e := rd(r, pos, 22)
			if len(e) < 22 {
				break walk
			}
			if l := pos + 22 + int64(le.Uint16(e[20:])) - off; l <= max {
				return l, kind
			}
			return 0, ""
		case "\x06\x06": // ZIP64-Verzeichnis-Ende
			if len(h) < 12 {
				break walk
			}
			good = pos
			pos += 12 + int64(le.Uint64(h[4:]))
		case "\x06\x07": // ZIP64-Verweis
			good = pos
			pos += 20
		case "\x05\x05": // digitale Signatur
			good = pos
			pos += 6 + int64(le.Uint16(h[4:]))
		case "\x07\x08": // alleinstehende Datenbeschreibung
			good = pos
			pos += 16
		default:
			break walk // unbekannt: Struktur endet hier
		}
		if pos < good { // Überlauf
			break
		}
	}
	// Kein Verzeichnis-Ende erreicht: beschädigtes Archiv. Ende nach dem letzten Eintrag, der
	// vollständig vor einer gültigen Struktur lag (für Reparaturwerkzeuge).
	if good > off {
		return good - off, kind
	}
	return 0, ""
}

// zipFallback: Eintrag lässt sich nicht ablaufen (z. B. andere Kompression mit nachgestellter
// Größe) – wie früher ab hier nach dem Verzeichnis-Ende suchen.
func zipFallback(r Reader, off, pos, end, good int64, kind string) (int64, string) {
	if e := zipScanEnd(r, pos, end); e > 0 {
		return e - off, kind
	}
	if good > off {
		return good - off, kind
	}
	return 0, ""
}

func zip64Size(extra []byte, hasU, hasC bool, csz int64) int64 {
	for len(extra) >= 4 {
		id, n := le.Uint16(extra), int(le.Uint16(extra[2:]))
		if 4+n > len(extra) {
			return -1
		}
		if id == 1 {
			f := extra[4 : 4+n]
			if hasU {
				if len(f) < 8 {
					return -1
				}
				f = f[8:]
			}
			if !hasC {
				return csz
			}
			if len(f) < 8 {
				return -1
			}
			return int64(le.Uint64(f))
		}
		extra = extra[4+n:]
	}
	return -1
}

// inflatedLen dekomprimiert ab pos und liefert die Länge der Deflate-Daten (-1: ungültig).
func inflatedLen(r Reader, pos, end int64) int64 {
	cr := &countReader{r: r, pos: pos, end: end}
	br := bufio.NewReaderSize(cr, 256<<10)
	fr := flate.NewReader(br) // bufio.Reader ist ein io.ByteReader: flate liest nicht über das Ende hinaus
	if _, err := io.Copy(io.Discard, fr); err != nil {
		return -1
	}
	return cr.pos - pos - int64(br.Buffered())
}

// storedLen: unkomprimierte Daten mit nachgestellter Größe – die Datenbeschreibung suchen, deren
// Größenfeld genau zum Abstand passt (-1: keine).
func storedLen(r Reader, data, end int64) int64 {
	const chunk = 1 << 20
	sig := []byte("PK\x07\x08")
	for p := data; p < end; p += chunk - 24 {
		b := rd(r, p, chunk)
		if len(b) < 24 {
			return -1
		}
		for from := 0; ; {
			i := bytes.Index(b[from:], sig)
			if i < 0 || from+i+24 > len(b) {
				break
			}
			q := from + i
			n := p + int64(q) - data
			if int64(le.Uint32(b[q+8:])) == n || int64(le.Uint64(b[q+8:])) == n {
				return n
			}
			from = q + 1
		}
		if int64(len(b)) < chunk {
			return -1
		}
	}
	return -1
}

// skipDescriptor überspringt die Datenbeschreibung hinter den Daten (mit/ohne Signatur, 32/64 Bit).
func skipDescriptor(r Reader, pos int64) int64 {
	b := rd(r, pos, 28)
	sig := len(b) >= 4 && string(b[:4]) == "PK\x07\x08"
	cands := []int64{12, 20}
	if sig {
		cands = []int64{16, 24}
	}
	for _, n := range cands {
		if int64(len(b)) >= n+4 && b[n] == 'P' && b[n+1] == 'K' && zipSig(b[n+2:n+4]) {
			return pos + n
		}
	}
	return -1
}

func zipSig(s []byte) bool {
	switch string(s) {
	case "\x03\x04", "\x01\x02", "\x05\x06", "\x06\x06", "\x06\x07", "\x05\x05":
		return true
	}
	return false
}
