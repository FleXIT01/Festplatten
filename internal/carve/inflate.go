package carve

import (
	"encoding/binary"
	"math/bits"
)

// inflater entpackt Deflate-Daten zur Probe. Anders als compress/flate lässt sich sein Stand kopieren: Um viele mögliche
// Folgestücke zu versuchen, muss der Eintrag nicht jedes Mal von vorn entpackt werden.
type inflater struct {
	in        func(off int64) []byte // Daten ab dieser Stelle der Datei; leer: zu Ende
	buf       []byte                 // noch nicht geladene Daten ab pos
	pos       int64
	acc       uint64
	nb        uint
	lit, dist *inflTable // nil: Als Nächstes kommt ein Blockkopf
	stored    int        // so viele unkomprimierte Bytes kommen noch
	raw, last bool       // unkomprimierter Block, letzter Block
	out       []byte     // Ausgabe, mindestens die letzten 32 KiB
	n         int64      // Länge der ganzen Ausgabe
	text      utf8Check
	isText    bool // Steuerzeichen und ungültiges UTF-8 gelten als Fehler
}

const (
	inflWindow = 32 << 10
	inflKeep   = 1 << 20
	inflFast   = 10
)

// inflTable ist ein Huffman-Baum: Codes bis inflFast Bit direkt, längere Bit für Bit.
type inflTable struct {
	fast  [1 << inflFast]uint16 // Zeichen<<4 | Länge
	count [16]uint16
	syms  []uint16
}

// newInflTable baut den Baum aus den Codelängen; nil, wenn sie keinen vollständigen Code ergeben.
func newInflTable(lens []uint8) *inflTable {
	t := &inflTable{}
	max := 0
	for _, l := range lens {
		if l > 0 {
			t.count[l]++
			if int(l) > max {
				max = int(l)
			}
		}
	}
	var next, offs [17]int
	for l := 1; l < 16; l++ {
		next[l+1] = (next[l] + int(t.count[l])) << 1
		offs[l+1] = offs[l] + int(t.count[l])
	}
	if used := next[max] + int(t.count[max]); max > 0 && used != 1<<uint(max) && !(used == 1 && max == 1) {
		return nil
	}
	t.syms = make([]uint16, offs[16])
	for s, l := range lens {
		if l == 0 {
			continue
		}
		t.syms[offs[l]] = uint16(s)
		offs[l]++
		code := next[l]
		next[l]++
		if l > inflFast {
			continue
		}
		for r := int(bits.Reverse16(uint16(code)) >> (16 - l)); r < 1<<inflFast; r += 1 << l {
			t.fast[r] = uint16(s)<<4 | uint16(l)
		}
	}
	return t
}

func fixedTable(n int, l func(i int) uint8) *inflTable {
	lens := make([]uint8, n)
	for i := range lens {
		lens[i] = l(i)
	}
	return newInflTable(lens)
}

var (
	fixedLit = fixedTable(288, func(i int) uint8 {
		switch {
		case i < 144:
			return 8
		case i < 256:
			return 9
		case i < 280:
			return 7
		}
		return 8
	})
	fixedDist = fixedTable(32, func(int) uint8 { return 5 })

	lenBase   = [29]uint16{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	lenExtra  = [29]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distBase  = [30]uint16{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	distExtra = [30]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	lenOrder  = [19]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
)

// at: Stelle in der Datei, bis zu der (angefangene Bytes mitgezählt) gelesen ist.
func (d *inflater) at() int64 { return d.pos - int64(d.nb/8) }

// save liefert eine Kopie des Stands, die nur von verbrauchten Bytes abhängt.
func (d *inflater) save() inflater {
	c := *d
	c.pos, c.nb, c.buf = d.at(), d.nb&7, nil
	c.acc &= 1<<c.nb - 1
	return c
}

func (d *inflater) fill() {
	if len(d.buf) >= 8 {
		d.acc |= binary.LittleEndian.Uint64(d.buf) << d.nb
		k := (63 - d.nb) >> 3
		d.nb |= 56
		d.buf, d.pos = d.buf[k:], d.pos+int64(k)
		d.acc &= 1<<d.nb - 1
		return
	}
	for d.nb <= 48 {
		if len(d.buf) == 0 {
			if d.buf = d.in(d.pos); len(d.buf) == 0 {
				return
			}
		}
		d.acc |= uint64(d.buf[0]) << d.nb
		d.buf, d.pos, d.nb = d.buf[1:], d.pos+1, d.nb+8
	}
}

// bits liefert die nächsten k Bits (-1: Daten zu Ende).
func (d *inflater) bits(k uint) int {
	if d.nb < k {
		if d.fill(); d.nb < k {
			return -1
		}
	}
	v := int(d.acc & (1<<k - 1))
	d.acc >>= k
	d.nb -= k
	return v
}

// sym liefert das nächste Zeichen (-1: Daten zu Ende oder ungültiger Code).
func (d *inflater) sym(t *inflTable) int {
	if d.nb < 15 {
		d.fill()
	}
	if e := t.fast[d.acc&(1<<inflFast-1)]; e != 0 {
		l := uint(e & 15)
		if l > d.nb {
			return -1
		}
		d.acc >>= l
		d.nb -= l
		return int(e >> 4)
	}
	code, first, index := 0, 0, 0
	for l := uint(1); l < 16 && l <= d.nb; l++ {
		code |= int(d.acc >> (l - 1) & 1)
		n := int(t.count[l])
		if code < first+n {
			d.acc >>= l
			d.nb -= l
			return int(t.syms[index+code-first])
		}
		index += n
		first = (first + n) << 1
		code <<= 1
	}
	return -1
}

// step entpackt ein Stück: einen Blockkopf, ein Zeichen, einen Rückverweis oder bis zu 256 unkomprimierte Bytes. ok=false:
// Die Daten passen nicht. end: Der letzte Block ist zu Ende.
func (d *inflater) step() (ok, end bool) {
	switch {
	case d.raw:
		k := d.stored
		if k > 256 {
			k = 256
		}
		for ; k > 0; k-- {
			c := d.bits(8)
			if c < 0 || !d.put(byte(c)) {
				return false, false
			}
			d.stored--
		}
		if d.stored > 0 {
			return true, false
		}
		d.raw = false
		return true, d.last
	case d.lit == nil:
		return d.head(), false
	}
	s := d.sym(d.lit)
	switch {
	case s < 0 || s > 285:
		return false, false
	case s < 256:
		return d.put(byte(s)), false
	case s == 256:
		d.lit = nil
		return true, d.last
	}
	return d.copyBack(s - 257), false
}

func (d *inflater) copyBack(s int) bool {
	x := d.bits(uint(lenExtra[s]))
	ds := d.sym(d.dist)
	if x < 0 || ds < 0 || ds > 29 {
		return false
	}
	y := d.bits(uint(distExtra[ds]))
	dist := int(distBase[ds]) + y
	if y < 0 || int64(dist) > d.n || dist > len(d.out) {
		return false
	}
	for l := int(lenBase[s]) + x; l > 0; l-- {
		if !d.put(d.out[len(d.out)-dist]) {
			return false
		}
	}
	return true
}

func (d *inflater) put(c byte) bool {
	if len(d.out) >= inflKeep { // gesicherte Stände behalten die alte Ausgabe
		d.out = append(make([]byte, 0, 2*inflWindow), d.out[len(d.out)-inflWindow:]...)
	}
	d.out = append(d.out, c)
	d.n++
	return !d.isText || d.text.ok(c)
}

// head liest einen Blockkopf.
func (d *inflater) head() bool {
	h := d.bits(3)
	if h < 0 {
		return false
	}
	d.last = h&1 != 0
	switch h >> 1 {
	case 0:
		d.bits(d.nb & 7)
		n, inv := d.bits(16), d.bits(16)
		if n < 0 || inv < 0 || n != inv^0xFFFF {
			return false
		}
		d.raw, d.stored = true, n
		return true
	case 1:
		d.lit, d.dist = fixedLit, fixedDist
		return true
	case 2:
		return d.tables()
	}
	return false
}

func (d *inflater) tables() bool {
	a := d.bits(14)
	if a < 0 {
		return false
	}
	nl, nd, nc := a&31+257, a>>5&31+1, a>>10+4
	if nl > 286 || nd > 30 {
		return false
	}
	var cl [19]uint8
	for i := 0; i < nc; i++ {
		v := d.bits(3)
		if v < 0 {
			return false
		}
		cl[lenOrder[i]] = uint8(v)
	}
	ct := newInflTable(cl[:])
	if ct == nil {
		return false
	}
	var lens [286 + 30]uint8
	for i := 0; i < nl+nd; {
		s := d.sym(ct)
		if s < 0 {
			return false
		}
		if s < 16 {
			lens[i] = uint8(s)
			i++
			continue
		}
		if s == 16 && i == 0 {
			return false
		}
		var v uint8
		if s == 16 {
			v = lens[i-1]
		}
		x := d.bits([3]uint{2, 3, 7}[s-16])
		rep := [3]int{3, 3, 11}[s-16] + x
		if x < 0 || i+rep > nl+nd {
			return false
		}
		for ; rep > 0; rep-- {
			lens[i] = v
			i++
		}
	}
	d.lit, d.dist = newInflTable(lens[:nl]), newInflTable(lens[nl:nl+nd])
	return d.lit != nil && d.dist != nil
}

// utf8Check prüft Text Byte für Byte: keine Steuerzeichen, gültiges UTF-8.
type utf8Check struct{ need, lo, hi uint8 }

func (u *utf8Check) ok(c byte) bool {
	if u.need > 0 {
		if c < u.lo || c > u.hi {
			return false
		}
		u.need, u.lo, u.hi = u.need-1, 0x80, 0xBF
		return true
	}
	u.lo, u.hi = 0x80, 0xBF
	switch {
	case c < 0x80:
		return c >= 0x20 && c != 0x7F || c == '\n' || c == '\r' || c == '\t'
	case c >= 0xC2 && c <= 0xDF:
		u.need = 1
	case c >= 0xE0 && c <= 0xEF:
		u.need = 2
		if c == 0xE0 {
			u.lo = 0xA0
		} else if c == 0xED {
			u.hi = 0x9F
		}
	case c >= 0xF0 && c <= 0xF4:
		u.need = 3
		if c == 0xF0 {
			u.lo = 0x90
		} else if c == 0xF4 {
			u.hi = 0x8F
		}
	default:
		return false
	}
	return true
}
