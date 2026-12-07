package carve

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"io"
	"math"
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
					l.ac[th] = h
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
}

func (d *jdec) byteAt(off int64) (byte, bool) {
	b := d.get(off, 1)
	if len(b) == 0 {
		return 0, false
	}
	return b[0], true
}

// bit liefert das nächste Bit; Marken im Datenstrom sind Fehler.
func (d *jdec) bit() int {
	if d.s.nbits == 0 {
		b, ok := d.byteAt(d.s.pos)
		if !ok {
			d.err = true
			return 0
		}
		if b == 0xFF {
			n, ok := d.byteAt(d.s.pos + 1)
			if !ok || n != 0 {
				d.err = true
				return 0
			}
			d.s.pos += 2
		} else {
			d.s.pos++
		}
		d.s.acc, d.s.nbits = uint32(b), 8
	}
	d.s.nbits--
	return int(d.s.acc>>uint(d.s.nbits)) & 1
}

func (d *jdec) bits(n int) int32 {
	v := int32(0)
	for i := 0; i < n && !d.err; i++ {
		v = v<<1 | int32(d.bit())
	}
	return v
}

func (d *jdec) huff(h *jhuff) int {
	code := int32(0)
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

// mcu prüft einen Bildblock-Verbund.
func (d *jdec) mcu() bool {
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
	m := newFragMap(disk0, maxSize)
	w := newWindow(&fragReader{src, m}, maxSize)
	l, err := parseJPEGHead(w.at)
	if err != nil {
		return nil, false
	}
	win := o.window()
	res := &fragResult{}
	var snaps []jstate
	weak := 0
	// Gleichanteile der Helligkeitsblöcke (≈ Bild in 1/8 Größe) und aus welcher MCU sie stammen
	grid := make([]int32, l.bx*l.by)
	from := make([]int32, l.bx*l.by)
	for i := range from {
		from[i] = -1
	}
	rec := func(mcu, blk int, v int32) bool {
		x, y := l.lumaBlock(mcu, blk)
		if x < l.bx && y < l.by {
			grid[y*l.bx+x], from[y*l.bx+x] = v, int32(mcu)
		}
		return true
	}
	d := &jdec{l: l, get: w.at, s: jstate{pos: l.scan}, dc: rec}
	record := func(s jstate) bool {
		if len(snaps) == 0 || snaps[len(snaps)-1].mcu != s.mcu {
			snaps = append(snaps, s)
		}
		return true
	}
	for round := 0; ; round++ {
		if d.run(record) {
			break
		}
		if round >= 64 || (stop != nil && stop()) {
			return nil, false
		}
		e := d.s.pos // Fehler spätestens hier erkannt
		if e <= l.scan {
			return nil, false
		}
		// Grenzkandidaten: Blockgrenzen bis 64 KiB (oder 2 Neustartintervalle) vor dem Fehler
		back := int64(64 << 10)
		var bs []int64
		for b := e / fragBlock * fragBlock; b > l.scan && b >= e-back; b -= fragBlock {
			bs = append(bs, b)
		}
		bs = m.onDev(bs, devSize)
		if len(bs) == 0 {
			return nil, false
		}
		// je Grenze der letzte Zustand vollständig davor
		startOf := func(b int64) (jstate, bool) {
			for i := len(snaps) - 1; i >= 0; i-- {
				if snaps[i].pos <= b {
					return snaps[i], true
				}
			}
			return jstate{}, false
		}
		type cand struct {
			b, x    int64
			mcus    int
			whole   bool
			rst     int
			score   float64
			partial bool  // bricht später ab – vermutlich die nächste Grenze (kurzes Stück)
			pos     int64 // so weit trägt die Fortsetzung
		}
		var best cand
		bestOK := false
		// Übergang glatt? Gleichanteil jedes neuen Blocks gegen den Block darüber – in echten
		// Fotos ändern sich benachbarte Blöcke wenig, an einer falschen Fortsetzung springen sie.
		above := func(st jstate, loc map[int]int32, x, y int) (int32, bool) {
			if y == 0 {
				return 0, false
			}
			i := (y-1)*l.bx + x
			if v, ok := loc[i]; ok {
				return v, true
			}
			if from[i] >= 0 && int(from[i]) < st.mcu {
				return grid[i], true
			}
			return 0, false
		}
		base := func(st jstate) float64 {
			var sum, n float64
			for y := 1; y < l.by; y++ {
				for x := 0; x < l.bx; x++ {
					i := y*l.bx + x
					if from[i] >= 0 && int(from[i]) < st.mcu && from[i-l.bx] >= 0 && int(from[i]) >= st.mcu-3*l.mcusX {
						sum += math.Abs(float64(grid[i] - grid[i-l.bx]))
						n++
					}
				}
			}
			if n == 0 {
				return 64
			}
			return sum / n
		}
		baseOf := map[int]float64{}
		cur := m.disk(bs[len(bs)-1])
		try := func(from, to int64) bool {
			return fragDisk(src, devSize, from, to, disk0, stop, func(x int64, at func(off int64, n int) []byte) bool {
				// Komprimierte Bilddaten sind dicht; Leeres und Text (dekodieren als „glattes“ Bild
				// oft lange fehlerfrei) scheiden gleich aus – außer das Bildende liegt hier.
				if h := at(x, 512); len(h) < 512 || (emptyOrText(h) && !bytes.Contains(h, []byte{0xFF, 0xD9})) {
					return false
				}
				for _, b := range bs {
					st, ok := startOf(b)
					if !ok || x == m.disk(b) || m.used(x, b) {
						continue // gleiche Lage wie bisher: das ist das gescheiterte Stück selbst
					}
					get := func(off int64, n int) []byte {
						if off >= b {
							return at(x+off-b, n)
						}
						return w.at(off, n)
					}
					bl, ok := baseOf[st.mcu]
					if !ok {
						bl = base(st)
						baseOf[st.mcu] = bl
					}
					loc := map[int]int32{}
					var sum float64
					n := 0
					dd := &jdec{l: l, get: get, s: st, stop: e + 16<<10}
					dd.dc = func(mcu, blk int, v int32) bool {
						bx, by := l.lumaBlock(mcu, blk)
						if bx >= l.bx || by >= l.by {
							return true
						}
						loc[by*l.bx+bx] = v
						if a, ok := above(st, loc, bx, by); ok && n < 4*l.bx {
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
					whole := dd.run(nil)
					got := dd.s.mcu - st.mcu
					sc := 1e9
					if n > 0 {
						sc = sum / float64(n)
					}
					// Fortsetzung muss deutlich über die bisherige Fehlerstelle tragen.
					partial := false
					if !whole && (dd.err || dd.s.pos < dd.stop) {
						// Bricht sie später ab, kann dort schon die nächste Grenze liegen (kurzes
						// Bruchstück) – nur mit glattem Übergang, über einen ganzen Block und über die
						// bisherige Fehlerstelle hinaus.
						if dd.jump || dd.s.pos <= e || dd.s.pos < b+fragBlock || n < 16 || sc > 1.5*bl+8 {
							continue
						}
						partial = true
					}
					c := cand{b, x, got, whole, dd.s.rst - st.rst, sc, partial, dd.s.pos}
					// Rangfolge: über Neustartmarken bestätigt; dann glatter Übergang; dann die
					// Grenze nahe der Fehlerstelle (fremde Daten fallen meist bald auf); dann der
					// glattere Übergang.
					better := !bestOK
					if bestOK {
						cs, bs2 := c.rst >= 2, best.rst >= 2
						ca, ba := c.score <= 1.5*bl+8, best.score <= 1.5*bl+8
						switch {
						case cs != bs2:
							better = cs
						case c.partial != best.partial:
							better = !c.partial
						case c.partial && ca && ba && c.score != best.score:
							better = c.score < best.score
						case ca != ba:
							better = ca
						case ca && c.b != best.b:
							better = c.b > best.b
						case c.score != best.score:
							better = c.score < best.score
						default:
							better = c.mcus > best.mcus
						}
					}
					if better {
						best, bestOK = c, true
					}
				}
				return false
			})
		}
		try(cur+fragBlock, cur+win)
		try(cur-win, cur)
		if !bestOK {
			return nil, false
		}
		if best.rst < 2 {
			weak++ // Fortsetzung nur über die Huffman-Daten bestätigt (keine Neustartmarken, kein Ende)
		}
		m.cut(best.b, best.x)
		w = newWindow(&fragReader{src, m}, maxSize)
		// neu ab dem Zustand vor der Grenze, ohne spätere Zustände
		st, _ := startOf(best.b)
		for len(snaps) > 0 && snaps[len(snaps)-1].mcu > st.mcu {
			snaps = snaps[:len(snaps)-1]
		}
		d = &jdec{l: l, get: w.at, s: st, dc: rec}
	}
	// Dateiende hinter EOI
	size := d.s.pos
	m.size = size
	last := &m.ext[len(m.ext)-1]
	last.Len = size - last.File
	if last.Len <= 0 {
		return nil, false
	}
	buf := make([]byte, size)
	if _, err := (&fragReader{src, m}).ReadAt(buf, 0); err != nil && err != io.EOF {
		return nil, false
	}
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil || img.Bounds().Dx() != l.w || img.Bounds().Dy() != l.h {
		return nil, false
	}
	res.m, res.frags = m, len(m.ext)
	res.proof = fmt.Sprintf("%d Bruchstücke; Huffman-Daten lückenlos, genau %d Bildblöcke bis zum Ende", res.frags, l.total)
	if l.ri > 0 {
		res.proof += fmt.Sprintf(", %d Neustartmarken in Folge", (l.total-1)/l.ri)
	}
	res.proof += fmt.Sprintf("; JPEG-Dekoder fehlerfrei, %d×%d wie im Kopf", l.w, l.h)
	if weak > 0 {
		// Ohne Neustartmarken kann Bildinhalt eines anderen Fotos mit gleichen Tabellen ebenso
		// gültig dekodieren – die Wahl ist dann plausibel, aber nicht bewiesen.
		res.unsure = int64(weak)
		res.proof += fmt.Sprintf("; %d Übergang/Übergänge ohne Neustartmarken nur über die Huffman-Daten bestätigt", weak)
	}
	return res, true
}
