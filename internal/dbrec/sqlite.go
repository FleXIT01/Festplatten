// Package dbrec rettet Inhalte aus beschädigten Datenbank- und Postfachdateien ohne Fremdbibliotheken.
// SQLite wird seitenweise ausgelesen (auch bei zerstörtem Schema/Freelist): Jede Tabellen-B-Baum-
// Blattseite wird geparst und ihre Datensätze als Zeilen ausgegeben – so lassen sich Reste retten,
// die ein normaler Treiber wegen Prüfsummen-/Strukturfehlern ablehnt.
package dbrec

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// Row ist ein geretteter Datensatz (eine Zelle einer Tabellen-Blattseite).
type Row struct {
	RowID  int64
	Page   int
	Values []string
}

// SQLiteResult fasst die Rettung zusammen.
type SQLiteResult struct {
	PageSize int
	Pages    int
	Rows     []Row
	Tables   map[string]int // Schema-Namen → Rootpage (soweit lesbar)
}

// uvarint liest einen SQLite-Varint (big-endian, bis 9 Byte).
func uvarint(b []byte) (int64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			v = v<<8 | uint64(b[i])
			return int64(v), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return int64(v), i + 1
		}
	}
	return 0, 0
}

// RecoverSQLite liest so viele Datensätze wie möglich aus path.
func RecoverSQLite(path string, maxRows int) (*SQLiteResult, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return recoverSQLite(b, maxRows)
}

// recoverSQLite wertet den Dateiinhalt aus (getrennt für Fuzz-Tests).
func recoverSQLite(b []byte, maxRows int) (*SQLiteResult, error) {
	if len(b) < 100 || string(b[:16]) != "SQLite format 3\x00" {
		return nil, errors.New("keine SQLite-Datenbank (Signatur fehlt)")
	}
	ps := int(b[16])<<8 | int(b[17])
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		return nil, fmt.Errorf("unplausible Seitengröße %d", ps)
	}
	res := &SQLiteResult{PageSize: ps, Tables: map[string]int{}}
	res.Pages = len(b) / ps
	if maxRows <= 0 {
		maxRows = 1 << 30
	}
	for pg := 0; pg < res.Pages && len(res.Rows) < maxRows; pg++ {
		off := pg * ps
		hdr := off
		if pg == 0 {
			hdr = off + 100 // Seite 1: Dateikopf voransgestellt
		}
		if hdr+8 > len(b) {
			break
		}
		if b[hdr] != 0x0D { // nur Tabellen-Blattseiten (Daten)
			continue
		}
		nCells := int(b[hdr+3])<<8 | int(b[hdr+4])
		cpOff := hdr + 8
		for c := 0; c < nCells && len(res.Rows) < maxRows; c++ {
			if cpOff+2 > len(b) {
				break
			}
			cp := off + (int(b[cpOff])<<8 | int(b[cpOff+1]))
			cpOff += 2
			if cp < 0 || cp >= len(b) {
				continue
			}
			if row, ok := parseCell(b, cp, pg); ok {
				res.Rows = append(res.Rows, row)
			}
		}
	}
	// Schema aus sqlite_master (Seite 1) grob mitnehmen, wenn lesbar
	for _, r := range res.Rows {
		if r.Page == 0 && len(r.Values) >= 4 && (r.Values[0] == "table" || r.Values[0] == "index") {
			if rp, err := strconv.Atoi(r.Values[3]); err == nil {
				res.Tables[r.Values[1]] = rp
			}
		}
	}
	return res, nil
}

// parseCell liest eine Tabellen-Blattzelle: Payload-Länge, RowID, Record-Header (Serial-Typen), Werte.
func parseCell(b []byte, cp, page int) (Row, bool) {
	p := cp
	payLen, n := uvarint(b[p:])
	if n == 0 || payLen <= 0 || payLen > int64(len(b)) {
		return Row{}, false
	}
	p += n
	rowID, n := uvarint(b[p:])
	if n == 0 {
		return Row{}, false
	}
	p += n
	// Overflow ignorieren wir: nur den auf der Seite liegenden Teil lesen
	end := p + int(payLen)
	if end > len(b) {
		end = len(b)
	}
	hdrLen, n := uvarint(b[p:])
	if n == 0 || hdrLen <= 0 || hdrLen > int64(len(b)-p) {
		return Row{}, false
	}
	types := []int64{}
	hp := p + n
	for hp < p+int(hdrLen) {
		t, m := uvarint(b[hp:])
		if m == 0 {
			break
		}
		types = append(types, t)
		hp += m
	}
	dp := p + int(hdrLen)
	row := Row{RowID: rowID, Page: page}
	for _, t := range types {
		v, adv := serialValue(b, dp, end, t)
		row.Values = append(row.Values, v)
		dp += adv
		if dp > end {
			break
		}
	}
	if len(row.Values) == 0 {
		return Row{}, false
	}
	return row, true
}

func serialValue(b []byte, p, end int, t int64) (string, int) {
	rd := func(n int) []byte {
		// n < 0: auf 32-Bit übergelaufene Längenangabe aus einer beschädigten Zelle
		if n < 0 || p < 0 || n > end-p || n > len(b)-p {
			return nil
		}
		return b[p : p+n]
	}
	// Längen aus dem Datensatzkopf vor der Umwandlung in int begrenzen (32-Bit-Überlauf)
	if t >= 12 && (t-12)/2 > int64(len(b)) {
		return "?", 0
	}
	switch {
	case t == 0:
		return "", 0
	case t == 1:
		if d := rd(1); d != nil {
			return strconv.FormatInt(int64(int8(d[0])), 10), 1
		}
	case t >= 2 && t <= 6:
		sizes := map[int64]int{2: 2, 3: 3, 4: 4, 5: 6, 6: 8}
		n := sizes[t]
		if d := rd(n); d != nil {
			var v int64
			for _, c := range d {
				v = v<<8 | int64(c)
			}
			// Vorzeichen
			if d[0]&0x80 != 0 {
				v -= 1 << (uint(n) * 8)
			}
			return strconv.FormatInt(v, 10), n
		}
	case t == 7:
		if d := rd(8); d != nil {
			var u uint64
			for _, c := range d {
				u = u<<8 | uint64(c)
			}
			return strconv.FormatFloat(math.Float64frombits(u), 'g', -1, 64), 8
		}
	case t == 8:
		return "0", 0
	case t == 9:
		return "1", 0
	case t >= 12 && t%2 == 0: // BLOB
		n := int((t - 12) / 2)
		if d := rd(n); d != nil || n == 0 {
			return fmt.Sprintf("<blob %d B>", n), n
		}
	case t >= 13 && t%2 == 1: // TEXT
		n := int((t - 13) / 2)
		if d := rd(n); d != nil || n == 0 {
			return printable(d), n
		}
	}
	return "?", 0
}

func printable(b []byte) string {
	s := strings.ToValidUTF8(string(b), "?")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return ' '
		}
		return r
	}, s)
	return s
}
