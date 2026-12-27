package carve

// DICOM (.dcm, Röntgen- und andere medizinische Bilder): 128 Byte Vorspann, „DICM“, dann die Kopfgruppe mit
// dem Übertragungsverfahren und der Datensatz aus Feldern (Kennung, Art, Länge, Wert) in aufsteigender
// Reihenfolge. Die Länge ergibt sich aus dem letzten Feld.

import (
	"encoding/binary"
	"strings"
)

const (
	dicomOpen      = 0xFFFFFFFF // Länge offen: bis zur Ende-Kennung
	dicomPixel     = 0x7FE00010
	dicomItem      = 0xFFFEE000
	dicomItemEnd   = 0xFFFEE00D
	dicomSeqEnd    = 0xFFFEE0DD
	dicomMaxDepth  = 16
	dicomMaxPlain  = 64 << 20 // ohne Angabe der Art (implizit) ist außer den Bilddaten kein Feld größer
	dicomImplicit  = "1.2.840.10008.1.2"
	dicomBigEndian = "1.2.840.10008.1.2.2"
	dicomDeflated  = "1.2.840.10008.1.2.1.99" // gepackt: die Länge steht nirgends
)

type dicomFile struct {
	w        *peeker
	end      int64
	explicit bool // mit Angabe der Art (VR)
	order    binary.ByteOrder
}

type dicomField struct {
	tag    uint32
	vr     string
	length uint32
	head   int64 // Bytes vor dem Wert
}

// field liest den Kopf eines Feldes.
func (d *dicomFile) field(pos int64) (f dicomField, ok bool) {
	b := d.w.at(pos, 12)
	if len(b) < 8 {
		return f, false
	}
	f.tag = uint32(d.order.Uint16(b))<<16 | uint32(d.order.Uint16(b[2:]))
	f.length, f.head = d.order.Uint32(b[4:]), 8
	if !d.explicit || f.tag>>16 == 0xFFFE { // Teilstücke haben nie eine Art
		return f, true
	}
	f.vr = string(b[4:6])
	switch f.vr {
	case "OB", "OD", "OF", "OL", "OV", "OW", "SQ", "SV", "UC", "UN", "UR", "UT", "UV":
		if len(b) < 12 || b[6] != 0 || b[7] != 0 {
			return f, false
		}
		f.length, f.head = d.order.Uint32(b[8:]), 12
	case "AE", "AS", "AT", "CS", "DA", "DS", "DT", "FL", "FD", "IS", "LO", "LT", "PN", "SH", "SL", "SS", "ST", "TM", "UI", "UL", "US":
		f.length = uint32(d.order.Uint16(b[6:]))
	default:
		return f, false
	}
	return f, true
}

// value überspringt den Wert des Feldes f, der bei pos beginnt, und liefert die Stelle dahinter.
func (d *dicomFile) value(pos int64, f dicomField, depth int) (int64, bool) {
	if f.length != dicomOpen {
		next := pos + int64(f.length)
		return next, f.length%2 == 0 && next <= d.end
	}
	if depth >= dicomMaxDepth {
		return 0, false
	}
	if f.vr == "UN" && d.explicit { // der Inhalt steht dann ohne Art da
		inner := *d
		inner.explicit = false
		return inner.items(pos, depth)
	}
	return d.items(pos, depth)
}

// items geht eine Folge offener Länge bis zu ihrer Ende-Kennung durch.
func (d *dicomFile) items(pos int64, depth int) (int64, bool) {
	for pos < d.end {
		f, ok := d.field(pos)
		if !ok {
			return 0, false
		}
		pos += f.head
		switch {
		case f.tag == dicomSeqEnd:
			return pos, true
		case f.tag != dicomItem:
			return 0, false
		case f.length != dicomOpen:
			pos += int64(f.length)
		default:
			if pos, ok = d.item(pos, depth); !ok {
				return 0, false
			}
		}
	}
	return 0, false
}

// item geht ein Teilstück offener Länge bis zu seiner Ende-Kennung durch.
func (d *dicomFile) item(pos int64, depth int) (int64, bool) {
	for pos < d.end {
		f, ok := d.field(pos)
		if !ok {
			return 0, false
		}
		pos += f.head
		if f.tag == dicomItemEnd {
			return pos, true
		}
		if pos, ok = d.value(pos, f, depth+1); !ok {
			return 0, false
		}
	}
	return 0, false
}

// meta liest die Kopfgruppe (immer mit Art, niedrige Bytes zuerst) und liefert das Übertragungsverfahren.
func (d *dicomFile) meta(pos int64) (next int64, syntax string) {
	for pos < d.end {
		b := d.w.at(pos, 2)
		if len(b) < 2 || d.order.Uint16(b) != 2 {
			break
		}
		f, ok := d.field(pos)
		if !ok || f.length == dicomOpen || f.length > 4096 {
			return 0, ""
		}
		if f.tag == 0x00020010 {
			syntax = strings.TrimRight(string(d.w.at(pos+f.head, int(f.length))), "\x00 ")
		}
		pos += f.head + int64(f.length)
	}
	return pos, syntax
}

// follows: darf tag nach last kommen?
func dicomFollows(last, tag uint32) bool {
	group := tag >> 16
	if tag <= last || group < 8 || group >= 0xFFFE {
		return false
	}
	// hinter den Bilddaten stehen höchstens Unterschrift und Füllfeld
	return last < dicomPixel || group == 0x7FE0 || tag == 0xFFFAFFFA || tag == 0xFFFCFFFC
}

func dicomLen(r Reader, off, max int64) (int64, string) {
	if h := rd(r, off+128, 6); len(h) < 6 || string(h[:4]) != "DICM" || h[4] != 2 || h[5] != 0 {
		return 0, ""
	}
	d := &dicomFile{w: &peeker{r: r}, end: off + max, explicit: true, order: binary.LittleEndian}
	pos, syntax := d.meta(off + 132)
	if syntax == "" || syntax == dicomDeflated {
		return 0, ""
	}
	d.explicit = syntax != dicomImplicit
	if syntax == dicomBigEndian {
		d.order = binary.BigEndian
	}
	var last uint32
	for pos < d.end {
		f, ok := d.field(pos)
		if !ok || !dicomFollows(last, f.tag) || !d.explicit && f.tag != dicomPixel && f.length != dicomOpen && f.length > dicomMaxPlain {
			break
		}
		if pos, ok = d.value(pos+f.head, f, 0); !ok {
			return 0, ""
		}
		last = f.tag
	}
	if last == 0 {
		return 0, ""
	}
	return pos - off, "dcm"
}
