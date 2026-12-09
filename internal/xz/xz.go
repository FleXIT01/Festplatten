// Package xz dekomprimiert xz-Container (LZMA2) und LZMA-Daten („.lzma“) –
// eigene, rein lesende Implementierung, z. B. für LZMA-komprimierte Apple-DMG
// (ULMO). Unterstützt CRC32/CRC64/SHA-256-Prüfungen, mehrere Streams und
// Stream-Auffüllung; Filterketten außer LZMA2 (z. B. BCJ) werden abgelehnt.
package xz

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"hash/crc64"
)

// ErrCorrupt meldet beschädigte Daten.
var ErrCorrupt = errors.New("xz: beschädigte Daten")

var crc64Table = crc64.MakeTable(crc64.ECMA)

// Decode dekomprimiert einen oder mehrere xz-Streams (limit: Höchstgröße, 0 = 1 GiB).
func Decode(src []byte, limit int) ([]byte, error) {
	if limit <= 0 {
		limit = 1 << 30
	}
	var out []byte
	first := true
	for len(src) > 0 {
		if !first && src[0] == 0 { // Stream-Auffüllung (Vielfache von 4 Nullbytes)
			if len(src) < 4 || !bytes.Equal(src[:4], []byte{0, 0, 0, 0}) {
				return out, ErrCorrupt
			}
			src = src[4:]
			continue
		}
		var n int
		var err error
		out, n, err = decodeStream(out, src, limit)
		if err != nil {
			return out, err
		}
		src = src[n:]
		first = false
	}
	if first {
		return nil, ErrCorrupt
	}
	return out, nil
}

func varint(b []byte, p *int) (uint64, error) {
	var v uint64
	for i := 0; i < 9; i++ {
		if *p >= len(b) {
			return 0, ErrCorrupt
		}
		c := b[*p]
		*p++
		v |= uint64(c&0x7F) << (7 * uint(i))
		if c&0x80 == 0 {
			if i > 0 && c == 0 {
				return 0, ErrCorrupt
			}
			return v, nil
		}
	}
	return 0, ErrCorrupt
}

func decodeStream(out, src []byte, limit int) ([]byte, int, error) {
	if len(src) < 12+12 || !bytes.Equal(src[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
		return out, 0, errors.New("xz: kein xz-Stream")
	}
	if crc32.ChecksumIEEE(src[6:8]) != binary.LittleEndian.Uint32(src[8:]) || src[6] != 0 || src[7] > 15 {
		return out, 0, ErrCorrupt
	}
	check := src[7]
	checkSize := [16]int{0, 4, 4, 4, 8, 8, 8, 16, 16, 16, 32, 32, 32, 64, 64, 64}[check]
	p := 12
	blocks := 0
	for {
		if p >= len(src) {
			return out, 0, ErrCorrupt
		}
		if src[p] == 0 { // Index
			break
		}
		hs := (int(src[p]) + 1) * 4
		if p+hs > len(src) {
			return out, 0, ErrCorrupt
		}
		h := src[p : p+hs]
		if crc32.ChecksumIEEE(h[:hs-4]) != binary.LittleEndian.Uint32(h[hs-4:]) {
			return out, 0, ErrCorrupt
		}
		flags := h[1]
		nf := int(flags&3) + 1
		q := 2
		var compSize, uncompSize uint64 = 0, 1<<64 - 1
		var err error
		if flags&0x40 != 0 {
			if compSize, err = varint(h, &q); err != nil {
				return out, 0, err
			}
		}
		if flags&0x80 != 0 {
			if uncompSize, err = varint(h, &q); err != nil {
				return out, 0, err
			}
		}
		var dictProps byte
		for f := 0; f < nf; f++ {
			id, err := varint(h, &q)
			if err != nil {
				return out, 0, err
			}
			ps, err := varint(h, &q)
			if err != nil || q+int(ps) > hs-4 {
				return out, 0, ErrCorrupt
			}
			if id != 0x21 || f != nf-1 || ps != 1 {
				return out, 0, fmt.Errorf("xz: Filter 0x%X wird nicht unterstützt (nur LZMA2)", id)
			}
			dictProps = h[q]
			q += int(ps)
		}
		_ = dictProps
		p += hs
		start := len(out)
		n, o, err := decodeLZMA2(out, src[p:], limit)
		if err != nil {
			return o, 0, err
		}
		out = o
		if flags&0x40 != 0 && uint64(n) != compSize {
			return out, 0, ErrCorrupt
		}
		if flags&0x80 != 0 && uint64(len(out)-start) != uncompSize {
			return out, 0, ErrCorrupt
		}
		p += n
		for p%4 != 0 { // Block-Auffüllung
			if p >= len(src) || src[p] != 0 {
				return out, 0, ErrCorrupt
			}
			p++
		}
		if p+checkSize > len(src) {
			return out, 0, ErrCorrupt
		}
		data := out[start:]
		switch check {
		case 1:
			if crc32.ChecksumIEEE(data) != binary.LittleEndian.Uint32(src[p:]) {
				return out, 0, errors.New("xz: CRC32 falsch")
			}
		case 4:
			if crc64.Checksum(data, crc64Table) != binary.LittleEndian.Uint64(src[p:]) {
				return out, 0, errors.New("xz: CRC64 falsch")
			}
		case 10:
			h := sha256.Sum256(data)
			if !bytes.Equal(h[:], src[p:p+32]) {
				return out, 0, errors.New("xz: SHA-256 falsch")
			}
		}
		p += checkSize
		blocks++
		if blocks > 1<<20 {
			return out, 0, ErrCorrupt
		}
	}
	// Index überspringen (Anzahl Einträge, je zwei Varints, Auffüllung, CRC32)
	is := p
	p++
	nrec, err := varint(src, &p)
	if err != nil || nrec != uint64(blocks) {
		return out, 0, ErrCorrupt
	}
	for i := uint64(0); i < nrec; i++ {
		if _, err := varint(src, &p); err != nil {
			return out, 0, err
		}
		if _, err := varint(src, &p); err != nil {
			return out, 0, err
		}
	}
	for p%4 != 0 {
		if p >= len(src) {
			return out, 0, ErrCorrupt
		}
		p++
	}
	if p+4+12 > len(src) || crc32.ChecksumIEEE(src[is:p]) != binary.LittleEndian.Uint32(src[p:]) {
		return out, 0, ErrCorrupt
	}
	p += 4
	f := src[p : p+12]
	if string(f[10:12]) != "YZ" || f[8] != 0 || f[9] != check {
		return out, 0, ErrCorrupt
	}
	return out, p + 12, nil
}

// DecodeLZMA dekomprimiert das alte „.lzma“-Format (5 Byte Eigenschaften, 8 Byte Größe).
func DecodeLZMA(src []byte, limit int) ([]byte, error) {
	if limit <= 0 {
		limit = 1 << 30
	}
	if len(src) < 13 {
		return nil, ErrCorrupt
	}
	var d lzmaDec
	if err := d.setProps(src[0]); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint64(src[5:])
	want := -1
	if size != 1<<64-1 {
		if size > uint64(limit) {
			return nil, ErrCorrupt
		}
		want = int(size)
	}
	d.reset()
	var rc rangeDec
	if err := rc.init(src[13:]); err != nil {
		return nil, err
	}
	return d.decode(nil, &rc, want, limit, 0)
}

// ---------- LZMA2 ----------

func decodeLZMA2(out, src []byte, limit int) (int, []byte, error) {
	var d lzmaDec
	haveProps := false
	p := 0
	base := len(out) // Wörterbuchbeginn (Positionen und Distanzen zählen ab hier)
	for {
		if p >= len(src) {
			return 0, out, ErrCorrupt
		}
		c := src[p]
		p++
		switch {
		case c == 0:
			return p, out, nil
		case c == 1 || c == 2:
			if c == 1 {
				base = len(out)
			}
			if p+2 > len(src) {
				return 0, out, ErrCorrupt
			}
			n := int(binary.BigEndian.Uint16(src[p:])) + 1
			p += 2
			if p+n > len(src) || len(out)+n > limit {
				return 0, out, ErrCorrupt
			}
			out = append(out, src[p:p+n]...)
			p += n
		case c >= 0x80:
			if p+4 > len(src) {
				return 0, out, ErrCorrupt
			}
			unp := int(c&0x1F)<<16 + int(binary.BigEndian.Uint16(src[p:])) + 1
			pk := int(binary.BigEndian.Uint16(src[p+2:])) + 1
			p += 4
			reset := (c >> 5) & 3
			if reset >= 2 {
				if p >= len(src) {
					return 0, out, ErrCorrupt
				}
				if err := d.setProps(src[p]); err != nil {
					return 0, out, err
				}
				if d.lc+d.lp > 4 {
					return 0, out, ErrCorrupt
				}
				p++
				haveProps = true
			}
			if !haveProps {
				return 0, out, ErrCorrupt
			}
			if reset >= 1 {
				d.reset()
			}
			if reset == 3 {
				base = len(out)
			}
			if p+pk > len(src) || len(out)+unp > limit {
				return 0, out, ErrCorrupt
			}
			var rc rangeDec
			if err := rc.init(src[p : p+pk]); err != nil {
				return 0, out, err
			}
			var err error
			out, err = d.decode(out, &rc, unp, limit, base)
			if err != nil {
				return 0, out, err
			}
			p += pk
		default:
			return 0, out, ErrCorrupt
		}
	}
}

// ---------- Bereichsdecoder ----------

type rangeDec struct {
	in    []byte
	p     int
	rng   uint32
	code  uint32
	extra int // gelesene Bytes über das Ende hinaus
}

func (r *rangeDec) init(in []byte) error {
	if len(in) < 5 || in[0] != 0 {
		return ErrCorrupt
	}
	r.in, r.p, r.rng = in, 5, 0xFFFFFFFF
	r.code = binary.BigEndian.Uint32(in[1:])
	return nil
}

func (r *rangeDec) next() byte {
	if r.p >= len(r.in) {
		r.extra++
		return 0
	}
	r.p++
	return r.in[r.p-1]
}

func (r *rangeDec) norm() {
	if r.rng < 1<<24 {
		r.rng <<= 8
		r.code = r.code<<8 | uint32(r.next())
	}
}

func (r *rangeDec) bit(p *uint16) uint32 {
	r.norm()
	bound := (r.rng >> 11) * uint32(*p)
	if r.code < bound {
		r.rng = bound
		*p += (2048 - *p) >> 5
		return 0
	}
	r.rng -= bound
	r.code -= bound
	*p -= *p >> 5
	return 1
}

func (r *rangeDec) direct(n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		r.norm()
		r.rng >>= 1
		b := uint32(0)
		if r.code >= r.rng {
			r.code -= r.rng
			b = 1
		}
		v = v<<1 | b
	}
	return v
}

func bitTree(r *rangeDec, probs []uint16, n int) uint32 {
	m := uint32(1)
	for i := 0; i < n; i++ {
		m = m<<1 | r.bit(&probs[m])
	}
	return m - 1<<uint(n)
}

func bitTreeRev(r *rangeDec, probs []uint16, n int) uint32 {
	m, sym := uint32(1), uint32(0)
	for i := 0; i < n; i++ {
		b := r.bit(&probs[m])
		m = m<<1 | b
		sym |= b << uint(i)
	}
	return sym
}

// ---------- LZMA ----------

type lenDec struct {
	choice, choice2 uint16
	low, mid        [16][8]uint16
	high            [256]uint16
}

func (l *lenDec) reset() {
	l.choice, l.choice2 = 1024, 1024
	for i := range l.low {
		for j := range l.low[i] {
			l.low[i][j], l.mid[i][j] = 1024, 1024
		}
	}
	for i := range l.high {
		l.high[i] = 1024
	}
}

func (l *lenDec) decode(r *rangeDec, ps int) int {
	if r.bit(&l.choice) == 0 {
		return int(bitTree(r, l.low[ps][:], 3))
	}
	if r.bit(&l.choice2) == 0 {
		return 8 + int(bitTree(r, l.mid[ps][:], 3))
	}
	return 16 + int(bitTree(r, l.high[:], 8))
}

type lzmaDec struct {
	lc, lp, pb              uint
	lit                     []uint16
	isMatch, isRep0Long     [12 << 4]uint16
	isRep, isG0, isG1, isG2 [12]uint16
	posSlot                 [4][64]uint16
	posDec                  [115]uint16
	align                   [16]uint16
	ld, rld                 lenDec
	state                   int
	rep                     [4]uint32
}

func (d *lzmaDec) setProps(b byte) error {
	if b >= 9*5*5 {
		return ErrCorrupt
	}
	d.lc = uint(b % 9)
	b /= 9
	d.lp = uint(b % 5)
	d.pb = uint(b / 5)
	return nil
}

func (d *lzmaDec) reset() {
	n := 0x300 << (d.lc + d.lp)
	if cap(d.lit) >= n {
		d.lit = d.lit[:n]
	} else {
		d.lit = make([]uint16, n)
	}
	for i := range d.lit {
		d.lit[i] = 1024
	}
	fill := func(s []uint16) {
		for i := range s {
			s[i] = 1024
		}
	}
	fill(d.isMatch[:])
	fill(d.isRep0Long[:])
	fill(d.isRep[:])
	fill(d.isG0[:])
	fill(d.isG1[:])
	fill(d.isG2[:])
	for i := range d.posSlot {
		fill(d.posSlot[i][:])
	}
	fill(d.posDec[:])
	fill(d.align[:])
	d.ld.reset()
	d.rld.reset()
	d.state = 0
	d.rep = [4]uint32{}
}

// decode dekodiert want Bytes (want < 0: bis zur Endemarke). base ist der Index des
// Wörterbuchbeginns in out; beim Streamen (NewReader) wird vorne abgeschnitten und base
// negativ – Verweise vor den Anfang von out sind dann beschädigte Daten.
func (d *lzmaDec) decode(out []byte, r *rangeDec, want, limit, base int) ([]byte, error) {
	start := len(out)
	for want < 0 || len(out)-start < want {
		if r.extra > 4 {
			return out, ErrCorrupt
		}
		pos := len(out) - base // Position im Wörterbuch
		ps := pos & (1<<d.pb - 1)
		if r.bit(&d.isMatch[d.state<<4|ps]) == 0 {
			prev := byte(0)
			if pos > 0 {
				prev = out[base+pos-1]
			}
			lb := 0x300 * (((pos & (1<<d.lp - 1)) << d.lc) + int(prev>>(8-d.lc)))
			probs := d.lit[lb : lb+0x300]
			sym := uint32(1)
			if d.state >= 7 {
				mi := back(pos, d.rep[0])
				if mi < 0 || base+mi < 0 {
					return out, ErrCorrupt
				}
				mb := uint32(out[base+mi])
				for sym < 0x100 {
					mbit := (mb >> 7) & 1
					mb <<= 1
					b := r.bit(&probs[((1+mbit)<<8)+sym])
					sym = sym<<1 | b
					if mbit != b {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | r.bit(&probs[sym])
			}
			if len(out) >= limit {
				return out, ErrCorrupt
			}
			out = append(out, byte(sym))
			switch {
			case d.state < 4:
				d.state = 0
			case d.state < 10:
				d.state -= 3
			default:
				d.state -= 6
			}
			continue
		}
		var length int
		if r.bit(&d.isRep[d.state]) == 1 {
			if pos == 0 {
				return out, ErrCorrupt
			}
			if r.bit(&d.isG0[d.state]) == 0 {
				if r.bit(&d.isRep0Long[d.state<<4|ps]) == 0 { // kurze Wiederholung
					if d.state < 7 {
						d.state = 9
					} else {
						d.state = 11
					}
					mi := back(pos, d.rep[0])
					if mi < 0 || base+mi < 0 || len(out) >= limit {
						return out, ErrCorrupt
					}
					out = append(out, out[base+mi])
					continue
				}
			} else {
				var dist uint32
				if r.bit(&d.isG1[d.state]) == 0 {
					dist = d.rep[1]
				} else {
					if r.bit(&d.isG2[d.state]) == 0 {
						dist = d.rep[2]
					} else {
						dist = d.rep[3]
						d.rep[3] = d.rep[2]
					}
					d.rep[2] = d.rep[1]
				}
				d.rep[1] = d.rep[0]
				d.rep[0] = dist
			}
			length = d.rld.decode(r, ps)
			if d.state < 7 {
				d.state = 8
			} else {
				d.state = 11
			}
		} else {
			d.rep[3], d.rep[2], d.rep[1] = d.rep[2], d.rep[1], d.rep[0]
			length = d.ld.decode(r, ps)
			if d.state < 7 {
				d.state = 7
			} else {
				d.state = 10
			}
			ls := length
			if ls > 3 {
				ls = 3
			}
			slot := bitTree(r, d.posSlot[ls][:], 6)
			dist := slot
			if slot >= 4 {
				nd := int(slot>>1) - 1
				dist = (2 | slot&1) << uint(nd)
				if slot < 14 {
					pb := int(dist) - int(slot)
					dist += bitTreeRev(r, d.posDec[pb:], nd)
				} else {
					dist += r.direct(nd-4) << 4
					dist += bitTreeRev(r, d.align[:], 4)
				}
			}
			if dist == 0xFFFFFFFF { // Endemarke
				if want >= 0 && len(out)-start != want {
					return out, ErrCorrupt
				}
				return out, nil
			}
			d.rep[0] = dist
		}
		n := length + 2
		mi := back(pos, d.rep[0])
		src := base + mi
		if mi < 0 || src < 0 || (want >= 0 && len(out)-start+n > want) || len(out)+n > limit {
			return out, ErrCorrupt
		}
		for i := 0; i < n; i++ {
			out = append(out, out[src+i])
		}
	}
	return out, nil
}

// StreamLen liefert die exakte Byte-Länge der zusammenhängenden xz-Ströme am Anfang von src
// (für File-Carving). Bricht beim ersten Byte ab, das kein gültiger Stream/keine Auffüllung ist.
func StreamLen(src []byte) (int, error) {
	limit := 1 << 30
	total := 0
	first := true
	for len(src) > 0 {
		if !first && src[0] == 0 { // 4-Byte-Auffüllung zwischen Strömen
			if len(src) < 4 || !bytes.Equal(src[:4], []byte{0, 0, 0, 0}) {
				break
			}
			src = src[4:]
			total += 4
			continue
		}
		if len(src) < 6 || !bytes.Equal(src[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
			break
		}
		_, n, err := decodeStream(nil, src, limit)
		if err != nil || n <= 0 {
			if first {
				return 0, ErrCorrupt
			}
			break
		}
		src = src[n:]
		total += n
		first = false
	}
	if first {
		return 0, ErrCorrupt
	}
	return total, nil
}

// back liefert die Position pos-dist-1 eines Rückverweises oder -1, wenn er vor den Anfang zeigt.
// Ohne int(dist) gerechnet: Abstände ab 2³¹ würden auf 32-Bit-Systemen negativ und der Verweis
// damit scheinbar gültig (Absturz beim Kopieren).
func back(pos int, dist uint32) int {
	if pos < 0 || uint64(dist) >= uint64(pos) {
		return -1
	}
	return pos - int(dist) - 1
}
