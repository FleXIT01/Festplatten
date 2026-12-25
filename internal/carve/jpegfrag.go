package carve

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"math/bits"
	"sync"
)

// Zerstückelte JPEG-Fotos aus beliebig vielen Bruchstücken zusammensetzen.
//
// Ein Prüfer dekodiert die Huffman-Daten (ohne Bildberechnung) und meldet die Stelle, an der
// sie ungültig werden: unbekannter Code, mehr als 64 Koeffizienten im Block, unmögliche
// Werte, falsche Neustartmarke (RST0…7 in fester Folge) oder ein Ende (EOI) bei falscher Zahl
// von Bildblöcken. Vor dieser Stelle liegt die Bruchstückgrenze. Für jede in Frage kommende
// Grenze wird der Datenträger nach der Stelle durchsucht, an der die Dekodierung vom
// gesicherten Zustand aus weiterläuft; gewählt wird die Fortsetzung, die am weitesten trägt –
// am besten bis zum Ende mit genau der Zahl Bildblöcke, die der Kopf ankündigt. Zum Schluss
// dekodiert der vollständige JPEG-Dekoder das Ergebnis.

type jhuff struct {
	maxcode [18]int32
	valptr  [17]int32
	mincode [17]int32
	vals    []byte
	// fast: zu jedem Byte der Code, mit dem es beginnt (Länge<<8 | Wert); 0 = Code länger als 8 Bit oder ungültig
	fast [256]uint16
	skip *[1 << skipBits]uint32 // nur bei Tabellen für Wechselanteile, siehe withSkips
}

// skipBits: so viele Bits sieht sich ein Blick in die Tabelle skip an.
const skipBits = 13

// withSkips füllt skip: Ein Eintrag fasst zusammen, was in skipBits Bits vollständig enthalten ist. Der Prüfer braucht die
// Werte der Koeffizienten nicht, nur ihre Zahl. Aufbau: verbrauchte Bits | Koeffizienten<<8 | Blockende<<16; 0 = einzeln entschlüsseln.
func (h *jhuff) withSkips() *jhuff {
	t := new([1 << skipBits]uint32)
	for i := range t {
		v := uint32(i) << (32 - skipBits)
		used, coef, end := uint32(0), uint32(0), uint32(0)
		for end == 0 {
			w := v << used
			f := h.fast[w>>24]
			if f == 0 {
				f = h.long(uint16(w >> 16))
			}
			n, run, size := uint32(f>>8), uint32(f>>4&15), uint32(f&15)
			if f == 0 || used+n+size > skipBits || size > 10 {
				break
			}
			switch {
			case size > 0:
				coef += run + 1
			case run == 15:
				coef += 16
			default:
				end = 1
			}
			used += n + size
		}
		t[i] = used | coef<<8 | end<<16
	}
	h.skip = t
	return h
}

func newJHuff(counts []byte, vals []byte) *jhuff {
	h := &jhuff{vals: vals}
	code, k := int32(0), int32(0)
	for l := 1; l <= 16; l++ {
		n := int32(counts[l-1])
		h.valptr[l], h.mincode[l] = k, code
		code += n
		k += n
		if n > 0 {
			h.maxcode[l] = code - 1
		} else {
			h.maxcode[l] = -1
		}
		code <<= 1
	}
	h.maxcode[17] = 1 << 30
	for i := range h.fast {
		for l := 1; l <= 8; l++ {
			c := int32(i) >> uint(8-l)
			if c <= h.maxcode[l] {
				h.fast[i] = uint16(l)<<8 | uint16(h.vals[h.valptr[l]+c-h.mincode[l]])
				break
			}
		}
	}
	return h
}

type jcomp struct {
	h, v    int
	dc, ac  int
	present bool
}

// jpegLayout beschreibt einen sequenziellen (baseline) JPEG-Scan.
type jpegLayout struct {
	w, h   int
	comps  []jcomp // in Scan-Reihenfolge
	blocks []int   // Blöcke je MCU je Komponente
	dc, ac [4]*jhuff
	total  int // MCUs
	ri     int // Neustartintervall (MCUs), 0 = keins
	scan   int64
	mcusX  int // MCUs je Zeile
	bx, by int // Gitter der Helligkeitsblöcke (erste Komponente)
}

// lumaBlock liefert die Lage des Blocks blk der ersten Komponente in MCU mcu im Blockgitter.
func (l *jpegLayout) lumaBlock(mcu, blk int) (int, int) {
	c := l.comps[0]
	return (mcu%l.mcusX)*c.h + blk%c.h, (mcu/l.mcusX)*c.v + blk/c.h
}

// parseJPEGHead liest die Kopfsegmente bis zum Scan (über get, Dateioffsets).
func parseJPEGHead(get func(off int64, n int) []byte) (*jpegLayout, error) {
	if b := get(0, 2); len(b) < 2 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, fmt.Errorf("kein JPEG")
	}
	l := &jpegLayout{}
	type fc struct{ id, h, v int }
	var frame []fc
	pos := int64(2)
	for i := 0; i < 512; i++ {
		hd := get(pos, 4)
		if len(hd) < 4 || hd[0] != 0xFF {
			return nil, fmt.Errorf("Kopf beschädigt")
		}
		m := hd[1]
		if m == 0xFF {
			pos++
			continue
		}
		n := int(binary.BigEndian.Uint16(hd[2:]))
		if n < 2 {
			return nil, fmt.Errorf("Kopf beschädigt")
		}
		seg := get(pos+4, n-2)
		if len(seg) < n-2 {
			return nil, fmt.Errorf("Kopf abgeschnitten")
		}
		switch {
		case m == 0xC0 || m == 0xC1:
			if len(seg) < 6 || seg[0] != 8 {
				return nil, fmt.Errorf("nicht unterstützt")
			}
			l.h, l.w = int(binary.BigEndian.Uint16(seg[1:])), int(binary.BigEndian.Uint16(seg[3:]))
			nc := int(seg[5])
			if l.w == 0 || l.h == 0 || nc == 0 || nc > 4 || len(seg) < 6+3*nc {
				return nil, fmt.Errorf("Rahmen ungültig")
			}
			for c := 0; c < nc; c++ {
				f := fc{int(seg[6+3*c]), int(seg[7+3*c] >> 4), int(seg[7+3*c] & 15)}
				if f.h < 1 || f.h > 4 || f.v < 1 || f.v > 4 {
					return nil, fmt.Errorf("Abtastung ungültig")
				}
				frame = append(frame, f)
			}
		case m >= 0xC2 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
			return nil, fmt.Errorf("progressives/arithmetisches JPEG")
		case m == 0xC4:
			for p := 0; p < len(seg); {
				if p+17 > len(seg) {
					return nil, fmt.Errorf("DHT beschädigt")
				}
				tc, th := seg[p]>>4, seg[p]&15
				cnt := seg[p+1 : p+17]
				tot := 0
				for _, c := range cnt {
					tot += int(c)
				}
				if th > 3 || tc > 1 || p+17+tot > len(seg) || tot > 256 {
					return nil, fmt.Errorf("DHT beschädigt")
				}
				h := newJHuff(cnt, append([]byte(nil), seg[p+17:p+17+tot]...))
				if tc == 0 {
					l.dc[th] = h
				} else {
					l.ac[th] = h.withSkips()
				}
				p += 17 + tot
			}
		case m == 0xDD:
			if len(seg) >= 2 {
				l.ri = int(binary.BigEndian.Uint16(seg))
			}
		case m == 0xDA:
			if len(frame) == 0 || len(seg) < 1 {
				return nil, fmt.Errorf("Scan ohne Rahmen")
			}
			ns := int(seg[0])
			if ns < 1 || ns > 4 || len(seg) < 1+2*ns+3 {
				return nil, fmt.Errorf("Scan ungültig")
			}
			if seg[1+2*ns] != 0 || seg[2+2*ns] != 63 || seg[3+2*ns] != 0 {
				return nil, fmt.Errorf("kein sequenzieller Scan")
			}
			hmax, vmax := 1, 1
			for _, f := range frame {
				if f.h > hmax {
					hmax = f.h
				}
				if f.v > vmax {
					vmax = f.v
				}
			}
			for s := 0; s < ns; s++ {
				id, t := int(seg[1+2*s]), seg[2+2*s]
				var f *fc
				for k := range frame {
					if frame[k].id == id {
						f = &frame[k]
					}
				}
				if f == nil || l.dc[t>>4&3] == nil || l.ac[t&3] == nil {
					return nil, fmt.Errorf("Scan-Tabellen fehlen")
				}
				c := jcomp{h: f.h, v: f.v, dc: int(t >> 4 & 3), ac: int(t & 3), present: true}
				if ns == 1 {
					c.h, c.v = 1, 1
				}
				l.comps = append(l.comps, c)
				l.blocks = append(l.blocks, c.h*c.v)
			}
			if ns == 1 {
				// nicht verschachtelt: ein Block je MCU über die Komponentenfläche
				f := frame[0]
				for k := range frame {
					if frame[k].id == int(seg[1]) {
						f = frame[k]
					}
				}
				cw := (l.w*f.h + hmax - 1) / hmax
				ch := (l.h*f.v + vmax - 1) / vmax
				l.mcusX = (cw + 7) / 8
				l.total = l.mcusX * ((ch + 7) / 8)
			} else {
				l.mcusX = (l.w + 8*hmax - 1) / (8 * hmax)
				l.total = l.mcusX * ((l.h + 8*vmax - 1) / (8 * vmax))
			}
			l.bx = l.mcusX * l.comps[0].h
			l.by = (l.total / l.mcusX) * l.comps[0].v
			if len(frame) != ns {
				return nil, fmt.Errorf("mehrere Scans")
			}
			l.scan = pos + 2 + int64(n)
			return l, nil
		}
		pos += 2 + int64(n)
	}
	return nil, fmt.Errorf("kein Scan")
}

// jstate ist der Zustand des Prüfers an einer MCU-Grenze.
type jstate struct {
	pos   int64 // nächstes ungelesenes Byte (Dateioffset)
	acc   uint32
	nbits int
	mcu   int
	rst   int
	pred  [4]int32
}

type jdec struct {
	l    *jpegLayout
	get  func(off int64, n int) []byte
	s    jstate
	err  bool
	jump bool  // vom dc-Rückruf abgebrochen (Bildsprung)
	stop int64 // Abbruch, wenn pos diese Grenze erreicht (0 = keine)
	// dc bekommt den Gleichanteil jedes Helligkeitsblocks; false bricht ab.
	dc func(mcu, blk int, v int32) bool
	// zuletzt geholtes Stück Daten
	buf  []byte
	base int64
}

func (d *jdec) byteAt(off int64) (byte, bool) {
	if i := off - d.base; i >= 0 && i < int64(len(d.buf)) {
		return d.buf[i], true
	}
	d.buf, d.base = d.get(off, 4096), off
	if len(d.buf) == 0 {
		d.buf = d.get(off, 1) // defekter Sektor weiter hinten: dieses Byte kann noch lesbar sein
	}
	if len(d.buf) == 0 {
		return 0, false
	}
	return d.buf[0], true
}

// more holt das nächste Byte der Bilddaten; Marken im Datenstrom sind Fehler.
func (d *jdec) more() bool {
	b, ok := d.byteAt(d.s.pos)
	if ok && b == 0xFF {
		n, ok2 := d.byteAt(d.s.pos + 1)
		if ok = ok2 && n == 0; ok {
			d.s.pos++
		}
	}
	if !ok {
		d.err = true
		return false
	}
	d.s.pos++
	d.s.acc = d.s.acc<<8 | uint32(b)
	d.s.nbits += 8
	return true
}

func (d *jdec) bit() int {
	if d.s.nbits == 0 && !d.more() {
		return 0
	}
	d.s.nbits--
	return int(d.s.acc>>uint(d.s.nbits)) & 1
}

func (d *jdec) bits(n int) int32 {
	v := int32(0)
	for n > 0 {
		if d.s.nbits == 0 && !d.more() {
			return v << 1
		}
		k := n
		if k > d.s.nbits {
			k = d.s.nbits
		}
		d.s.nbits -= k
		v = v<<uint(k) | int32(d.s.acc>>uint(d.s.nbits)&(1<<uint(k)-1))
		n -= k
	}
	return v
}

// quick schlägt den Code in der Tabelle nach; 0, wenn die vorhandenen Bits nicht reichen.
func (d *jdec) quick(h *jhuff) uint16 {
	n := uint(d.s.nbits)
	if n >= 8 {
		return h.fast[byte(d.s.acc>>(n-8))]
	}
	if f := h.fast[byte(d.s.acc<<(8-n))]; uint(f>>8) <= n {
		return f
	}
	return 0
}

func (d *jdec) huff(h *jhuff) int {
	f := d.quick(h)
	if f == 0 && d.s.nbits < 8 {
		if !d.more() { // der Code ist länger als die vorhandenen Bits
			return -1
		}
		f = d.quick(h)
	}
	if f != 0 {
		d.s.nbits -= int(f >> 8)
		return int(f & 0xFF)
	}
	code := int32(0) // Code länger als 8 Bit
	for l := 1; l <= 16; l++ {
		code = code<<1 | int32(d.bit())
		if d.err {
			return -1
		}
		if code <= h.maxcode[l] {
			i := h.valptr[l] + code - h.mincode[l]
			if i < 0 || int(i) >= len(h.vals) {
				d.err = true
				return -1
			}
			return int(h.vals[i])
		}
	}
	d.err = true
	return -1
}

// bitLoader lädt Bilddaten auf Vorrat. Hinter einer Marke liefert er Nullen; wer davon etwas verbraucht hat, merkt es am
// Schluss an fake.
type bitLoader struct {
	b    []byte
	p    int
	acc  uint64
	n    uint
	skip uint64 // je geladenem Byte ein Bit (das jüngste unten): dahinter stand ein Stopfbyte
	fake uint   // Nullen hinter der Marke
}

// load legt 32 Bit nach; false: Das Pufferende ist erreicht.
func (l *bitLoader) load() bool {
	if l.p+4 <= len(l.b) {
		v := binary.BigEndian.Uint32(l.b[l.p:])
		if v&(v&0x7F7F7F7F+0x01010101)&0x80808080 == 0 { // kein FF dabei
			l.acc, l.n, l.p, l.skip = l.acc<<32|uint64(v), l.n+32, l.p+4, l.skip<<4
			return true
		}
	}
	for i := 0; i < 4; i++ {
		c, stuffed := byte(0), uint64(0)
		switch {
		case l.p+1 >= len(l.b):
			return false
		case l.b[l.p] != 0xFF:
			c = l.b[l.p]
			l.p++
		case l.b[l.p+1] == 0:
			c, stuffed = 0xFF, 1
			l.p += 2
		default:
			l.fake++
		}
		l.acc, l.n, l.skip = l.acc<<8|uint64(c), l.n+8, l.skip<<1|stuffed
	}
	return true
}

// unread liefert, wie viele Bytes der Datei zu viel geladen sind; false: Es wurde über eine Marke hinaus gelesen.
func (l *bitLoader) unread() (int64, bool) {
	k := l.n / 8
	if k < l.fake {
		return 0, false
	}
	return int64(k-l.fake) + int64(bits.OnesCount64(l.skip&(1<<k-1))), true
}

// fastMCU prüft einen Bildblock-Verbund aus vorgeladenen Bits. Bei jeder Auffälligkeit (Daten zu Ende, ungültiger Code)
// liefert es false und lässt den Zustand unberührt; dann entscheidet mcu Byte für Byte.
func (d *jdec) fastMCU() bool {
	i := d.s.pos - d.base
	if i < 0 || i >= int64(len(d.buf)) {
		return false
	}
	pred, luma, nl := d.s.pred, [16]int32{}, 0
	in := bitLoader{b: d.buf, p: int(i), acc: uint64(d.s.acc) & (1<<uint(d.s.nbits) - 1), n: uint(d.s.nbits)}
	acc, n := in.acc, in.n
	for ci := range d.l.comps {
		dc, ac := d.l.dc[d.l.comps[ci].dc], d.l.ac[d.l.comps[ci].ac]
		for left := d.l.blocks[ci]; left > 0; left-- {
			h := dc
			for k := 0; k < 64; {
				if n < 32 { // reicht für einen Code (16) samt Wert (11)
					in.n = n
					if !in.load() {
						return false
					}
					acc, n = in.acc, in.n
				}
				if k > 0 {
					if e := ac.skip[acc>>(n-skipBits)&(1<<skipBits-1)]; e != 0 && k+int(e>>8&0xFF) < 64 {
						n -= uint(e & 0xFF)
						if k += int(e >> 8 & 0xFF); e>>16 != 0 {
							break
						}
						continue
					}
				}
				f := h.fast[byte(acc>>(n-8))]
				if f == 0 {
					if f = h.long(uint16(acc >> (n - 16))); f == 0 {
						return false
					}
				}
				n -= uint(f >> 8)
				size := uint(f & 15)
				if k == 0 {
					if f&0xFF > 11 {
						return false
					}
					n -= size
					v := int32(acc >> n & (1<<size - 1))
					if size > 0 && v < 1<<(size-1) {
						v -= 1<<size - 1
					}
					if pred[ci] += v; pred[ci] > 2047 || pred[ci] < -2048 {
						return false
					}
					if ci == 0 {
						luma[nl] = pred[0]
						nl++
					}
					h, k = ac, 1
					continue
				}
				run := int(f >> 4 & 15)
				if size == 0 {
					if run != 15 {
						break
					}
					if k += 16; k > 64 {
						return false
					}
					continue
				}
				if k += run; k > 63 || size > 10 {
					return false
				}
				n -= size
				k++
			}
		}
	}
	in.n = n
	back, ok := in.unread()
	if !ok {
		return false
	}
	end := d.base + int64(in.p) - back
	if d.dc != nil {
		if d.stop > 0 && end >= d.stop {
			return false
		}
		for i, v := range luma[:nl] {
			if !d.dc(d.s.mcu, i, v) {
				d.jump = true
				break
			}
		}
	}
	d.s.pred, d.s.pos, d.s.nbits, d.s.acc = pred, end, int(n&7), uint32(acc>>(n&^7))
	return true
}

// long löst einen Code mit mehr als 8 Bit auf (Länge<<8 | Wert); 0: ungültig.
func (h *jhuff) long(v uint16) uint16 {
	for l := 9; l <= 16; l++ {
		if c := int32(v >> uint(16-l)); c <= h.maxcode[l] {
			i := h.valptr[l] + c - h.mincode[l]
			if i < 0 || int(i) >= len(h.vals) {
				return 0
			}
			return uint16(l)<<8 | uint16(h.vals[i])
		}
	}
	return 0
}

// mcu prüft einen Bildblock-Verbund.
func (d *jdec) mcu() bool {
	if d.fastMCU() {
		return !d.jump
	}
	return d.slowMCU()
}

// slowMCU prüft Byte für Byte und findet so die genaue Stelle, ab der die Daten nicht mehr passen.
func (d *jdec) slowMCU() bool {
	for ci, c := range d.l.comps {
		for b := 0; b < d.l.blocks[ci]; b++ {
			s := d.huff(d.l.dc[c.dc])
			if d.err || s > 11 {
				return false
			}
			v := d.bits(s)
			if s > 0 && v < 1<<uint(s-1) {
				v -= 1<<uint(s) - 1
			}
			d.s.pred[ci] += v
			if d.s.pred[ci] > 2047 || d.s.pred[ci] < -2048 {
				return false
			}
			if ci == 0 && d.dc != nil && !d.dc(d.s.mcu, b, d.s.pred[0]) {
				d.jump = true
				return false
			}
			for k := 1; k < 64; {
				rs := d.huff(d.l.ac[c.ac])
				if d.err {
					return false
				}
				r, s := rs>>4, rs&15
				if s == 0 {
					if r != 15 {
						break
					}
					k += 16
					if k > 64 {
						return false
					}
					continue
				}
				if s > 10 {
					return false
				}
				k += r
				if k > 63 {
					return false
				}
				d.bits(s)
				k++
			}
			if d.err {
				return false
			}
		}
	}
	return true
}

// marker erwartet nach Bytegrenze die Marke want (Füllbytes FF davor erlaubt).
func (d *jdec) marker(want byte) bool {
	d.s.nbits = 0
	for i := 0; i < 16; i++ {
		b, ok := d.byteAt(d.s.pos)
		if !ok || b != 0xFF {
			return false
		}
		n, ok := d.byteAt(d.s.pos + 1)
		if !ok {
			return false
		}
		if n == 0xFF {
			d.s.pos++
			continue
		}
		d.s.pos += 2
		return n == want
	}
	return false
}

// run dekodiert ab dem aktuellen Zustand. snap (falls gesetzt) bekommt jeden Zustand an
// einer MCU-Grenze. Liefert, ob das Bild genau mit EOI nach allen MCUs endet.
func (d *jdec) run(snap func(jstate) bool) bool {
	for d.s.mcu < d.l.total {
		if d.l.ri > 0 && d.s.mcu > 0 && d.s.mcu%d.l.ri == 0 {
			// Neustart: Marke RSTn in Folge, Vorhersagen zurück
			if !d.marker(0xD0 + byte(d.s.rst&7)) {
				return false
			}
			d.s.rst++
			d.s.pred = [4]int32{}
		}
		if snap != nil && !snap(d.s) {
			return false
		}
		if !d.mcu() {
			return false
		}
		d.s.mcu++
		if d.stop > 0 && d.s.pos >= d.stop {
			return false
		}
	}
	return d.marker(0xD9)
}

// jpegMCUsDone ist für Tests: MCUs bis zum Fehler bzw. bis zum Ende.
func jpegCheck(get func(off int64, n int) []byte) (l *jpegLayout, whole bool, mcus int, end int64, err error) {
	l, err = parseJPEGHead(get)
	if err != nil {
		return nil, false, 0, 0, err
	}
	d := &jdec{l: l, get: get, s: jstate{pos: l.scan}}
	whole = d.run(nil)
	return l, whole, d.s.mcu, d.s.pos, nil
}

// reassembleJPEG setzt ein JPEG ab disk0 aus Bruchstücken zusammen.
func reassembleJPEG(src Reader, devSize, disk0 int64, o fragOpts, stop func() bool) (*fragResult, bool) {
	maxSize := int64(256 << 20)
	if devSize-disk0 < maxSize {
		maxSize = devSize - disk0
	}
	j := &jpegJoin{src: src, devSize: devSize, disk0: disk0, maxSize: maxSize, win: o.window(), stop: stop, m: newFragMap(disk0, maxSize)}
	j.w = newWindow(&fragReader{src, j.m}, maxSize)
	l, err := parseJPEGHead(j.w.at)
	if err != nil {
		return nil, false
	}
	j.l = l
	j.grid = make([]int32, l.bx*l.by)
	j.from = make([]int32, l.bx*l.by)
	for i := range j.from {
		j.from[i] = -1
	}
	j.d = &jdec{l: l, get: j.w.at, s: jstate{pos: l.scan}, dc: j.keepDC}
	for round := 0; !j.d.run(j.keepState); round++ {
		if round >= 64 || (stop != nil && stop()) || !j.join() {
			return nil, false
		}
	}
	return j.finish()
}

// jpegJoin setzt ein zerteiltes JPEG zusammen: dekodieren bis zum Fehler, davor die Bruchstelle und auf dem Laufwerk
// die passende Fortsetzung suchen, von dort weiter.
type jpegJoin struct {
	src                          Reader
	devSize, disk0, maxSize, win int64
	stop                         func() bool
	l                            *jpegLayout
	m                            *fragMap
	w                            *window
	d                            *jdec
	snaps                        []jstate
	weak                         int // Übergänge, die nur über die Huffman-Daten bestätigt sind
	// Gleichanteile der Helligkeitsblöcke (≈ Bild in 1/8 Größe) und aus welcher MCU sie stammen
	grid, from []int32
}

func (j *jpegJoin) keepDC(mcu, blk int, v int32) bool {
	x, y := j.l.lumaBlock(mcu, blk)
	if x < j.l.bx && y < j.l.by {
		j.grid[y*j.l.bx+x], j.from[y*j.l.bx+x] = v, int32(mcu)
	}
	return true
}

func (j *jpegJoin) keepState(s jstate) bool {
	if len(j.snaps) == 0 || j.snaps[len(j.snaps)-1].mcu != s.mcu {
		j.snaps = append(j.snaps, s)
	}
	return true
}

// stateBefore: der letzte Zustand, der vollständig vor der Grenze b liegt.
func (j *jpegJoin) stateBefore(b int64) (jstate, bool) {
	for i := len(j.snaps) - 1; i >= 0; i-- {
		if j.snaps[i].pos <= b {
			return j.snaps[i], true
		}
	}
	return jstate{}, false
}

// join sucht zur aktuellen Fehlerstelle die beste Fortsetzung und stellt den Dekoder davor.
func (j *jpegJoin) join() bool {
	e := j.d.s.pos // Fehler spätestens hier erkannt
	if e <= j.l.scan {
		return false
	}
	// Grenzkandidaten: Blockgrenzen bis 64 KiB vor dem Fehler
	back := int64(64 << 10)
	var bs []int64
	for b := e / fragBlock * fragBlock; b > j.l.scan && b >= e-back; b -= fragBlock {
		bs = append(bs, b)
	}
	bs = j.m.onDev(bs, j.devSize)
	if len(bs) == 0 {
		return false
	}
	s := j.newSearch(e, bs)
	cur := j.m.disk(bs[len(bs)-1])
	s.scan(cur+fragBlock, cur+j.win)
	s.scan(cur-j.win, cur)
	if s.best == nil {
		return false
	}
	if s.best.rst < 2 {
		j.weak++ // Fortsetzung nur über die Huffman-Daten bestätigt (keine Neustartmarken, kein Ende)
	}
	j.m.cut(s.best.b, s.best.x)
	j.w = newWindow(&fragReader{j.src, j.m}, j.maxSize)
	// neu ab dem Zustand vor der Grenze, ohne spätere Zustände
	st, _ := j.stateBefore(s.best.b)
	for len(j.snaps) > 0 && j.snaps[len(j.snaps)-1].mcu > st.mcu {
		j.snaps = j.snaps[:len(j.snaps)-1]
	}
	j.d = &jdec{l: j.l, get: j.w.at, s: st, dc: j.keepDC}
	return true
}

// finish schneidet hinter dem Bildende ab und lässt das Ergebnis vom normalen JPEG-Dekoder bestätigen.
func (j *jpegJoin) finish() (*fragResult, bool) {
	size, m, l := j.d.s.pos, j.m, j.l
	m.size = size
	last := &m.ext[len(m.ext)-1]
	last.Len = size - last.File
	if last.Len <= 0 {
		return nil, false
	}
	buf := make([]byte, size)
	if _, err := (&fragReader{j.src, m}).ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, false
	}
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil || img.Bounds().Dx() != l.w || img.Bounds().Dy() != l.h {
		return nil, false
	}
	res := &fragResult{m: m, frags: len(m.ext)}
	res.proof = fmt.Sprintf("%d Bruchstücke; Huffman-Daten lückenlos, genau %d Bildblöcke bis zum Ende", res.frags, l.total)
	if l.ri > 0 {
		res.proof += fmt.Sprintf(", %d Neustartmarken in Folge", (l.total-1)/l.ri)
	}
	res.proof += fmt.Sprintf("; JPEG-Dekoder fehlerfrei, %d×%d wie im Kopf", l.w, l.h)
	if j.weak > 0 {
		// Ohne Neustartmarken kann Bildinhalt eines anderen Fotos mit gleichen Tabellen ebenso
		// gültig dekodieren – die Wahl ist dann plausibel, aber nicht bewiesen.
		res.unsure = int64(j.weak)
		res.proof += fmt.Sprintf("; %d Übergang/Übergänge ohne Neustartmarken nur über die Huffman-Daten bestätigt", j.weak)
	}
	return res, true
}

// jpegSearch ist die Suche nach der Fortsetzung zu einer Fehlerstelle.
type jpegSearch struct {
	*jpegJoin
	e      int64       // Fehlerstelle
	starts []jpegStart // mögliche Grenzen davor
	head   []byte      // Dateiinhalt ab headAt bis zur letzten Grenze
	headAt int64
	best   *jpegCand
	marks  sync.Pool // *dcMarks, je Arbeiter einer
}

// dcMarks hält die Gleichanteile eines Versuchs. Gültig ist, was die laufende Nummer trägt – so muss zwischen den
// vielen Versuchen nichts gelöscht werden.
type dcMarks struct {
	run  int32
	seen []int32
	v    []int32
}

func (s *jpegSearch) newMarks() *dcMarks {
	m, _ := s.marks.Get().(*dcMarks)
	if m == nil {
		n := s.l.bx * s.l.by
		m = &dcMarks{seen: make([]int32, n), v: make([]int32, n)}
	}
	m.run++
	return m
}

type jpegStart struct {
	b      int64  // Grenze
	st     jstate // letzter Zustand davor
	smooth float64
}

// newSearch bereitet alles vor, was für jede Stelle auf dem Laufwerk gleich ist.
func (j *jpegJoin) newSearch(e int64, bs []int64) *jpegSearch {
	s := &jpegSearch{jpegJoin: j, e: e, headAt: e}
	top := int64(0)
	for _, b := range bs {
		st, ok := j.stateBefore(b)
		if !ok {
			continue
		}
		s.starts = append(s.starts, jpegStart{b, st, j.smoothness(st)})
		if st.pos < s.headAt {
			s.headAt = st.pos
		}
		if b > top {
			top = b
		}
	}
	if top > s.headAt {
		s.head = append(s.head, j.w.at(s.headAt, int(top-s.headAt))...)
	}
	return s
}

type jpegCand struct {
	b, x    int64 // Grenze in der Datei, Fortsetzung auf dem Laufwerk
	mcus    int
	rst     int
	score   float64
	limit   float64 // bis hierher gilt der Übergang als glatt
	partial bool    // bricht später ab – vermutlich die nächste Grenze (kurzes Stück)
}

func (s *jpegSearch) scan(from, to int64) {
	fragDiskAll(s.src, s.devSize, from, to, s.disk0, s.stop, func(x int64, at func(off int64, n int) []byte) (found []*jpegCand) {
		// Komprimierte Bilddaten sind dicht; Leeres und Text (dekodieren als „glattes“ Bild
		// oft lange fehlerfrei) scheiden gleich aus – außer das Bildende liegt hier.
		if h := at(x, 512); len(h) < 512 || (emptyOrText(h) && !bytes.Contains(h, []byte{0xFF, 0xD9})) {
			return nil
		}
		if deadEnd(at(x, fragBlock), s.l.ri > 0) {
			return nil
		}
		for _, a := range s.starts {
			if x == s.m.disk(a.b) || s.m.used(x, a.b) {
				continue // gleiche Lage wie bisher: das ist das gescheiterte Stück selbst
			}
			if c := s.try(a, x, at); c != nil {
				found = append(found, c)
			}
		}
		return found
	}, func(found []*jpegCand) {
		for _, c := range found {
			if s.best == nil || c.better(s.best) {
				s.best = c
			}
		}
	})
}

// deadEnd: Im ersten Block steht eine Marke, die in den Bilddaten nicht vorkommen darf, und davor kein Bildende. Ab hier
// käme try nie über diesen Block hinaus und würde verwerfen. Das trifft fast alles, was nicht aus einem JPEG stammt.
func deadEnd(b []byte, restarts bool) bool {
	for i := 0; ; i++ {
		k := bytes.IndexByte(b[i:], 0xFF)
		if i += k; k < 0 || i+2 >= len(b) || i+2 >= fragBlock {
			return false
		}
		switch n := b[i+1]; {
		case n == 0 || n == 0xFF || restarts && n >= 0xD0 && n <= 0xD7:
		case n == 0xD9:
			return false
		default:
			return true
		}
	}
}

// try dekodiert ab der Grenze a.b mit den Daten bei x weiter; nil: passt nicht. Läuft auf mehreren Kernen zugleich.
func (s *jpegSearch) try(a jpegStart, x int64, at func(off int64, n int) []byte) *jpegCand {
	b, st, bl := a.b, a.st, a.smooth
	l := s.l
	loc := s.newMarks()
	defer s.marks.Put(loc)
	var sum float64
	n := 0
	d := &jdec{l: l, s: st, stop: s.e + 16<<10}
	d.get = func(off int64, n int) []byte {
		if off >= b {
			return at(x+off-b, n)
		}
		from, to := off-s.headAt, off-s.headAt+int64(n)
		if to > b-s.headAt {
			to = b - s.headAt // nie über die Grenze hinaus
		}
		if to > int64(len(s.head)) {
			to = int64(len(s.head)) // dahinter nicht lesbar
		}
		if from >= to {
			return nil
		}
		return s.head[from:to]
	}
	d.dc = func(mcu, blk int, v int32) bool {
		bx, by := l.lumaBlock(mcu, blk)
		if bx >= l.bx || by >= l.by {
			return true
		}
		loc.seen[by*l.bx+bx], loc.v[by*l.bx+bx] = loc.run, v
		if a, ok := s.above(st, loc, bx, by); ok && n < 4*l.bx {
			sum += math.Abs(float64(v - a))
			n++
			// Mit Neustartmarken entscheiden die Marken (eine echte Kante darf
			// springen); ohne sie bricht ein Sprung ab.
			if l.ri == 0 && n >= 16 && sum/float64(n) > 3*bl+16 {
				return false // springt: falsche Fortsetzung
			}
		}
		return true
	}
	whole := d.run(nil)
	c := &jpegCand{b: b, x: x, mcus: d.s.mcu - st.mcu, rst: d.s.rst - st.rst, score: 1e9, limit: 1.5*bl + 8}
	if n > 0 {
		c.score = sum / float64(n)
	}
	// Fortsetzung muss deutlich über die bisherige Fehlerstelle tragen.
	if !whole && (d.err || d.s.pos < d.stop) {
		// Bricht sie später ab, kann dort schon die nächste Grenze liegen (kurzes
		// Bruchstück) – nur mit glattem Übergang, über einen ganzen Block und über die
		// bisherige Fehlerstelle hinaus.
		if d.jump || d.s.pos <= s.e || d.s.pos < b+fragBlock || n < 16 || c.score > c.limit {
			return nil
		}
		c.partial = true
	}
	return c
}

// above: Gleichanteil des Blocks darüber. In echten Fotos ändern sich benachbarte Blöcke wenig, an einer falschen
// Fortsetzung springen sie.
func (s *jpegSearch) above(st jstate, loc *dcMarks, x, y int) (int32, bool) {
	if y == 0 {
		return 0, false
	}
	i := (y-1)*s.l.bx + x
	if loc.seen[i] == loc.run {
		return loc.v[i], true
	}
	if s.from[i] >= 0 && int(s.from[i]) < st.mcu {
		return s.grid[i], true
	}
	return 0, false
}

// smoothness: mittlerer Sprung zwischen übereinanderliegenden Blöcken in den letzten Zeilen vor st.
func (j *jpegJoin) smoothness(st jstate) float64 {
	l, from := j.l, j.from
	var sum, n float64
	for y := 1; y < l.by; y++ {
		for x := 0; x < l.bx; x++ {
			i := y*l.bx + x
			if from[i] >= 0 && int(from[i]) < st.mcu && from[i-l.bx] >= 0 && int(from[i]) >= st.mcu-3*l.mcusX {
				sum += math.Abs(float64(j.grid[i] - j.grid[i-l.bx]))
				n++
			}
		}
	}
	if n == 0 {
		return 64
	}
	return sum / n
}

// better – Rangfolge: über Neustartmarken bestätigt; dann glatter Übergang; dann die Grenze nahe der Fehlerstelle
// (fremde Daten fallen meist bald auf); dann der glattere Übergang.
func (c *jpegCand) better(o *jpegCand) bool {
	marks, omarks := c.rst >= 2, o.rst >= 2
	flat, oflat := c.score <= c.limit, o.score <= c.limit // beide am selben Maß
	switch {
	case marks != omarks:
		return marks
	case c.partial != o.partial:
		return !c.partial
	case c.partial && flat && oflat && c.score != o.score:
		return c.score < o.score
	case flat != oflat:
		return flat
	case flat && c.b != o.b:
		return c.b > o.b
	case c.score != o.score:
		return c.score < o.score
	}
	return c.mcus > o.mcus
}
