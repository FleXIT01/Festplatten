package carve

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// tiffLen bestimmt Länge und Art von TIFF-Dateien und den darauf aufbauenden Kamera-RAW-Formaten
// (Canon CR2, Nikon NEF, Sony ARW/SR2, DNG, Pentax PEF, Samsung SRW, Olympus ORF, Panasonic RW2,
// Leica RWL, Epson ERF, Hasselblad 3FR, Phase One IIQ, Leaf MOS, Mamiya MEF, Kodak DCR).
// Die Länge ist das Ende des am weitesten hinten liegenden Bausteins: Verzeichnisse (IFDs) samt
// Unterverzeichnissen (SubIFDs, EXIF), deren Werte und alle Bild- bzw. Rohdatenstreifen.
func tiffLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 16)
	if len(h) < 16 {
		return 0, ""
	}
	var bo binary.ByteOrder
	switch string(h[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0, ""
	}
	magic := bo.Uint16(h[2:])
	switch magic {
	case 42, 0x4F52, 0x5352, 0x55: // TIFF, Olympus ORF ("RO", "RS"), Panasonic RW2 ("U")
	default:
		return 0, ""
	}
	t := tiffWalk{r: r, off: off, max: max, bo: bo, end: 8, seen: map[int64]bool{}}
	queue := []int64{int64(bo.Uint32(h[4:]))}
	for len(queue) > 0 && len(t.seen) < 256 {
		ifd := queue[0]
		queue = queue[1:]
		queue = append(queue, t.ifd(ifd)...)
	}
	if t.end <= 8 || len(t.seen) == 0 {
		return 0, ""
	}
	if t.rawStart > 0 && t.rawOpen {
		// Rohdaten ohne Längenangabe (z. B. Panasonic): bis zum nächsten erkannten Dateianfang.
		if l, _ := streamToNext(r, off+t.rawStart, max-t.rawStart, ""); l > 0 && t.rawStart+l > t.end {
			t.end = t.rawStart + l
		}
	}
	return t.end, t.kind(magic, h)
}

type tiffWalk struct {
	r        Reader
	off, max int64
	bo       binary.ByteOrder
	end      int64
	seen     map[int64]bool
	make     string
	model    string
	dng      bool
	rawStart int64
	rawOpen  bool
}

var tiffTypeSize = map[uint16]int64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 13: 4}

func (t *tiffWalk) grow(e int64) {
	if e > t.end && e <= t.max {
		t.end = e
	}
}

// ifd liest ein Verzeichnis und liefert die Positionen weiterer Verzeichnisse (Kette, SubIFDs, EXIF).
func (t *tiffWalk) ifd(ifd int64) []int64 {
	if ifd < 8 || ifd >= t.max || t.seen[ifd] {
		return nil
	}
	c := rd(t.r, t.off+ifd, 2)
	if len(c) < 2 {
		return nil
	}
	cnt := int64(t.bo.Uint16(c))
	if cnt == 0 || cnt > 1000 {
		return nil
	}
	ents := rd(t.r, t.off+ifd+2, int(cnt*12+4))
	if int64(len(ents)) < cnt*12+4 {
		return nil
	}
	t.seen[ifd] = true
	t.grow(ifd + 2 + cnt*12 + 4)
	var next []int64
	var offs, cnts []int64
	for i := int64(0); i < cnt; i++ {
		e := ents[i*12:]
		tag := t.bo.Uint16(e)
		typ := t.bo.Uint16(e[2:])
		num := int64(t.bo.Uint32(e[4:]))
		val := int64(t.bo.Uint32(e[8:]))
		w := tiffTypeSize[typ]
		if w == 0 || num < 0 || num > 1<<24 {
			continue
		}
		sz := w * num
		if sz > 4 && val+sz <= t.max {
			t.grow(val + sz)
		}
		vals := func() []int64 { return t.values(e, typ, num, val, sz) }
		switch tag {
		case 271: // Make
			t.make = t.ascii(e, num, val)
		case 272: // Model
			t.model = t.ascii(e, num, val)
		case 273, 324: // StripOffsets, TileOffsets
			offs = append(offs, vals()...)
		case 279, 325: // StripByteCounts, TileByteCounts
			cnts = append(cnts, vals()...)
		case 513: // JPEGInterchangeFormat (Vorschau)
			offs = append(offs, val)
		case 514:
			cnts = append(cnts, val)
		case 330, 34665, 34853: // SubIFDs, EXIF, GPS
			next = append(next, vals()...)
		case 280: // Panasonic RawDataOffset (in RW2 als Tag 0x118)
			if t.bo.Uint16(rd(t.r, t.off+2, 2)) == 0x55 {
				t.rawStart, t.rawOpen = val, true
			}
		case 50706: // DNGVersion
			t.dng = true
		}
	}
	for i := 0; i < len(offs) && i < len(cnts); i++ {
		if t.rawStart > 0 && (offs[i] == 0xFFFFFFFF || offs[i] >= t.max) {
			offs[i] = t.rawStart // Panasonic: Streifenposition ungültig, gemeint ist RawDataOffset
		}
		if cnts[i] > 0 && offs[i] > 0 {
			t.grow(offs[i] + cnts[i])
		}
	}
	if t.rawStart > 0 && t.rawOpen {
		for i, o := range offs {
			if o == t.rawStart && i < len(cnts) && cnts[i] > 0 {
				t.rawOpen = false
			}
		}
	}
	if n := int64(t.bo.Uint32(ents[cnt*12:])); n > 0 {
		next = append(next, n)
	}
	return next
}

func (t *tiffWalk) values(e []byte, typ uint16, num, val, sz int64) []int64 {
	if typ != 3 && typ != 4 && typ != 13 {
		return nil
	}
	w := int64(4)
	if typ == 3 {
		w = 2
	}
	var raw []byte
	if sz <= 4 {
		raw = e[8 : 8+sz]
	} else {
		if num > 1<<16 {
			return nil
		}
		raw = rd(t.r, t.off+val, int(sz))
	}
	var out []int64
	for k := int64(0); k+w <= int64(len(raw)); k += w {
		if w == 2 {
			out = append(out, int64(t.bo.Uint16(raw[k:])))
		} else {
			out = append(out, int64(t.bo.Uint32(raw[k:])))
		}
	}
	return out
}

func (t *tiffWalk) ascii(e []byte, num, val int64) string {
	var b []byte
	if num <= 4 {
		b = e[8 : 8+num]
	} else if num < 256 {
		b = rd(t.r, t.off+val, int(num))
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSpace(string(b))
}

// kind leitet die Dateiendung aus Kopf, Hersteller und Sonder-Tags ab.
func (t *tiffWalk) kind(magic uint16, h []byte) string {
	mk := strings.ToUpper(t.make)
	switch {
	case magic == 0x4F52 || magic == 0x5352:
		return "orf"
	case magic == 0x55:
		if strings.HasPrefix(mk, "LEICA") {
			return "rwl"
		}
		return "rw2"
	case t.dng:
		return "dng"
	case string(h[8:10]) == "CR" && h[10] == 2:
		return "cr2"
	case strings.HasPrefix(mk, "NIKON"):
		return "nef"
	case strings.HasPrefix(mk, "SONY"):
		if strings.HasPrefix(strings.ToUpper(t.model), "DSC-R1") { // einzige Kamera mit SR2
			return "sr2"
		}
		return "arw"
	case strings.HasPrefix(mk, "PENTAX"), strings.HasPrefix(mk, "RICOH IMAGING"):
		return "pef"
	case strings.HasPrefix(mk, "SAMSUNG"):
		return "srw"
	case strings.HasPrefix(mk, "OLYMPUS"):
		return "orf"
	case strings.HasPrefix(mk, "SEIKO EPSON"):
		return "erf"
	case strings.HasPrefix(mk, "HASSELBLAD"):
		return "3fr"
	case strings.HasPrefix(mk, "PHASE ONE"):
		return "iiq"
	case strings.HasPrefix(mk, "LEAF"):
		if strings.HasPrefix(strings.ToUpper(t.model), "CREDO") {
			return "iiq"
		}
		return "mos"
	case strings.HasPrefix(mk, "MAMIYA"):
		return "mef"
	case strings.HasPrefix(mk, "KODAK"), strings.HasPrefix(mk, "EASTMAN KODAK"):
		return "dcr"
	}
	return ""
}
