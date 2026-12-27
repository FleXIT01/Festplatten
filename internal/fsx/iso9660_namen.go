package fsx

// Lange Namen auf CDs: Rock Ridge (Linux, Zusatzfelder hinter den Einträgen) und Joliet
// (Windows, eigener Verzeichnisbaum in UTF-16).

import (
	"bytes"
	"strings"
	"unicode/utf16"
)

// isoExtra ist, was Rock Ridge zu einem Eintrag sagt.
type isoExtra struct {
	name      string
	link      string // Ziel einer Verknüpfung
	mode      uint32 // Unix-Art und Rechte
	child     uint32 // Stelle eines verlegten Ordners
	relocated bool   // Eintrag am Ablageplatz verlegter Ordner – dort nicht zeigen
	nameOpen  bool   // der Name geht im nächsten NM-Feld weiter
	linkOpen  bool   // der letzte Teil des Ziels geht weiter
}

// chooseNames entscheidet, woher die Namen kommen: Rock Ridge vor Joliet vor der Grundform.
func (f *ISO9660) chooseNames() {
	first := f.part(f.root.lba, 0, isoSector)
	if dot, ok := parseISORecord(first); ok {
		s := dot.system
		if len(s) >= 7 && string(s[:2]) == "SP" && s[4] == 0xBE && s[5] == 0xEF {
			f.rockRidge, f.skip = true, int(s[6])
			return
		}
	}
	svd := make([]byte, isoSector)
	for n := int64(17); n < 64; n++ {
		if _, err := f.r.ReadAt(svd, f.off+n*isoSector); err != nil || string(svd[1:6]) != "CD001" || svd[0] == 255 {
			return
		}
		escape := string(svd[88:91])
		if svd[0] == 2 && (escape == "%/@" || escape == "%/C" || escape == "%/E") {
			if root, ok := parseISORecord(svd[156:190]); ok && root.flags&isoDirFlag != 0 {
				f.root, f.joliet = root, true
			}
			return
		}
	}
}

// extra liest die Rock-Ridge-Felder eines Eintrags, auch aus Fortsetzungsblöcken.
func (f *ISO9660) extra(rec isoRecord) (x isoExtra) {
	if !f.rockRidge || f.skip > len(rec.system) {
		return x
	}
	area := rec.system[f.skip:]
	for hops := 0; area != nil && hops < 16; hops++ {
		var next []byte
		for len(area) >= 4 {
			n := int(area[2])
			if n < 4 || n > len(area) {
				break
			}
			field, body := string(area[:2]), area[4:n]
			area = area[n:]
			switch {
			case field == "ST":
				area = nil
			case field == "CE" && len(body) >= 24: // Fortsetzung: Block, Abstand, Länge
				next = f.part(le32(body, 0), int64(le32(body, 8)), int64(le32(body, 16)))
			case field == "NM" && len(body) >= 1:
				if !x.nameOpen {
					x.name = ""
				}
				x.name += string(body[1:])
				x.nameOpen = body[0]&1 != 0
			case field == "SL" && len(body) >= 1:
				x.addLink(body[1:])
			case field == "PX" && len(body) >= 8:
				x.mode = le32(body, 0)
			case field == "CL" && len(body) >= 8:
				x.child = le32(body, 0)
			case field == "RE":
				x.relocated = true
			}
		}
		area = next
	}
	return x
}

// addLink hängt die Teile eines SL-Felds an das Ziel der Verknüpfung.
func (x *isoExtra) addLink(b []byte) {
	for len(b) >= 2 && int(b[1]) <= len(b)-2 && len(x.link) < 4096 {
		flags, part := b[0], string(b[2:2+int(b[1])])
		b = b[2+int(b[1]):]
		switch {
		case flags&2 != 0:
			part = "."
		case flags&4 != 0:
			part = ".."
		case flags&8 != 0:
			part = ""
		}
		if x.link != "" && !x.linkOpen && !strings.HasSuffix(x.link, "/") {
			x.link += "/"
		}
		x.link += part
		if flags&8 != 0 {
			x.link = "/"
		}
		x.linkOpen = flags&1 != 0
	}
}

// name ist der Dateiname: aus Rock Ridge, sonst ohne Versionsnummer („;1“).
func (f *ISO9660) name(rec isoRecord, x isoExtra) string {
	if x.name != "" {
		return isoClean(strings.ToValidUTF8(x.name, "_"))
	}
	n := string(rec.name)
	if f.joliet {
		u := make([]uint16, len(rec.name)/2)
		for i := range u {
			u[i] = uint16(rec.name[2*i])<<8 | uint16(rec.name[2*i+1])
		}
		n = string(utf16.Decode(u))
	}
	if i := strings.LastIndexByte(n, ';'); i >= 0 {
		n = n[:i]
	}
	if !f.joliet {
		n = strings.TrimSuffix(n, ".")
	}
	return isoClean(n)
}

// movedDir liefert den Eintrag eines verlegten Ordners: seine Länge steht in seinem eigenen „.“.
func (f *ISO9660) movedDir(lba uint32) (isoRecord, bool) {
	dot, ok := parseISORecord(f.part(lba, 0, isoSector))
	if !ok || dot.flags&isoDirFlag == 0 || !bytes.Equal(dot.name, []byte{0}) {
		return isoRecord{}, false
	}
	dot.lba = lba
	return dot, true
}

// part liest n Bytes ab dem Block lba plus Abstand, höchstens vier Sektoren; am Dateiende weniger.
func (f *ISO9660) part(lba uint32, offset, n int64) []byte {
	if n > 4*isoSector {
		n = 4 * isoSector
	}
	if n <= 0 || offset < 0 {
		return nil
	}
	b := make([]byte, n)
	got, _ := f.r.ReadAt(b, f.off+int64(lba)*f.bs+offset)
	return b[:got]
}
