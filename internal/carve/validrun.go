package carve

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"sync"
)

// Ein Blick in eine stepTable überspringt alles, was in den nächsten stepBits Bits vollständig enthalten ist. Die Werte der
// Koeffizienten braucht die Prüfung nicht, nur ihre Zahl.
// Aufbau: verbrauchte Bits | Koeffizienten<<4 | Blockende<<11. 64 Koeffizienten sind immer zu viele: einzeln entschlüsseln.
const (
	stepBits = 13
	stepSlow = 64 << 4
)

type stepTable [1 << stepBits]uint16

// stepCache hält die zuletzt gebauten Tabellen: Die meisten Kameras schreiben in jedes Foto dieselben Codes.
var stepCache struct {
	sync.Mutex
	m map[string]*stepTable
}

// stepsFor liefert die Tabelle für Wechselanteile, mit dc die für den Anfang eines Blocks.
func stepsFor(dc, ac *jhuff) *stepTable {
	key := ac.key
	if dc != nil {
		key = dc.key + "|" + key
	}
	c := &stepCache
	c.Lock()
	t := c.m[key]
	c.Unlock()
	if t != nil {
		return t
	}
	t = newSteps(dc, ac)
	c.Lock()
	if c.m == nil || len(c.m) >= 64 { // 64 Tabellen: 1 MiB
		c.m = map[string]*stepTable{}
	}
	c.m[key] = t
	c.Unlock()
	return t
}

// newSteps baut die Tabelle für Wechselanteile, mit dc die für den Anfang eines Blocks (Gleichanteil und was danach passt).
func newSteps(dc, ac *jhuff) *stepTable {
	t := new(stepTable)
	for i := range t {
		v := uint32(i) << (32 - stepBits)
		used, coef, end := uint32(0), uint32(0), uint32(0)
		if dc != nil {
			f := uint32(dc.first(v))
			if used, coef = f>>8+f&0xFF, 1; f == 0 || f&0xFF > 11 || used > stepBits {
				t[i] = stepSlow
				continue
			}
		}
		for end == 0 {
			f := uint32(ac.first(v << used))
			n, run, size := f>>8, f>>4&15, f&15
			add := run + 1
			if size == 0 && run != 15 {
				add, end = 0, 1
			}
			if f == 0 || used+n+size > stepBits || size > 10 || coef+add > 63 {
				end = 0
				break
			}
			used, coef = used+n+size, coef+add
		}
		if t[i] = uint16(used | coef<<4 | end<<11); used == 0 {
			t[i] = stepSlow
		}
	}
	return t
}

// first entschlüsselt den Code am Anfang von v (Länge<<8 | Wert, 0 = ungültig).
func (h *jhuff) first(v uint32) uint16 {
	if f := h.fast[v>>24]; f != 0 {
		return f
	}
	return h.long(uint16(v >> 16))
}

// huffBlock: Tabellen für einen Bildblock.
type huffBlock struct {
	start, steps *stepTable
	dc, ac       *jhuff
}

// huffSeq: die Blöcke der Reihe nach, mehrere Verbünde hintereinander. tabs[2*b] gilt mitten in Block b, tabs[2*b+1] an dessen
// Anfang. Nach n Blöcken geht es von vorn los; dahinter ist Platz für die Blöcke, die both und alone in einer Runde schaffen.
type huffSeq struct {
	tabs   [128]*stepTable
	blocks []huffBlock // eines Verbunds
	n      uint
}

func newHuffSeq(blocks []huffBlock) *huffSeq {
	q := &huffSeq{blocks: blocks}
	for q.n < 32 {
		q.n += uint(len(blocks))
	}
	for i := range q.tabs[:2*(q.n+huffAhead)] {
		if q.tabs[i] = blocks[i/2%len(blocks)].steps; i%2 == 1 {
			q.tabs[i] = blocks[i/2%len(blocks)].start
		}
	}
	return q
}

const huffAhead = 8

// huffRun prüft einen Abschnitt Bilddaten (ohne Stopfbytes): Er muss genau die erwartete Zahl von Bildblöcken enthalten
// und danach höchstens Füllbits.
type huffRun struct {
	b     []byte // Abschnitt samt Polster, geladen wird immer 8 Bytes auf einmal
	size  int
	last  uint // letzte Stelle (in Bits), ab der sich laden lässt
	seq   *huffSeq
	left  uint // so viele Blöcke fehlen noch, gerechnet ab Block 0 der Folge
	bi    uint // laufender Block der Folge
	pos   uint // in Bits
	k     uint // nächster Koeffizient, 0 = Blockanfang
	ended bool
	ok    bool
}

func (r *huffRun) start(seg []byte, mcus int) {
	r.b, r.size, r.left = append(seg, make([]byte, 16)...), len(seg), uint(mcus*len(r.seq.blocks))
	r.last = uint(len(r.b)-8) * 8
	r.bi, r.pos, r.k, r.ended, r.ok = 0, 0, 0, false, false
}

// wrap: Die Folge der Blöcke beginnt von vorn.
func (r *huffRun) wrap() {
	if r.bi >= r.seq.n {
		r.bi, r.left = r.bi-r.seq.n, r.left-r.seq.n
	}
}

// quick: Bis zum Ende ist es weit genug für eine Runde von both oder alone.
func (r *huffRun) quick() bool {
	r.wrap()
	return !r.ended && r.pos <= r.last && r.left > r.bi+huffAhead
}

// single macht einen Schritt, mit dem both und alone nicht zurechtkommen: langer Code, 64. Koeffizient, Ende des Abschnitts.
func (r *huffRun) single() {
	if r.ended {
		return
	}
	r.ended = true // bis sich zeigt, dass der Code gültig ist
	if r.pos > r.last {
		return
	}
	r.wrap()
	at := 2 * r.bi
	if r.k == 0 {
		at++
	}
	w := binary.BigEndian.Uint64(r.b[r.pos>>3:]) << (r.pos & 7)
	e := uint(r.seq.tabs[at&127][w>>(64-stepBits)])
	if k := r.k + e>>4&127; k < 64 || k == 64 && e>>11 == 0 && e != stepSlow { // nach dem 64. steht kein Blockende mehr
		r.pos, r.k = r.pos+e&15, k
		if e>>11 != 0 {
			r.k = 64
		}
	} else if !r.code(uint32(w >> 32)) {
		return
	}
	if r.ended = false; r.k == 64 {
		r.k = 0
		if r.bi++; r.bi == r.left {
			r.ended, r.ok = true, int(r.pos+7)>>3 == r.size
		}
	}
}

// code überspringt genau einen Code, v beginnt damit; false: ungültig.
func (r *huffRun) code(v uint32) bool {
	c := &r.seq.blocks[r.bi%uint(len(r.seq.blocks))]
	if r.k == 0 {
		f := uint(c.dc.first(v))
		r.pos, r.k = r.pos+f>>8+f&0xFF, 1
		return f != 0 && f&0xFF <= 11
	}
	f := uint(c.ac.first(v))
	run, size := f>>4&15, f&15
	add := run + 1
	if size == 0 && run != 15 {
		add = 64 - r.k
	}
	r.pos, r.k = r.pos+f>>8+size, r.k+add
	return f != 0 && size <= 10 && r.k <= 64
}

// alone prüft ein Stück eines Abschnitts (rund 64 KiB). Danach ist vielleicht ein zweites Foto da, siehe both.
func (r *huffRun) alone() {
	for stop := r.pos + 64<<13; !r.ended && r.pos < stop; {
		for r.quick() && r.pos < stop {
			tabs, pos, k, bi := &r.seq.tabs, r.pos, r.k, r.bi
			at := 2 * bi
			if k == 0 {
				at++
			}
			t := tabs[at&127]
			w := binary.BigEndian.Uint64(r.b[pos>>3:]) << (pos & 7)
			for i := 0; i < 4; i++ {
				e := uint(t[w>>(64-stepBits)])
				if k += e >> 4 & 127; k > 63 {
					k -= e >> 4 & 127
					break
				}
				end := e >> 11
				w, pos, k, bi = w<<(e&15), pos+e&15, k&(end-1), bi+end
				t = tabs[(2*bi+end)&127]
			}
			if pos == r.pos {
				break
			}
			r.pos, r.k, r.bi = pos, k, bi
		}
		r.single()
	}
}

// both prüft zwei Abschnitte verschränkt, bis einer fertig ist. Jeder Schritt wartet auf den vorigen im selben Abschnitt;
// der andere nützt diese Zeit, zusammen geht es dadurch deutlich schneller als nacheinander. Am Blockende wird nur gerechnet
// und nicht verzweigt: Wann es kommt, kann der Prozessor nicht vorhersagen, und jeder Irrtum kostet mehr als ein Schritt.
func (r *huffRun) both(q *huffRun) {
	for !r.ended && !q.ended {
		for r.quick() && q.quick() {
			if !r.round(q) {
				break
			}
		}
		r.single()
		q.single()
	}
}

// round: vier Schritte in beiden Abschnitten; false: single muss weiterhelfen.
func (r *huffRun) round(q *huffRun) bool {
	rtabs, rp, rk, ri := &r.seq.tabs, r.pos, r.k, r.bi
	qtabs, qp, qk, qi := &q.seq.tabs, q.pos, q.k, q.bi
	rt, qt := rtabs[2*ri&127], qtabs[2*qi&127]
	if rk == 0 {
		rt = rtabs[(2*ri+1)&127]
	}
	if qk == 0 {
		qt = qtabs[(2*qi+1)&127]
	}
	rb, rlast, rmax := r.b, r.last, minU(r.seq.n, r.left-huffAhead)
	qb, qlast, qmax := q.b, q.last, minU(q.seq.n, q.left-huffAhead)
	ok := true
	for rp <= rlast && qp <= qlast && ri < rmax && qi < qmax {
		rw := binary.BigEndian.Uint64(rb[rp>>3:]) << (rp & 7) // mindestens 57 Bits, genug für vier Schritte
		qw := binary.BigEndian.Uint64(qb[qp>>3:]) << (qp & 7)
		re, qe := uint(rt[rw>>(64-stepBits)]), uint(qt[qw>>(64-stepBits)])
		ra, qa := rk+re>>4&127, qk+qe>>4&127
		if ra|qa > 63 {
			ok = false
			break
		}
		rn, qn := re>>11, qe>>11
		rw, rp, rk, ri = rw<<(re&15), rp+re&15, ra&(rn-1), ri+rn
		qw, qp, qk, qi = qw<<(qe&15), qp+qe&15, qa&(qn-1), qi+qn
		rt, qt = rtabs[(2*ri+rn)&127], qtabs[(2*qi+qn)&127]
		re, qe = uint(rt[rw>>(64-stepBits)]), uint(qt[qw>>(64-stepBits)])
		ra, qa = rk+re>>4&127, qk+qe>>4&127
		if ra|qa > 63 {
			ok = false
			break
		}
		rn, qn = re>>11, qe>>11
		rw, rp, rk, ri = rw<<(re&15), rp+re&15, ra&(rn-1), ri+rn
		qw, qp, qk, qi = qw<<(qe&15), qp+qe&15, qa&(qn-1), qi+qn
		rt, qt = rtabs[(2*ri+rn)&127], qtabs[(2*qi+qn)&127]
		re, qe = uint(rt[rw>>(64-stepBits)]), uint(qt[qw>>(64-stepBits)])
		ra, qa = rk+re>>4&127, qk+qe>>4&127
		if ra|qa > 63 {
			ok = false
			break
		}
		rn, qn = re>>11, qe>>11
		rw, rp, rk, ri = rw<<(re&15), rp+re&15, ra&(rn-1), ri+rn
		qw, qp, qk, qi = qw<<(qe&15), qp+qe&15, qa&(qn-1), qi+qn
		rt, qt = rtabs[(2*ri+rn)&127], qtabs[(2*qi+qn)&127]
		re, qe = uint(rt[rw>>(64-stepBits)]), uint(qt[qw>>(64-stepBits)])
		ra, qa = rk+re>>4&127, qk+qe>>4&127
		if ra|qa > 63 {
			ok = false
			break
		}
		rn, qn = re>>11, qe>>11
		rw, rp, rk, ri = rw<<(re&15), rp+re&15, ra&(rn-1), ri+rn
		qw, qp, qk, qi = qw<<(qe&15), qp+qe&15, qa&(qn-1), qi+qn
		rt, qt = rtabs[(2*ri+rn)&127], qtabs[(2*qi+qn)&127]
	}
	r.pos, r.k, r.bi, q.pos, q.k, q.bi = rp, rk, ri, qp, qk, qi
	return ok
}

func minU(a, b uint) uint {
	if a < b {
		return a
	}
	return b
}

// photoScan prüft die Bilddaten eines Fotos: zwischen den Neustartmarken gültige Codes für genau die erwartete Zahl von
// Bildblöcken, die Marken in Folge, am Schluss das Bildende.
type photoScan struct {
	huffRun
	rest []byte // ab dem nächsten Abschnitt
	buf  []byte // für einen Abschnitt ohne Stopfbytes, nur solange das Foto geprüft wird
	todo int    // Verbünde ab dem nächsten Abschnitt
	ri   int    // Verbünde je Abschnitt
	rst  byte
	good bool
	done chan struct{} // geschlossen, sobald good feststeht
}

func newPhotoScan(l *jpegLayout, b []byte) *photoScan {
	s := &photoScan{rest: b, todo: l.total, ri: l.ri, done: make(chan struct{})}
	var blocks []huffBlock
	for i, c := range l.comps {
		dc, ac := l.dc[c.dc], l.ac[c.ac]
		for j := 0; j < l.blocks[i]; j++ {
			blocks = append(blocks, huffBlock{stepsFor(dc, ac), ac.steps, dc, ac})
		}
	}
	s.seq = newHuffSeq(blocks)
	return s
}

// next bereitet den nächsten Abschnitt vor; false: Das Foto ist fertig geprüft.
func (s *photoScan) next() bool {
	if cap(s.buf) < len(s.rest)+16 && s.b == nil {
		s.buf = make([]byte, 0, (len(s.rest)+16)*5/4)
	}
	seg, b := s.buf[:0], s.rest
	for { // bis zur nächsten Marke, ohne die Stopfbytes
		k := bytes.IndexByte(b, 0xFF)
		if k < 0 || k+1 >= len(b) {
			return false
		}
		if b[k+1] != 0 {
			seg, b = append(seg, b[:k]...), b[k:]
			break
		}
		seg, b = append(seg, b[:k+1]...), b[k+2:]
	}
	n, mark := s.todo, byte(0xD9)
	if s.ri > 0 && n > s.ri {
		n, mark = s.ri, 0xD0+s.rst&7
	}
	if b[1] != mark || n == 0 {
		return false
	}
	s.rest, s.todo, s.rst = b[2:], s.todo-n, s.rst+1
	s.start(seg, n)
	return true
}

// step prüft zwei Fotos ein Stück weiter (q darf fehlen) und meldet, welche fertig sind.
func (s *photoScan) step(q *photoScan) (sDone, qDone bool) {
	defer func() {
		if recover() != nil { // dann entscheidet der vollständige Dekoder
			sDone, qDone = true, true
		}
	}()
	if q == nil {
		s.alone()
		return s.finished(), false
	}
	s.both(&q.huffRun)
	return s.finished(), q.finished()
}

func (s *photoScan) finished() bool {
	if !s.ended {
		return false
	}
	if s.ok && s.todo > 0 {
		return !s.next()
	}
	s.good = s.ok
	return true
}

// photoQueue verteilt die Fotos auf alle Kerne, je Kern möglichst zwei zugleich.
type photoQueue struct {
	sync.Mutex
	wait []*photoScan
	busy int // so viele Kerne prüfen gerade
	solo int // so viele davon haben nur ein Foto und nehmen gleich das nächste dazu
}

var photos photoQueue

func (p *photoQueue) check(s *photoScan) bool {
	p.Lock()
	p.wait = append(p.wait, s)
	if p.busy < runtime.GOMAXPROCS(0) && len(p.wait) > p.solo {
		p.busy++
		go p.work()
	}
	p.Unlock()
	<-s.done
	return s.good
}

// work prüft Fotos, bis keine mehr warten. buf sind Puffer, die gerade kein Foto braucht.
func (p *photoQueue) work() {
	var a, b *photoScan
	var buf [][]byte
	finish := func(s *photoScan) {
		buf, s.buf, s.b = append(buf, s.buf), nil, nil
		close(s.done)
	}
	solo := 0
	for {
		if a == nil {
			a, b = b, nil
		}
		p.Lock()
		p.solo -= solo
		if a == nil {
			a = p.take()
		}
		if b == nil {
			b = p.take()
		}
		if a == nil {
			p.busy--
			p.Unlock()
			return
		}
		if solo = 0; b == nil {
			solo = 1
		}
		p.solo += solo
		p.Unlock()
		for _, s := range []**photoScan{&a, &b} {
			if *s == nil || (*s).b != nil {
				continue
			}
			if n := len(buf); n > 0 {
				(*s).buf, buf = buf[n-1], buf[:n-1]
			}
			if !(*s).next() {
				finish(*s)
				*s = nil
			}
		}
		if a == nil {
			continue
		}
		aDone, bDone := a.step(b)
		if aDone {
			finish(a)
			a = nil
		}
		if bDone && b != nil {
			finish(b)
			b = nil
		}
	}
}

func (p *photoQueue) take() (s *photoScan) {
	if len(p.wait) > 0 {
		s, p.wait = p.wait[0], p.wait[1:]
	}
	return s
}
