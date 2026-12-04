package repair

import (
	"encoding/binary"
	"fmt"
	"io"
)

// box ist ein MP4/QuickTime-Atom. Container-Atome halten ihre Kinder, Blätter ihre Nutzdaten.
type box struct {
	typ  string
	data []byte
	kids []*box
}

var containerBoxes = map[string]bool{"moov": true, "trak": true, "mdia": true, "minf": true, "stbl": true, "edts": true, "dinf": true}

func parseBoxes(b []byte, depth int) ([]*box, error) {
	if depth > 12 {
		return nil, fmt.Errorf("Atome zu tief verschachtelt")
	}
	var out []*box
	for p := 0; p < len(b); {
		if len(b)-p < 8 {
			return nil, fmt.Errorf("Atom abgeschnitten")
		}
		size := uint64(binary.BigEndian.Uint32(b[p:]))
		typ := string(b[p+4 : p+8])
		hdr := 8
		switch size {
		case 0:
			size = uint64(len(b) - p)
		case 1:
			if len(b)-p < 16 {
				return nil, fmt.Errorf("Atom abgeschnitten")
			}
			size, hdr = binary.BigEndian.Uint64(b[p+8:]), 16
		}
		if size < uint64(hdr) || size > uint64(len(b)-p) {
			return nil, fmt.Errorf("Atom %q mit ungültiger Länge", typ)
		}
		x := &box{typ: typ, data: b[p+hdr : p+int(size)]}
		if containerBoxes[typ] {
			kids, err := parseBoxes(x.data, depth+1)
			if err != nil {
				return nil, err
			}
			x.kids, x.data = kids, nil
		}
		out = append(out, x)
		p += int(size)
	}
	return out, nil
}

func (x *box) child(typ string) *box {
	for _, k := range x.kids {
		if k.typ == typ {
			return k
		}
	}
	return nil
}

// path folgt einer Kette von Kind-Atomen (z. B. "mdia", "minf", "stbl").
func (x *box) path(types ...string) *box {
	cur := x
	for _, t := range types {
		if cur = cur.child(t); cur == nil {
			return nil
		}
	}
	return cur
}

func (x *box) bytes() []byte {
	payload := x.data
	if x.kids != nil || containerBoxes[x.typ] {
		payload = nil
		for _, k := range x.kids {
			payload = append(payload, k.bytes()...)
		}
	}
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out, uint32(8+len(payload)))
	copy(out[4:], x.typ)
	return append(out, payload...)
}

func leaf(typ string, payload []byte) *box { return &box{typ: typ, data: payload} }

// fullBox liefert Nutzdaten mit Version 0 und Flags 0 vorneweg.
func fullBox(typ string, body []byte) *box { return leaf(typ, append(make([]byte, 4), body...)) }

// topAtom ist ein Atom der obersten Ebene einer Datei.
type topAtom struct {
	typ       string
	off, size int64
	hdr       int64
	truncated bool // Länge offen (0) oder über das Dateiende hinaus – typisch für abgebrochene Aufnahmen
}

// topLevel listet die Atome der obersten Ebene; ein abgebrochenes mdat reicht bis zum Dateiende.
func topLevel(r io.ReaderAt, fileSize int64) []topAtom {
	var out []topAtom
	var h [16]byte
	for off := int64(0); off+8 <= fileSize; {
		if _, err := r.ReadAt(h[:8], off); err != nil {
			break
		}
		size, hdr := int64(binary.BigEndian.Uint32(h[:])), int64(8)
		typ := string(h[4:8])
		if size == 1 {
			if _, err := r.ReadAt(h[8:16], off+8); err != nil {
				break
			}
			size, hdr = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		a := topAtom{typ: typ, off: off, size: size, hdr: hdr}
		if size == 0 || size < hdr || size > fileSize-off {
			if typ != "mdat" {
				break
			}
			a.size, a.truncated = fileSize-off, true
		}
		out = append(out, a)
		off += a.size
	}
	return out
}

func be32(b []byte, i int) uint32 {
	if i+4 > len(b) {
		return 0
	}
	return binary.BigEndian.Uint32(b[i:])
}
