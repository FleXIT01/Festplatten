// Package lzfse dekomprimiert Apples LZFSE- und LZVN-Formate (APFS/HFS+-
// Dateikompression, DMG-Blöcke). Eigene Implementierung nach dem offen
// dokumentierten Format; rein lesend, robust gegen beschädigte Eingaben.
package lzfse

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/flexit01/festplatten/internal/num"
)

// ErrCorrupt meldet beschädigte oder unvollständige Eingabedaten.
var ErrCorrupt = errors.New("lzfse: beschädigte Daten")

const (
	magicEnd  = 0x24787662 // "bvx$"
	magicRaw  = 0x2d787662 // "bvx-"
	magicV1   = 0x31787662 // "bvx1"
	magicV2   = 0x32787662 // "bvx2"
	magicLZVN = 0x6e787662 // "bvxn"

	nL, nM, nD, nLit          = 20, 20, 64, 256
	statesL, statesM, statesD = 64, 64, 256
	statesLit                 = 1024
	maxMatchesPerBlock        = 10000
	maxLiteralsPerBlock       = 4 * maxMatchesPerBlock
	maxOutput                 = 1<<31 - 1
)

var (
	lBits        = [nL]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 5, 8}
	mBits        = [nM]uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 8, 11}
	dBits        [nD]uint8
	lBase, mBase [20]int32
	dBase        [nD]int32
)

func init() {
	for i := range dBits {
		dBits[i] = uint8(i / 4)
	}
	// Basiswerte ergeben sich aus den Zusatzbits: base[i+1] = base[i] + 2^bits[i]
	for i := 1; i < nL; i++ {
		lBase[i] = lBase[i-1] + 1<<lBits[i-1]
		mBase[i] = mBase[i-1] + 1<<mBits[i-1]
	}
	for i := 1; i < nD; i++ {
		dBase[i] = dBase[i-1] + 1<<dBits[i-1]
	}
}

// Decode dekomprimiert einen vollständigen LZFSE-Datenstrom (alle Blocktypen).
// sizeHint (0 = unbekannt) dient nur der Speicherreservierung.
func Decode(src []byte, sizeHint int) ([]byte, error) {
	if sizeHint < 0 || sizeHint > 1<<30 {
		sizeHint = 0
	}
	out := make([]byte, 0, sizeHint)
	for len(src) >= 4 {
		magic := binary.LittleEndian.Uint32(src)
		switch magic {
		case magicEnd:
			return out, nil
		case magicRaw:
			if len(src) < 8 {
				return out, ErrCorrupt
			}
			n := num.Len(binary.LittleEndian.Uint32(src[4:]))
			// einzeln gegen die Restlänge prüfen: 8+n liefe auf 32 Bit bei n nahe 2³¹ über
			if n < 0 || n > len(src)-8 {
				return out, ErrCorrupt
			}
			out = append(out, src[8:8+n]...)
			src = src[8+n:]
		case magicLZVN:
			if len(src) < 12 {
				return out, ErrCorrupt
			}
			raw, pay := num.Len(binary.LittleEndian.Uint32(src[4:])), num.Len(binary.LittleEndian.Uint32(src[8:]))
			if pay < 0 || pay > len(src)-12 || raw < 0 || raw > maxOutput-len(out) {
				return out, ErrCorrupt
			}
			var err error
			out, err = lzvnAppend(out, src[12:12+pay], raw)
			if err != nil {
				return out, err
			}
			src = src[12+pay:]
		case magicV1, magicV2:
			var h header
			var err error
			if magic == magicV1 {
				err = h.parseV1(src)
			} else {
				err = h.parseV2(src)
			}
			if err != nil {
				return out, err
			}
			if int64(len(out))+int64(h.rawBytes) > maxOutput { // int(uint32) wäre auf 32 Bit evtl. negativ
				return out, ErrCorrupt
			}
			out, err = h.decode(out, src)
			if err != nil {
				return out, err
			}
			src = src[h.headerSize+int(h.litPayload)+int(h.lmdPayload):]
		default:
			return out, ErrCorrupt
		}
	}
	return out, ErrCorrupt // Endmarke fehlt
}

type header struct {
	rawBytes, nLiterals, nMatches, litPayload, lmdPayload uint32
	litBits, lmdBits                                      int
	litState                                              [4]uint16
	lState, mState, dState                                uint16
	lFreq                                                 [nL]uint16
	mFreq                                                 [nM]uint16
	dFreq                                                 [nD]uint16
	litFreq                                               [nLit]uint16
	headerSize                                            int
}

func (h *header) parseV1(b []byte) error {
	const size = 4*7 + 4 + 8 + 4 + 6 + 2*(nL+nM+nD+nLit)
	if len(b) < size {
		return ErrCorrupt
	}
	u32 := func(o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
	u16 := func(o int) uint16 { return binary.LittleEndian.Uint16(b[o:]) }
	h.rawBytes, h.nLiterals, h.nMatches = u32(4), u32(12), u32(16)
	h.litPayload, h.lmdPayload = u32(20), u32(24)
	h.litBits = int(int32(u32(28)))
	for i := 0; i < 4; i++ {
		h.litState[i] = u16(32 + 2*i)
	}
	h.lmdBits = int(int32(u32(40)))
	h.lState, h.mState, h.dState = u16(44), u16(46), u16(48)
	o := 50
	for i := range h.lFreq {
		h.lFreq[i] = u16(o)
		o += 2
	}
	for i := range h.mFreq {
		h.mFreq[i] = u16(o)
		o += 2
	}
	for i := range h.dFreq {
		h.dFreq[i] = u16(o)
		o += 2
	}
	for i := range h.litFreq {
		h.litFreq[i] = u16(o)
		o += 2
	}
	h.headerSize = size
	return h.check(len(b))
}

func (h *header) parseV2(b []byte) error {
	if len(b) < 32 {
		return ErrCorrupt
	}
	f0 := binary.LittleEndian.Uint64(b[8:])
	f1 := binary.LittleEndian.Uint64(b[16:])
	f2 := binary.LittleEndian.Uint64(b[24:])
	get := func(v uint64, off, n uint) uint32 { return uint32(v >> off & (1<<n - 1)) }
	h.rawBytes = binary.LittleEndian.Uint32(b[4:])
	h.nLiterals = get(f0, 0, 20)
	h.litPayload = get(f0, 20, 20)
	h.nMatches = get(f0, 40, 20)
	h.litBits = int(get(f0, 60, 3)) - 7
	for i := 0; i < 4; i++ {
		h.litState[i] = uint16(get(f1, uint(10*i), 10))
	}
	h.lmdPayload = get(f1, 40, 20)
	h.lmdBits = int(get(f1, 60, 3)) - 7
	h.headerSize = int(get(f2, 0, 32))
	h.lState = uint16(get(f2, 32, 10))
	h.mState = uint16(get(f2, 42, 10))
	h.dState = uint16(get(f2, 52, 10))
	if h.headerSize < 32 || h.headerSize > len(b) {
		return ErrCorrupt
	}
	// Häufigkeitstabellen mit variabler Bitlänge
	tbl := b[32:h.headerSize]
	var accum uint32
	nbits := 0
	read := func() (uint16, error) {
		for nbits <= 24 && len(tbl) > 0 {
			accum |= uint32(tbl[0]) << nbits
			nbits += 8
			tbl = tbl[1:]
		}
		v, n := freqValue(accum)
		if n > nbits {
			return 0, ErrCorrupt
		}
		accum >>= n
		nbits -= n
		return uint16(v), nil
	}
	for _, t := range [][]uint16{h.lFreq[:], h.mFreq[:], h.dFreq[:], h.litFreq[:]} {
		for i := range t {
			v, err := read()
			if err != nil {
				return err
			}
			t[i] = v
		}
	}
	return h.check(len(b))
}

var (
	freqNBits  = [32]int8{2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14, 2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14}
	freqValue5 = [32]int8{0, 2, 1, 4, 0, 3, 1, -1, 0, 2, 1, 5, 0, 3, 1, -1, 0, 2, 1, 6, 0, 3, 1, -1, 0, 2, 1, 7, 0, 3, 1, -1}
)

func freqValue(bits uint32) (int, int) {
	b := bits & 31
	n := int(freqNBits[b])
	switch n {
	case 8:
		return 8 + int(bits>>4&0xF), n
	case 14:
		return 24 + int(bits>>4&0x3FF), n
	}
	return int(freqValue5[b]), n
}

func (h *header) check(avail int) error {
	if h.nLiterals > maxLiteralsPerBlock || h.nMatches > maxMatchesPerBlock {
		return ErrCorrupt
	}
	if h.litBits < -7 || h.litBits > 0 || h.lmdBits < -7 || h.lmdBits > 0 {
		return ErrCorrupt
	}
	for _, s := range h.litState {
		if s >= statesLit {
			return ErrCorrupt
		}
	}
	if h.lState >= statesL || h.mState >= statesM || h.dState >= statesD {
		return ErrCorrupt
	}
	if int64(h.headerSize)+int64(h.litPayload)+int64(h.lmdPayload) > int64(avail) {
		return ErrCorrupt
	}
	return nil
}

// ---------- FSE (tANS) ----------

type litEntry struct {
	k      int8
	symbol uint8
	delta  int16
}

type valEntry struct {
	totalBits, valueBits uint8
	delta                int16
	vbase                int32
}

func buildLit(nstates int, freq []uint16) ([]litEntry, error) {
	t := make([]litEntry, 0, nstates)
	nclz := bits.LeadingZeros32(uint32(nstates))
	sum := 0
	for i, f16 := range freq {
		f := int(f16)
		if f == 0 {
			continue
		}
		sum += f
		if sum > nstates {
			return nil, ErrCorrupt
		}
		k := bits.LeadingZeros32(uint32(f)) - nclz
		j0 := ((2 * nstates) >> k) - f
		for j := 0; j < f; j++ {
			if j < j0 {
				t = append(t, litEntry{k: int8(k), symbol: uint8(i), delta: int16(((f + j) << k) - nstates)})
			} else {
				t = append(t, litEntry{k: int8(k - 1), symbol: uint8(i), delta: int16((j - j0) << (k - 1))})
			}
		}
	}
	for len(t) < nstates { // unvollständige Tabelle: Rest ungültig, aber adressierbar
		t = append(t, litEntry{})
	}
	return t, nil
}

func buildVal(nstates int, freq []uint16, vbits []uint8, vbase []int32) ([]valEntry, error) {
	t := make([]valEntry, 0, nstates)
	nclz := bits.LeadingZeros32(uint32(nstates))
	sum := 0
	for i, f16 := range freq {
		f := int(f16)
		if f == 0 {
			continue
		}
		sum += f
		if sum > nstates {
			return nil, ErrCorrupt
		}
		k := bits.LeadingZeros32(uint32(f)) - nclz
		j0 := ((2 * nstates) >> k) - f
		for j := 0; j < f; j++ {
			e := valEntry{valueBits: vbits[i], vbase: vbase[i]}
			if j < j0 {
				e.totalBits = uint8(k) + e.valueBits
				e.delta = int16(((f + j) << k) - nstates)
			} else {
				e.totalBits = uint8(k-1) + e.valueBits
				e.delta = int16((j - j0) << (k - 1))
			}
			t = append(t, e)
		}
	}
	for len(t) < nstates {
		t = append(t, valEntry{})
	}
	return t, nil
}

// inStream liest einen Bitstrom rückwärts (vom Ende des Puffers zum Anfang).
type inStream struct {
	accum uint64
	n     int
	buf   []byte
	pos   int // Bytes vor pos sind noch ungelesen
}

// Der Strom endet bei end; beim Nachladen dürfen (wie beim Referenzdecoder)
// auch Bytes vor dem Nutzdatenbeginn gelesen werden – sie werden nie verwendet.
func newInStream(buf []byte, end int, extra int) (*inStream, error) {
	s := &inStream{buf: buf, pos: end}
	if extra != 0 {
		if s.pos < 8 {
			return nil, ErrCorrupt
		}
		s.pos -= 8
		s.accum = binary.LittleEndian.Uint64(buf[s.pos:])
		s.n = extra + 64
	} else {
		if s.pos < 7 {
			return nil, ErrCorrupt
		}
		s.pos -= 7
		var b [8]byte
		copy(b[:], buf[s.pos:s.pos+7])
		s.accum = binary.LittleEndian.Uint64(b[:])
		s.n = 56
	}
	if s.n < 56 || s.n >= 64 || s.accum>>uint(s.n) != 0 {
		return nil, ErrCorrupt
	}
	return s, nil
}

func (s *inStream) flush() error {
	nb := (63 - s.n) &^ 7
	if nb == 0 {
		return nil
	}
	k := nb >> 3
	if s.pos < k {
		return ErrCorrupt
	}
	s.pos -= k
	var in uint64
	for i := k - 1; i >= 0; i-- {
		in = in<<8 | uint64(s.buf[s.pos+i])
	}
	s.accum = s.accum<<uint(nb) | in
	s.n += nb
	return nil
}

func (s *inStream) pull(n int) (uint64, error) {
	if n > s.n {
		return 0, ErrCorrupt
	}
	s.n -= n
	r := s.accum >> uint(s.n)
	s.accum &= 1<<uint(s.n) - 1
	return r, nil
}

func (h *header) decode(out []byte, blk []byte) ([]byte, error) {
	litT, err := buildLit(statesLit, h.litFreq[:])
	if err != nil {
		return out, err
	}
	lT, err := buildVal(statesL, h.lFreq[:], lBits[:], lBase[:])
	if err != nil {
		return out, err
	}
	mT, err := buildVal(statesM, h.mFreq[:], mBits[:], mBase[:])
	if err != nil {
		return out, err
	}
	dT, err := buildVal(statesD, h.dFreq[:], dBits[:], dBase[:])
	if err != nil {
		return out, err
	}
	// Literale
	in, err := newInStream(blk, h.headerSize+int(h.litPayload), h.litBits)
	if err != nil {
		return out, err
	}
	lits := make([]byte, int(h.nLiterals)+4)
	st := [4]int{int(h.litState[0]), int(h.litState[1]), int(h.litState[2]), int(h.litState[3])}
	for i := 0; i < int(h.nLiterals); i += 4 {
		if err := in.flush(); err != nil {
			return out, err
		}
		for j := 0; j < 4; j++ {
			e := litT[st[j]]
			v, err := in.pull(int(e.k))
			if err != nil {
				return out, err
			}
			lits[i+j] = e.symbol
			st[j] = int(e.delta) + int(v)
			if st[j] < 0 || st[j] >= statesLit {
				return out, ErrCorrupt
			}
		}
	}
	// L/M/D-Tripel
	in, err = newInStream(blk, h.headerSize+int(h.litPayload)+int(h.lmdPayload), h.lmdBits)
	if err != nil {
		return out, err
	}
	ls, ms, ds := int(h.lState), int(h.mState), int(h.dState)
	val := func(t []valEntry, state *int) (int, error) {
		e := t[*state]
		v, err := in.pull(int(e.totalBits))
		if err != nil {
			return 0, err
		}
		*state = int(e.delta) + int(v>>e.valueBits)
		if *state < 0 || *state >= len(t) {
			return 0, ErrCorrupt
		}
		return int(e.vbase) + int(v&(1<<e.valueBits-1)), nil
	}
	start := len(out)
	litPos := 0
	D := -1
	for i := 0; i < int(h.nMatches); i++ {
		if err := in.flush(); err != nil {
			return out, err
		}
		L, err := val(lT, &ls)
		if err != nil {
			return out, err
		}
		M, err := val(mT, &ms)
		if err != nil {
			return out, err
		}
		nd, err := val(dT, &ds)
		if err != nil {
			return out, err
		}
		if nd != 0 {
			D = nd
		}
		if litPos+L > int(h.nLiterals) {
			return out, ErrCorrupt
		}
		out = append(out, lits[litPos:litPos+L]...)
		litPos += L
		if M > 0 {
			if D <= 0 || D > len(out) {
				return out, ErrCorrupt
			}
			out = copyMatch(out, D, M)
		}
		if len(out)-start > int(h.rawBytes) {
			return out, ErrCorrupt
		}
	}
	if len(out)-start != int(h.rawBytes) {
		return out, ErrCorrupt
	}
	return out, nil
}

func copyMatch(out []byte, d, m int) []byte {
	p := len(out) - d
	if d >= m {
		return append(out, out[p:p+m]...)
	}
	for i := 0; i < m; i++ {
		out = append(out, out[p+i])
	}
	return out
}

// ---------- LZVN ----------

// DecodeLZVN dekomprimiert einen LZVN-Datenstrom (ohne Blockkopf) auf
// höchstens size Bytes.
func DecodeLZVN(src []byte, size int) ([]byte, error) {
	if size < 0 || size > maxOutput {
		return nil, ErrCorrupt
	}
	return lzvnAppend(make([]byte, 0, size), src, size)
}

func lzvnAppend(out, src []byte, size int) ([]byte, error) {
	limit := len(out) + size
	D := 0
	i := 0
	lit := func(l int) error {
		if i+l > len(src) || len(out)+l > limit {
			return ErrCorrupt
		}
		out = append(out, src[i:i+l]...)
		i += l
		return nil
	}
	match := func(m int) error {
		if D <= 0 || D > len(out) || len(out)+m > limit {
			return ErrCorrupt
		}
		out = copyMatch(out, D, m)
		return nil
	}
	for i < len(src) {
		op := src[i]
		var L, M int
		switch {
		case op == 0x06: // Ende
			if len(out) != limit {
				return out, ErrCorrupt
			}
			return out, nil
		case op == 0x0E || op == 0x16: // nop
			i++
			continue
		case op >= 0xE0 && op <= 0xEF: // Literale
			if op == 0xE0 {
				if i+2 > len(src) {
					return out, ErrCorrupt
				}
				L = int(src[i+1]) + 16
				i += 2
			} else {
				L = int(op & 0x0F)
				i++
			}
			if err := lit(L); err != nil {
				return out, err
			}
			continue
		case op >= 0xF0: // Match mit vorheriger Distanz
			if op == 0xF0 {
				if i+2 > len(src) {
					return out, ErrCorrupt
				}
				M = int(src[i+1]) + 16
				i += 2
			} else {
				M = int(op & 0x0F)
				i++
			}
			if err := match(M); err != nil {
				return out, err
			}
			continue
		case op >= 0xA0 && op <= 0xBF: // mittlere Distanz
			if i+3 > len(src) {
				return out, ErrCorrupt
			}
			b1, b2 := int(src[i+1]), int(src[i+2])
			L = int(op>>3) & 3
			M = (int(op&7)<<2 | b1&3) + 3
			i += 3
			if err := lit(L); err != nil {
				return out, err
			}
			D = b1>>2 | b2<<6
			if err := match(M); err != nil {
				return out, err
			}
			continue
		case (op >= 0x70 && op <= 0x7F) || (op >= 0xD0 && op <= 0xDF):
			return out, ErrCorrupt
		}
		// sml_d / pre_d / lrg_d: LLMMMxxx
		L = int(op >> 6)
		M = int(op>>3&7) + 3
		switch op & 7 {
		case 6: // vorherige Distanz
			if op < 0x40 {
				return out, ErrCorrupt // undefiniert
			}
			i++
			if err := lit(L); err != nil {
				return out, err
			}
		case 7: // große Distanz
			if i+3 > len(src) {
				return out, ErrCorrupt
			}
			nd := int(src[i+1]) | int(src[i+2])<<8
			i += 3
			if err := lit(L); err != nil {
				return out, err
			}
			D = nd
		default: // kleine Distanz
			if i+2 > len(src) {
				return out, ErrCorrupt
			}
			nd := int(op&7)<<8 | int(src[i+1])
			i += 2
			if err := lit(L); err != nil {
				return out, err
			}
			D = nd
		}
		if err := match(M); err != nil {
			return out, err
		}
	}
	return out, ErrCorrupt
}
