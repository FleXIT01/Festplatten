package zstd

import (
	"encoding/binary"
	"io"
)

// Measure bestimmt die Länge der zusammenhängenden zstd-Frames ab off (höchstens max Bytes), ohne sie zu entpacken: Jeder
// Block nennt seine Länge. raw ist die Obergrenze für die entpackte Größe. n ist 0, wenn dort kein vollständiger Frame
// beginnt.
func Measure(r io.ReaderAt, off, max int64) (n, raw int64) {
	w := &walker{r: r, off: off, end: max}
	for {
		b := w.at(n, 4)
		if b == nil {
			return n, raw
		}
		if m := binary.LittleEndian.Uint32(b); m&0xFFFFFFF0 == 0x184D2A50 { // überspringbar
			if b = w.at(n, 8); b == nil {
				return n, raw
			}
			end := n + 8 + int64(binary.LittleEndian.Uint32(b[4:]))
			if end > max {
				return n, raw
			}
			n = end
			continue
		} else if m != frameMagic {
			return n, raw
		}
		end, size := w.frame(n + 4)
		if end == 0 {
			return n, raw
		}
		n, raw = end, raw+size
	}
}

type walker struct {
	r        io.ReaderAt
	off, end int64
	buf      [16]byte
}

// at liest k Bytes an der Stelle p (nil: nicht da).
func (w *walker) at(p int64, k int) []byte {
	if p < 0 || p > w.end-int64(k) {
		return nil
	}
	b := w.buf[:k]
	if n, _ := w.r.ReadAt(b, w.off+p); n < k {
		return nil
	}
	return b
}

// frame geht einen Frame ab p (hinter der Kennung) durch und liefert die Stelle dahinter (0: unvollständig oder falsch).
func (w *walker) frame(p int64) (end, raw int64) {
	b := w.at(p, 1)
	if b == nil || b[0]&0x08 != 0 {
		return 0, 0
	}
	fhd := b[0]
	single, dict := fhd&0x20 != 0, int64([4]int{0, 1, 2, 4}[fhd&3])
	p++
	if !single {
		if b = w.at(p, 1); b == nil || b[0]>>3 > 21 {
			return 0, 0
		}
		p++
	}
	if b = w.at(p, int(dict)); b == nil {
		return 0, 0
	}
	for _, x := range b {
		if x != 0 {
			return 0, 0 // Wörterbücher kann fpt nicht
		}
	}
	p += dict + int64([4]int{0, 2, 4, 8}[fhd>>6])
	if fhd>>6 == 0 && single {
		p++
	}
	for {
		if b = w.at(p, 3); b == nil {
			return 0, 0
		}
		h := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
		size := int64(h >> 3)
		if p += 3; size > maxBlockSize {
			return 0, 0
		}
		switch h >> 1 & 3 {
		case 0:
			p, raw = p+size, raw+size
		case 1:
			p, raw = p+1, raw+size
		case 2:
			p, raw = p+size, raw+maxBlockSize
		default:
			return 0, 0
		}
		if h&1 != 0 {
			break
		}
	}
	if fhd&0x04 != 0 {
		p += 4
	}
	if p > w.end {
		return 0, 0
	}
	return p, raw
}
