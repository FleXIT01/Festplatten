package carve

import (
	"encoding/binary"
	"math/bits"
)

// flacLen bestimmt die exakte Länge einer FLAC-Datei: Metadatenblöcke, dann jeden Frame bis zu
// seinem Ende durchlaufen (Kopf, Unterframes, Restsignal) und mit der CRC-16 des Frames bestätigen.
// Früher wurde bis zur nächsten FLAC-Signatur gelesen (bis 2 GiB) – die letzte FLAC-Datei eines
// Laufwerks fand so gar kein Ende und wurde verworfen, alle anderen bekamen fremde Daten angehängt.
// Ist mittendrin ein Stück beschädigt, geht es mit dem nächsten heilen Frame weiter; Player überspringen die Stelle.
func flacLen(r Reader, off, max int64) (int64, string) {
	return scanFlac(r, off, max).length(r, off, max)
}

func (s flacScan) length(r Reader, off, max int64) (int64, string) {
	if s.frames == 0 || s.end-off > max {
		return 0, ""
	}
	if t := rd(r, s.end, 3); string(t) == "TAG" && s.end+128-off <= max { // ID3v1 am Ende
		s.end += 128
	}
	return s.end - off, ""
}

type flacScan struct {
	frameScan
	whole bool  // alle angekündigten Samples sind da
	total int64 // angekündigte Samples, 0 = keine Angabe
}

// flacHead liest die Angaben am Anfang; pos ist der erste Frame.
func flacHead(r Reader, off, max int64) (st flacStream, pos int64, ok bool) {
	pos = off + 4
	var si []byte
	for i := 0; i < 128; i++ {
		h := rd(r, pos, 4)
		if len(h) < 4 {
			return st, 0, false
		}
		l := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		if i == 0 {
			if h[0]&0x7f != 0 || l != 34 { // STREAMINFO muss zuerst kommen
				return st, 0, false
			}
			if si = rd(r, pos+4, 34); len(si) < 34 {
				return st, 0, false
			}
		}
		pos += 4 + l
		if pos-off > max {
			return st, 0, false
		}
		if h[0]&0x80 != 0 {
			break
		}
	}
	st = flacStream{
		maxBlock: int(binary.BigEndian.Uint16(si[2:])),
		maxFrame: int64(si[7])<<16 | int64(si[8])<<8 | int64(si[9]),
		rate:     int(binary.BigEndian.Uint32(si[10:]) >> 12),
		channels: int(si[12]>>1&7) + 1,
		bps:      int(binary.BigEndian.Uint16(si[12:])>>4&31) + 1,
		total:    int64(binary.BigEndian.Uint64(si[10:]) & (1<<36 - 1)),
	}
	if st.maxBlock < 16 || st.rate == 0 {
		return st, 0, false
	}
	return st, pos, true
}

// window ist die Fenstergröße je Frame: laut STREAMINFO, sonst die größtmögliche unkomprimierte Größe.
func (st *flacStream) window() int64 {
	win := st.maxFrame
	if win <= 0 || win > 16<<20 {
		win = int64(st.maxBlock)*int64(st.channels)*int64(st.bps+1)/8 + 64
	}
	return win + 64
}

func scanFlac(r Reader, off, max int64) (s flacScan) {
	st, pos, ok := flacHead(r, off, max)
	if !ok {
		return s
	}
	defer func() {
		if s.gaps == 0 {
			s.clean = s.end
		}
	}()
	win := st.window()
	s.total = st.total
	var samples int64
	s.end = pos
	for pos-off < max {
		fl, n := parseFlacFrame(rd(r, pos, int(win)), &st)
		if fl <= 0 {
			if s.frames == 0 {
				return s
			}
			if pos = flacResync(r, pos, min64(pos+frameGap, off+max), win, &st); pos < 0 {
				return s
			}
			if s.gaps++; s.gaps == 1 {
				s.clean = s.end
			}
			continue
		}
		s.frames++
		samples += int64(n)
		pos += int64(fl)
		s.end = pos
		if st.total > 0 && samples >= st.total {
			s.whole = true
			break
		}
	}
	return s
}

// flacResync sucht hinter einer Schadstelle den nächsten heilen Frame; -1 = keiner oder vorher beginnt eine neue Datei.
func flacResync(r Reader, pos, end, win int64, st *flacStream) int64 {
	w := bytesAt{r: r, end: end}
	for q := pos; q < end; q++ {
		b := w.at(q, 2)
		if b == nil {
			return -1
		}
		if q%512 == 0 {
			if h := rd(r, q, 8); len(h) == 8 && startsFile(h) {
				return -1
			}
		}
		if b[0] != 0xFF || b[1]&0xFE != 0xF8 || q == pos {
			continue
		}
		if n, _ := parseFlacFrame(rd(r, q, int(win)), st); n > 0 {
			return q
		}
	}
	return -1
}

type flacStream struct {
	maxBlock, rate, channels, bps int
	maxFrame, total               int64
}

// parseFlacFrame liefert die Länge des Frames am Anfang von b und seine Sample-Anzahl (0: kein
// gültiger Frame).
func parseFlacFrame(b []byte, st *flacStream) (int, int) {
	if len(b) < 6 || b[0] != 0xFF || b[1]&0xFE != 0xF8 {
		return 0, 0
	}
	bsCode, srCode := b[2]>>4, b[2]&15
	chCode, ssCode := b[3]>>4, b[3]>>1&7
	if bsCode == 0 || srCode == 15 || chCode > 10 || ssCode == 3 || b[3]&1 != 0 {
		return 0, 0
	}
	// Frame- bzw. Samplenummer (UTF-8-artig, 1–7 Byte)
	p := 4
	c := b[p]
	n := 0
	switch {
	case c < 0x80:
		n = 0
	case c&0xE0 == 0xC0:
		n = 1
	case c&0xF0 == 0xE0:
		n = 2
	case c&0xF8 == 0xF0:
		n = 3
	case c&0xFC == 0xF8:
		n = 4
	case c&0xFE == 0xFC:
		n = 5
	case c == 0xFE:
		n = 6
	default:
		return 0, 0
	}
	p++
	for i := 0; i < n; i++ {
		if p >= len(b) || b[p]&0xC0 != 0x80 {
			return 0, 0
		}
		p++
	}
	block := 0
	switch {
	case bsCode == 1:
		block = 192
	case bsCode <= 5:
		block = 576 << (bsCode - 2)
	case bsCode == 6:
		if p >= len(b) {
			return 0, 0
		}
		block = int(b[p]) + 1
		p++
	case bsCode == 7:
		if p+1 >= len(b) {
			return 0, 0
		}
		block = int(binary.BigEndian.Uint16(b[p:])) + 1
		p += 2
	default:
		block = 256 << (bsCode - 8)
	}
	switch srCode {
	case 12:
		p++
	case 13, 14:
		p += 2
	}
	if p >= len(b) || crc8(b[:p]) != b[p] {
		return 0, 0
	}
	p++
	bps := st.bps
	switch ssCode {
	case 1:
		bps = 8
	case 2:
		bps = 12
	case 4:
		bps = 16
	case 5:
		bps = 20
	case 6:
		bps = 24
	case 7:
		bps = 32
	}
	chans := int(chCode) + 1
	if chCode >= 8 {
		chans = 2
	}
	if block > 65536 {
		return 0, 0
	}
	br := bitReader{b: b, pos: p * 8}
	for ch := 0; ch < chans; ch++ {
		sb := bps
		if (chCode == 8 && ch == 1) || (chCode == 9 && ch == 0) || (chCode == 10 && ch == 1) {
			sb++ // Seitenkanal
		}
		if !skipSubframe(&br, block, sb) {
			return 0, 0
		}
	}
	end := (br.pos + 7) / 8
	if end+2 > len(b) || br.bad {
		return 0, 0
	}
	if crc16(b[:end]) != binary.BigEndian.Uint16(b[end:]) {
		return 0, 0
	}
	return end + 2, block
}

func skipSubframe(br *bitReader, block, bps int) bool {
	if br.read(1) != 0 {
		return false
	}
	typ := int(br.read(6))
	if br.read(1) == 1 { // „wasted bits“
		k := br.unary() + 1
		bps -= k
	}
	if bps <= 0 || bps > 33 {
		return false
	}
	switch {
	case typ == 0: // konstant
		br.skip(bps)
	case typ == 1: // unverändert
		br.skip(bps * block)
	case typ >= 8 && typ <= 12: // feste Vorhersage
		order := typ - 8
		if order > block {
			return false
		}
		br.skip(bps * order)
		return skipResidual(br, block, order)
	case typ >= 32: // LPC
		order := typ - 31
		if order > block {
			return false
		}
		br.skip(bps * order)
		prec := int(br.read(4))
		if prec == 15 {
			return false
		}
		br.skip(5 + order*(prec+1))
		return skipResidual(br, block, order)
	default:
		return false
	}
	return !br.bad
}

func skipResidual(br *bitReader, block, order int) bool {
	method := br.read(2)
	if method > 1 {
		return false
	}
	pbits, esc := 4, uint64(15)
	if method == 1 {
		pbits, esc = 5, 31
	}
	po := int(br.read(4))
	parts := 1 << po
	if block%parts != 0 || block/parts < order && po > 0 {
		return false
	}
	for i := 0; i < parts; i++ {
		n := block / parts
		if i == 0 {
			n -= order
		}
		if n < 0 {
			return false
		}
		k := br.read(pbits)
		if k == esc {
			br.skip(int(br.read(5)) * n)
			continue
		}
		for j := 0; j < n && !br.bad; j++ {
			br.unary()
			br.skip(int(k))
		}
	}
	return !br.bad
}

// bitReader liest MSB zuerst; Lesen über das Ende setzt bad.
type bitReader struct {
	b   []byte
	pos int
	bad bool
}

func (r *bitReader) read(n int) uint64 {
	if r.pos+n > len(r.b)*8 {
		r.bad = true
		r.pos = len(r.b) * 8
		return 0
	}
	var v uint64
	for n > 0 {
		byt := r.b[r.pos>>3]
		off := r.pos & 7
		take := 8 - off
		if take > n {
			take = n
		}
		v = v<<uint(take) | uint64(byt>>uint(8-off-take))&(1<<uint(take)-1)
		r.pos += take
		n -= take
	}
	return v
}

func (r *bitReader) skip(n int) {
	if n < 0 || r.pos+n > len(r.b)*8 {
		r.bad = true
		r.pos = len(r.b) * 8
		return
	}
	r.pos += n
}

// unary zählt Nullbits bis zur nächsten Eins (und überspringt diese).
func (r *bitReader) unary() int {
	n := 0
	for !r.bad {
		if r.pos >= len(r.b)*8 {
			r.bad = true
			return n
		}
		byt := r.b[r.pos>>3] << uint(r.pos&7)
		avail := 8 - r.pos&7
		if byt == 0 {
			n += avail
			r.pos += avail
			continue
		}
		z := bits.LeadingZeros8(byt)
		n += z
		r.pos += z + 1
		return n
	}
	return n
}

func crc8(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
		for i := 0; i < 8; i++ {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

var crc16Tab = func() (t [256]uint16) {
	for i := range t {
		c := uint16(i) << 8
		for j := 0; j < 8; j++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return
}()

func crc16(b []byte) uint16 {
	var c uint16
	for _, x := range b {
		c = c<<8 ^ crc16Tab[byte(c>>8)^x]
	}
	return c
}
