package carve

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Eigene Signaturen (W2): Nutzer können seltene oder firmeneigene Formate selbst beschreiben.
// Jede Zeile einer Signaturdatei:
//
//	endung : Name : HEX-Signatur [ : Offset ] [ : MaxMB ] [ : HEX-Endsignatur ]
//
// Beispiel:  myfmt : Mein Format : 4D594659 : 0 : 50 : endfmt
// Zeilen mit # am Anfang sind Kommentare. Die Länge wird – wenn keine Endsignatur angegeben ist –
// bis zur nächsten bekannten Signatur bzw. bis MaxMB gelesen.

// ParseCustom liest Signaturen aus r und liefert zusätzliche Formate.
func ParseCustom(r io.Reader) ([]Format, error) {
	var out []Format
	sc := bufio.NewScanner(r)
	ln := 0
	for sc.Scan() {
		ln++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if len(parts) < 3 {
			return nil, fmt.Errorf("Zeile %d: mindestens endung:name:hex nötig", ln)
		}
		magic, err := hex.DecodeString(strings.ReplaceAll(parts[2], " ", ""))
		if err != nil || len(magic) == 0 {
			return nil, fmt.Errorf("Zeile %d: ungültige Hex-Signatur %q", ln, parts[2])
		}
		f := Format{Ext: parts[0], Name: parts[1], Group: "Eigene", Magic: magic, Max: 100 << 20}
		if len(parts) > 3 && parts[3] != "" {
			at, err := strconv.Atoi(parts[3])
			if err != nil || at < 0 {
				return nil, fmt.Errorf("Zeile %d: ungültiger Offset %q", ln, parts[3])
			}
			f.MagicAt = at
		}
		if len(parts) > 4 && parts[4] != "" {
			mb, err := strconv.ParseInt(parts[4], 10, 64)
			if err != nil || mb <= 0 {
				return nil, fmt.Errorf("Zeile %d: ungültige MaxMB %q", ln, parts[4])
			}
			f.Max = mb << 20
		}
		var trailer []byte
		if len(parts) > 5 && parts[5] != "" {
			trailer, _ = hex.DecodeString(strings.ReplaceAll(parts[5], " ", ""))
			if len(trailer) == 0 {
				trailer = []byte(parts[5]) // auch Text als Endsignatur erlauben
			}
		}
		ext := f.Ext
		tr := trailer
		f.Length = func(rd Reader, off, max int64) (int64, string) {
			if len(tr) > 0 {
				end := scanFor(rd, off+int64(len(magic)), max, tr, false, nil)
				if end <= 0 {
					return 0, ""
				}
				return int64(len(magic)) + end, ext
			}
			l := untilNextHeader(rd, off, max, nil)
			if l < int64(len(magic)) {
				return 0, ""
			}
			return l, ext
		}
		out = append(out, f)
	}
	return out, sc.Err()
}
