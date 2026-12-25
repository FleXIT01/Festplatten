// Package zstd dekomprimiert Zstandard-Daten (RFC 8878) – eigene, rein
// lesende Implementierung ohne Wörterbücher, z. B. für zstd-komprimierte
// btrfs-Extents. Alle Längen und Tabellen werden geprüft; beschädigte Daten
// führen zu Fehlern statt Abstürzen.
package zstd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"

	"github.com/flexit01/festplatten/internal/num"
)

// ErrCorrupt meldet beschädigte Daten.
var ErrCorrupt = errors.New("zstd: beschädigte Daten")

const (
	frameMagic   = 0xFD2FB528
	maxBlockSize = 128 << 10
)

// Decode dekomprimiert alle Frames in src. limit begrenzt die Ausgabegröße (0 = 1 GiB).
func Decode(src []byte, limit int) ([]byte, error) {
	if limit <= 0 {
		limit = 1 << 30
	}
	var out []byte
	for len(src) > 0 {
		if len(src) < 4 {
			return out, ErrCorrupt
		}
		m := binary.LittleEndian.Uint32(src)
		if m&0xFFFFFFF0 == 0x184D2A50 { // überspringbarer Frame
			if len(src) < 8 {
				return out, ErrCorrupt
			}
			n := num.Len(binary.LittleEndian.Uint32(src[4:]))
			if n < 0 || 8+n > len(src) {
				return out, ErrCorrupt
			}
			src = src[8+n:]
			continue
		}
		if m != frameMagic {
			if len(out) > 0 && allZero(src) { // Auffüllung hinter dem Frame (z. B. btrfs)
				return out, nil
			}
			return out, ErrCorrupt
		}
		var err error
		var used int
		out, used, err = decodeFrame(out, src, limit)
		if err != nil {
			return out, err
		}
		src = src[used:]
	}
	return out, nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

type frameState struct {
	rep           [3]int
	huf           *hufTable
	llT, ofT, mlT *fseTable
	frameStart    int
	window        int
	literals      []byte
}

func decodeFrame(out, src []byte, limit int) ([]byte, int, error) {
	p := 4
	if p >= len(src) {
		return out, 0, ErrCorrupt
	}
	fhd := src[p]
	p++
	fcsFlag := fhd >> 6
	single := fhd&0x20 != 0
	checksum := fhd&0x04 != 0
	dictFlag := fhd & 3
	if fhd&0x08 != 0 {
		return out, 0, ErrCorrupt // reserviertes Bit
	}
	window := 0
	if !single {
		if p >= len(src) {
			return out, 0, ErrCorrupt
		}
		wd := src[p]
		p++
		wlog := 10 + uint(wd>>3)
		if wlog > 31 {
			return out, 0, ErrCorrupt
		}
		base := 1 << wlog
		window = base + (base/8)*int(wd&7)
	}
	dictSize := [4]int{0, 1, 2, 4}[dictFlag]
	if p+dictSize > len(src) {
		return out, 0, ErrCorrupt
	}
	dictID := uint32(0)
	for i := 0; i < dictSize; i++ {
		dictID |= uint32(src[p+i]) << (8 * i)
	}
	if dictID != 0 {
		return out, 0, errors.New("zstd: Wörterbücher werden nicht unterstützt")
	}
	p += dictSize
	fcsSize := [4]int{0, 2, 4, 8}[fcsFlag]
	if fcsFlag == 0 && single {
		fcsSize = 1
	}
	if p+fcsSize > len(src) {
		return out, 0, ErrCorrupt
	}
	var fcs uint64
	for i := 0; i < fcsSize; i++ {
		fcs |= uint64(src[p+i]) << (8 * i)
	}
	if fcsSize == 2 {
		fcs += 256
	}
	p += fcsSize
	if single {
		window = int(fcs)
	}
	if fcsSize > 0 && fcs > uint64(limit-len(out)) {
		return out, 0, fmt.Errorf("zstd: Ausgabe (%d Bytes) überschreitet die Grenze", fcs)
	}
	fs := &frameState{rep: [3]int{1, 4, 8}, frameStart: len(out), window: window}
	for {
		if p+3 > len(src) {
			return out, 0, ErrCorrupt
		}
		bh := uint32(src[p]) | uint32(src[p+1])<<8 | uint32(src[p+2])<<16
		p += 3
		last := bh&1 != 0
		typ := (bh >> 1) & 3
		size := int(bh >> 3)
		switch typ {
		case 0: // roh
			if p+size > len(src) || len(out)+size > limit {
				return out, 0, ErrCorrupt
			}
			out = append(out, src[p:p+size]...)
			p += size
		case 1: // RLE
			if p >= len(src) || len(out)+size > limit || size > maxBlockSize {
				return out, 0, ErrCorrupt
			}
			b := src[p]
			for i := 0; i < size; i++ {
				out = append(out, b)
			}
			p++
		case 2:
			if size > maxBlockSize || p+size > len(src) {
				return out, 0, ErrCorrupt
			}
			var err error
			out, err = fs.block(out, src[p:p+size], limit)
			if err != nil {
				return out, 0, err
			}
			p += size
		default:
			return out, 0, ErrCorrupt
		}
		if last {
			break
		}
	}
	if fcsSize > 0 && uint64(len(out)-fs.frameStart) != fcs {
		return out, 0, fmt.Errorf("zstd: Größe %d statt %d", len(out)-fs.frameStart, fcs)
	}
	if checksum {
		if p+4 > len(src) {
			return out, 0, ErrCorrupt
		}
		if uint32(xxh64(out[fs.frameStart:])) != binary.LittleEndian.Uint32(src[p:]) {
			return out, 0, errors.New("zstd: Prüfsumme falsch")
		}
		p += 4
	}
	return out, p, nil
}

// ---------- Bitleser ----------

// fwdBits liest Bits vorwärts (LSB zuerst) – für Tabellenbeschreibungen.
type fwdBits struct {
	b   []byte
	pos int // Bitposition
}

func (r *fwdBits) peek(n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		bp := r.pos + i
		if bp/8 < len(r.b) && r.b[bp/8]>>(bp%8)&1 != 0 {
			v |= 1 << i
		}
	}
	return v
}

func (r *fwdBits) skip(n int) { r.pos += n }

// revBits liest einen rückwärts geschriebenen Bitstrom (Huffman, FSE, Sequenzen).
type revBits struct {
	in       []byte
	off      int // noch nicht geladene Bytes: in[:off]
	value    uint64
	bits     uint
	overflow bool
}

func newRev(in []byte) (*revBits, error) {
	if len(in) == 0 || in[len(in)-1] == 0 {
		return nil, ErrCorrupt
	}
	last := in[len(in)-1]
	h := uint(bits.Len8(last) - 1)
	r := &revBits{in: in, off: len(in) - 1, value: uint64(last) & (1<<h - 1), bits: h}
	return r, nil
}

func (r *revBits) fill() {
	for r.bits <= 56 && r.off > 0 {
		r.off--
		r.value = r.value<<8 | uint64(r.in[r.off])
		r.bits += 8
	}
}

func (r *revBits) read(n uint) uint64 {
	if n == 0 {
		return 0
	}
	if r.bits < n {
		r.fill()
		if r.bits < n { // über den Anfang hinaus: mit Nullen auffüllen
			r.overflow = true
			r.value <<= n - r.bits
			r.bits = n
		}
	}
	v := (r.value >> (r.bits - n)) & (1<<n - 1)
	r.bits -= n
	r.value &= 1<<r.bits - 1
	return v
}

func (r *revBits) peek(n uint) uint64 {
	if r.bits < n {
		r.fill()
		if r.bits < n {
			return (r.value << (n - r.bits)) & (1<<n - 1)
		}
	}
	return (r.value >> (r.bits - n)) & (1<<n - 1)
}

func (r *revBits) consume(n uint) {
	if r.bits < n {
		r.overflow = true
		r.bits = 0
		r.value = 0
		return
	}
	r.bits -= n
	r.value &= 1<<r.bits - 1
}

func (r *revBits) done() bool { return r.off == 0 && r.bits == 0 && !r.overflow }

// ---------- FSE ----------

type fseEntry struct {
	sym    uint8
	nbBits uint8
	base   uint16
}

type fseTable struct {
	log uint
	t   []fseEntry
}

// readNCount liest eine FSE-Verteilung (vorwärts) und liefert die verbrauchten Bytes.
func readNCount(b []byte, maxSym, maxLog int) ([]int16, uint, int, error) {
	r := &fwdBits{b: b}
	if len(b) < 1 {
		return nil, 0, 0, ErrCorrupt
	}
	tl := int(r.peek(4)) + 5
	r.skip(4)
	if tl > maxLog {
		return nil, 0, 0, ErrCorrupt
	}
	remaining := (1 << tl) + 1
	threshold := 1 << tl
	nb := tl + 1
	var norm []int16
	prev0 := false
	for remaining > 1 && len(norm) <= maxSym {
		if prev0 {
			n0 := 0
			for r.peek(2) == 3 {
				n0 += 3
				r.skip(2)
				if r.pos > 8*len(b) {
					return nil, 0, 0, ErrCorrupt
				}
			}
			n0 += int(r.peek(2))
			r.skip(2)
			for i := 0; i < n0; i++ {
				norm = append(norm, 0)
			}
			if len(norm) > maxSym {
				break
			}
		}
		max := (2*threshold - 1) - remaining
		v := int(r.peek(nb))
		var count int
		if v&(threshold-1) < max {
			count = v & (threshold - 1)
			r.skip(nb - 1)
		} else {
			count = v & (2*threshold - 1)
			if count >= threshold {
				count -= max
			}
			r.skip(nb)
		}
		count--
		if count < 0 {
			remaining-- // -1 („kleiner als 1“) zählt als 1
		} else {
			remaining -= count
		}
		norm = append(norm, int16(count))
		prev0 = count == 0
		for remaining < threshold && nb > 1 {
			nb--
			threshold >>= 1
		}
		if r.pos > 8*len(b) {
			return nil, 0, 0, ErrCorrupt
		}
	}
	if remaining != 1 || len(norm) > maxSym+1 {
		return nil, 0, 0, ErrCorrupt
	}
	return norm, uint(tl), (r.pos + 7) / 8, nil
}

func buildFSE(norm []int16, log uint) (*fseTable, error) {
	size := 1 << log
	t := make([]fseEntry, size)
	next := make([]int, len(norm))
	high := size - 1
	for s, n := range norm {
		if n == -1 {
			if high < 0 {
				return nil, ErrCorrupt
			}
			t[high].sym = uint8(s)
			high--
			next[s] = 1
		} else {
			next[s] = int(n)
		}
	}
	step := (size >> 1) + (size >> 3) + 3
	mask := size - 1
	pos := 0
	for s, n := range norm {
		for i := 0; i < int(n); i++ {
			t[pos].sym = uint8(s)
			pos = (pos + step) & mask
			for pos > high {
				pos = (pos + step) & mask
			}
		}
	}
	if pos != 0 {
		return nil, ErrCorrupt
	}
	for u := range t {
		s := t[u].sym
		ns := next[s]
		next[s]++
		if ns <= 0 {
			return nil, ErrCorrupt
		}
		nb := int(log) - (bits.Len32(uint32(ns)) - 1)
		t[u].nbBits = uint8(nb)
		t[u].base = uint16((ns << uint(nb)) - size)
	}
	return &fseTable{log: log, t: t}, nil
}

func rleTable(sym uint8) *fseTable {
	return &fseTable{log: 0, t: []fseEntry{{sym: sym}}}
}

type fseState struct {
	t     *fseTable
	state int
}

func (s *fseState) init(r *revBits) { s.state = int(r.read(s.t.log)) }
func (s *fseState) sym() uint8      { return s.t.t[s.state].sym }
func (s *fseState) update(r *revBits) {
	e := s.t.t[s.state]
	s.state = int(e.base) + int(r.read(uint(e.nbBits)))
	if s.state >= len(s.t.t) {
		s.state = 0
		r.overflow = true
	}
}

// ---------- Huffman ----------

type hufEntry struct {
	sym    uint8
	nbBits uint8
}

type hufTable struct {
	log uint
	t   []hufEntry
}

func readHuffman(b []byte) (*hufTable, int, error) {
	if len(b) == 0 {
		return nil, 0, ErrCorrupt
	}
	hb := int(b[0])
	var w []uint8
	used := 0
	if hb < 128 { // FSE-komprimierte Gewichte
		if 1+hb > len(b) {
			return nil, 0, ErrCorrupt
		}
		data := b[1 : 1+hb]
		norm, log, n, err := readNCount(data, 255, 6)
		if err != nil {
			return nil, 0, err
		}
		t, err := buildFSE(norm, log)
		if err != nil {
			return nil, 0, err
		}
		r, err := newRev(data[n:])
		if err != nil {
			return nil, 0, err
		}
		s1, s2 := fseState{t: t}, fseState{t: t}
		s1.init(r)
		s2.init(r)
		for len(w) < 255 {
			w = append(w, s1.sym())
			s1.update(r)
			if r.overflow {
				w = append(w, s2.sym())
				break
			}
			w = append(w, s2.sym())
			s2.update(r)
			if r.overflow {
				w = append(w, s1.sym())
				break
			}
		}
		used = 1 + hb
	} else { // direkt, 4 Bit je Gewicht
		n := hb - 127
		bytes := (n + 1) / 2
		if 1+bytes > len(b) {
			return nil, 0, ErrCorrupt
		}
		for i := 0; i < n; i++ {
			c := b[1+i/2]
			if i%2 == 0 {
				w = append(w, c>>4)
			} else {
				w = append(w, c&15)
			}
		}
		used = 1 + bytes
	}
	// letztes Gewicht ergänzen
	total := 0
	for _, x := range w {
		if x > 11 {
			return nil, 0, ErrCorrupt
		}
		if x > 0 {
			total += 1 << (x - 1)
		}
	}
	if total == 0 || len(w) > 255 {
		return nil, 0, ErrCorrupt
	}
	maxBits := bits.Len(uint(total))
	rest := (1 << maxBits) - total
	if rest&(rest-1) != 0 || maxBits > 11 {
		return nil, 0, ErrCorrupt
	}
	w = append(w, uint8(bits.Len(uint(rest))))
	log := uint(maxBits)
	size := 1 << log
	var rankCount [13]int
	for _, x := range w {
		rankCount[x]++
	}
	var rankStart [13]int
	next := 0
	for x := 1; x <= int(log); x++ {
		rankStart[x] = next
		next += rankCount[x] << (x - 1)
	}
	if next != size {
		return nil, 0, ErrCorrupt
	}
	t := make([]hufEntry, size)
	for s, x := range w {
		if x == 0 {
			continue
		}
		l := (1 << x) >> 1
		e := hufEntry{sym: uint8(s), nbBits: uint8(int(log) + 1 - int(x))}
		for i := 0; i < l; i++ {
			t[rankStart[x]+i] = e
		}
		rankStart[x] += l
	}
	return &hufTable{log: log, t: t}, used, nil
}

func (h *hufTable) decodeStream(dst []byte, src []byte) error {
	r, err := newRev(src)
	if err != nil {
		return err
	}
	for i := range dst {
		e := h.t[r.peek(h.log)]
		dst[i] = e.sym
		r.consume(uint(e.nbBits))
		if r.overflow {
			return ErrCorrupt
		}
	}
	if !r.done() {
		return ErrCorrupt
	}
	return nil
}

// ---------- Blöcke ----------

func (fs *frameState) block(out, b []byte, limit int) ([]byte, error) {
	lits, n, err := fs.readLiterals(b)
	if err != nil {
		return out, err
	}
	b = b[n:]
	if len(b) == 0 {
		return out, ErrCorrupt
	}
	nseq := int(b[0])
	p := 1
	switch {
	case nseq == 0:
		if len(out)+len(lits) > limit {
			return out, ErrCorrupt
		}
		return append(out, lits...), nil
	case nseq < 128:
	case nseq < 255:
		if len(b) < 2 {
			return out, ErrCorrupt
		}
		nseq = (nseq-128)<<8 + int(b[1])
		p = 2
	default:
		if len(b) < 3 {
			return out, ErrCorrupt
		}
		nseq = int(b[1]) + int(b[2])<<8 + 0x7F00
		p = 3
	}
	if p >= len(b) {
		return out, ErrCorrupt
	}
	modes := b[p]
	p++
	if modes&3 != 0 {
		return out, ErrCorrupt
	}
	var tabs [3]**fseTable
	tabs[0], tabs[1], tabs[2] = &fs.llT, &fs.ofT, &fs.mlT
	for i, spec := range []struct {
		mode   byte
		def    []int16
		defLog uint
		maxSym int
		maxLog int
	}{
		{modes >> 6, llDefault, 6, 35, 9},
		{(modes >> 4) & 3, ofDefault, 5, 31, 8},
		{(modes >> 2) & 3, mlDefault, 6, 52, 9},
	} {
		switch spec.mode {
		case 0:
			t, err := buildFSE(spec.def, spec.defLog)
			if err != nil {
				return out, err
			}
			*tabs[i] = t
		case 1:
			if p >= len(b) || int(b[p]) > spec.maxSym {
				return out, ErrCorrupt
			}
			*tabs[i] = rleTable(b[p])
			p++
		case 2:
			norm, log, n, err := readNCount(b[p:], spec.maxSym, spec.maxLog)
			if err != nil {
				return out, err
			}
			t, err := buildFSE(norm, log)
			if err != nil {
				return out, err
			}
			*tabs[i] = t
			p += n
		case 3:
			if *tabs[i] == nil {
				return out, ErrCorrupt
			}
		}
	}
	if p >= len(b) {
		return out, ErrCorrupt
	}
	r, err := newRev(b[p:])
	if err != nil {
		return out, err
	}
	ll, of, ml := fseState{t: fs.llT}, fseState{t: fs.ofT}, fseState{t: fs.mlT}
	ll.init(r)
	of.init(r)
	ml.init(r)
	lp := 0
	for i := 0; i < nseq; i++ {
		ofc, llc, mlc := of.sym(), ll.sym(), ml.sym()
		if llc > 35 || mlc > 52 || ofc > 31 {
			return out, ErrCorrupt
		}
		ofv64 := int64(1)<<ofc + int64(r.read(uint(ofc)))
		if ofv64 > 1<<31-1 {
			return out, ErrCorrupt
		}
		ofv := int(ofv64)
		mlen := mlBase[mlc] + int(r.read(uint(mlBits[mlc])))
		llen := llBase[llc] + int(r.read(uint(llBits[llc])))
		var off int
		if ofv > 3 {
			off = ofv - 3
			fs.rep[2], fs.rep[1], fs.rep[0] = fs.rep[1], fs.rep[0], off
		} else {
			idx := ofv - 1
			if llen == 0 {
				idx++
			}
			switch idx {
			case 0:
				off = fs.rep[0]
			case 1:
				off = fs.rep[1]
				fs.rep[1], fs.rep[0] = fs.rep[0], off
			case 2:
				off = fs.rep[2]
				fs.rep[2], fs.rep[1], fs.rep[0] = fs.rep[1], fs.rep[0], off
			default:
				off = fs.rep[0] - 1
				fs.rep[2], fs.rep[1], fs.rep[0] = fs.rep[1], fs.rep[0], off
			}
		}
		if i < nseq-1 {
			ll.update(r)
			ml.update(r)
			of.update(r)
		}
		if r.overflow {
			return out, ErrCorrupt
		}
		if lp+llen > len(lits) || len(out)+llen+mlen > limit {
			return out, ErrCorrupt
		}
		out = append(out, lits[lp:lp+llen]...)
		lp += llen
		if off <= 0 || off > len(out) || off > len(out)-fs.frameStart || (fs.window > 0 && off > fs.window) {
			return out, ErrCorrupt
		}
		start := len(out) - off
		if off >= mlen {
			out = append(out, out[start:start+mlen]...)
		} else {
			for k := 0; k < mlen; k++ {
				out = append(out, out[start+k])
			}
		}
	}
	if !r.done() {
		return out, ErrCorrupt
	}
	if len(out)+len(lits)-lp > limit {
		return out, ErrCorrupt
	}
	return append(out, lits[lp:]...), nil
}

func (fs *frameState) readLiterals(b []byte) ([]byte, int, error) {
	if len(b) == 0 {
		return nil, 0, ErrCorrupt
	}
	typ := b[0] & 3
	sf := (b[0] >> 2) & 3
	switch typ {
	case 0, 1: // roh, RLE
		var size, h int
		switch sf {
		case 0, 2:
			size, h = int(b[0]>>3), 1
		case 1:
			if len(b) < 2 {
				return nil, 0, ErrCorrupt
			}
			size, h = int(b[0]>>4)+int(b[1])<<4, 2
		case 3:
			if len(b) < 3 {
				return nil, 0, ErrCorrupt
			}
			size, h = int(b[0]>>4)+int(b[1])<<4+int(b[2])<<12, 3
		}
		if size > maxBlockSize {
			return nil, 0, ErrCorrupt
		}
		if typ == 0 {
			if h+size > len(b) {
				return nil, 0, ErrCorrupt
			}
			return b[h : h+size], h + size, nil
		}
		if h >= len(b) {
			return nil, 0, ErrCorrupt
		}
		lits := make([]byte, size)
		for i := range lits {
			lits[i] = b[h]
		}
		return lits, h + 1, nil
	}
	// komprimiert (2) bzw. ohne Baum (3)
	var hlen, nbits int
	streams := 4
	switch sf {
	case 0:
		streams, hlen, nbits = 1, 3, 10
	case 1:
		hlen, nbits = 3, 10
	case 2:
		hlen, nbits = 4, 14
	case 3:
		hlen, nbits = 5, 18
	}
	if len(b) < hlen {
		return nil, 0, ErrCorrupt
	}
	var hv uint64
	for i := 0; i < hlen; i++ {
		hv |= uint64(b[i]) << (8 * i)
	}
	regen := int(hv>>4) & (1<<nbits - 1)
	comp := int(hv>>(4+uint(nbits))) & (1<<nbits - 1)
	if regen > maxBlockSize || hlen+comp > len(b) {
		return nil, 0, ErrCorrupt
	}
	data := b[hlen : hlen+comp]
	if typ == 2 {
		h, n, err := readHuffman(data)
		if err != nil {
			return nil, 0, err
		}
		fs.huf = h
		data = data[n:]
	} else if fs.huf == nil {
		return nil, 0, ErrCorrupt
	}
	lits := make([]byte, regen)
	if streams == 1 {
		if err := fs.huf.decodeStream(lits, data); err != nil {
			return nil, 0, err
		}
	} else {
		if len(data) < 6 {
			return nil, 0, ErrCorrupt
		}
		s1, s2, s3 := int(binary.LittleEndian.Uint16(data)), int(binary.LittleEndian.Uint16(data[2:])), int(binary.LittleEndian.Uint16(data[4:]))
		rest := data[6:]
		if s1+s2+s3 > len(rest) {
			return nil, 0, ErrCorrupt
		}
		seg := (regen + 3) / 4
		if 3*seg > regen {
			return nil, 0, ErrCorrupt
		}
		parts := [][]byte{rest[:s1], rest[s1 : s1+s2], rest[s1+s2 : s1+s2+s3], rest[s1+s2+s3:]}
		for i := 0; i < 4; i++ {
			lo, hi := i*seg, (i+1)*seg
			if i == 3 {
				hi = regen
			}
			if err := fs.huf.decodeStream(lits[lo:hi], parts[i]); err != nil {
				return nil, 0, err
			}
		}
	}
	return lits, hlen + comp, nil
}

// ---------- Konstanten (RFC 8878, Abschnitt 3.1.1.3.2) ----------

var (
	llDefault = []int16{4, 3, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3, 2, 1, 1, 1, 1, 1, -1, -1, -1, -1}
	mlDefault = []int16{1, 4, 3, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1, -1, -1}
	ofDefault = []int16{1, 1, 1, 1, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, -1, -1, -1, -1, -1}

	llBits = [36]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 3, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	mlBits = [53]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		1, 1, 1, 1, 2, 2, 3, 3, 4, 4, 5, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	llBase [36]int
	mlBase [53]int
)

func init() {
	for i := range llBase {
		if i < 16 {
			llBase[i] = i
		} else {
			llBase[i] = llBase[i-1] + 1<<llBits[i-1]
		}
	}
	for i := range mlBase {
		if i < 32 {
			mlBase[i] = i + 3
		} else {
			mlBase[i] = mlBase[i-1] + 1<<mlBits[i-1]
		}
	}
}

// ---------- xxHash64 (Inhaltsprüfsumme) ----------

const (
	p1 uint64 = 11400714785074694791
	p2 uint64 = 14029467366897019727
	p3 uint64 = 1609587929392839161
	p4 uint64 = 9650029242287828579
	p5 uint64 = 2870177450012600261
)

func round(acc, in uint64) uint64 {
	acc += in * p2
	acc = bits.RotateLeft64(acc, 31)
	return acc * p1
}

func merge(acc, v uint64) uint64 {
	acc ^= round(0, v)
	return acc*p1 + p4
}

func xxh64(b []byte) uint64 {
	n := uint64(len(b))
	var h uint64
	if len(b) >= 32 {
		var zero uint64
		v1, v2, v3, v4 := zero+p1, p2, zero, zero-p1
		v1 += p2
		for len(b) >= 32 {
			v1 = round(v1, binary.LittleEndian.Uint64(b))
			v2 = round(v2, binary.LittleEndian.Uint64(b[8:]))
			v3 = round(v3, binary.LittleEndian.Uint64(b[16:]))
			v4 = round(v4, binary.LittleEndian.Uint64(b[24:]))
			b = b[32:]
		}
		h = bits.RotateLeft64(v1, 1) + bits.RotateLeft64(v2, 7) + bits.RotateLeft64(v3, 12) + bits.RotateLeft64(v4, 18)
		h = merge(h, v1)
		h = merge(h, v2)
		h = merge(h, v3)
		h = merge(h, v4)
	} else {
		h = p5
	}
	h += n
	for len(b) >= 8 {
		h ^= round(0, binary.LittleEndian.Uint64(b))
		h = bits.RotateLeft64(h, 27)*p1 + p4
		b = b[8:]
	}
	if len(b) >= 4 {
		h ^= uint64(binary.LittleEndian.Uint32(b)) * p1
		h = bits.RotateLeft64(h, 23)*p2 + p3
		b = b[4:]
	}
	for _, c := range b {
		h ^= uint64(c) * p5
		h = bits.RotateLeft64(h, 11) * p1
	}
	h ^= h >> 33
	h *= p2
	h ^= h >> 29
	h *= p3
	h ^= h >> 32
	return h
}

// StreamLen liefert die exakte Byte-Länge der zusammenhängenden zstd-Frames am Anfang von src
// (für File-Carving). Überspringbare Frames zählen mit; bricht beim ersten Nicht-Frame ab.
func StreamLen(src []byte) (int, error) {
	limit := 1 << 30
	total := 0
	first := true
	for len(src) >= 4 {
		m := binary.LittleEndian.Uint32(src)
		if m&0xFFFFFFF0 == 0x184D2A50 { // überspringbarer Frame
			if len(src) < 8 {
				break
			}
			n := num.Len(binary.LittleEndian.Uint32(src[4:]))
			if n < 0 || 8+n > len(src) {
				break
			}
			src = src[8+n:]
			total += 8 + n
			first = false
			continue
		}
		if m != frameMagic {
			break
		}
		_, used, err := decodeFrame(nil, src, limit)
		if err != nil || used <= 0 {
			if first {
				return 0, ErrCorrupt
			}
			break
		}
		src = src[used:]
		total += used
		first = false
	}
	if first {
		return 0, ErrCorrupt
	}
	return total, nil
}
