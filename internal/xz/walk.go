package xz

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
)

// Measure bestimmt die Länge der zusammenhängenden xz-Ströme ab off (höchstens max Bytes), ohne sie zu entpacken: Jeder
// Abschnitt nennt seine gepackte Länge, und das Verzeichnis am Ende ist mit Prüfsummen gesichert. raw ist die entpackte
// Größe. n ist 0, wenn dort kein vollständiger Strom beginnt.
func Measure(r io.ReaderAt, off, max int64) (n, raw int64) {
	w := &walker{r: r, off: off, end: max}
	for {
		p, sum := w.stream(n)
		if p == 0 {
			return n, raw
		}
		n, raw = p, raw+sum
		for z := w.at(p, 4); bytes.Equal(z, []byte{0, 0, 0, 0}); z = w.at(p, 4) { // Auffüllung zählt nur vor einem weiteren Strom
			if p += 4; p-n > 1<<16 {
				return n, raw
			}
		}
		if p > n {
			q, sum := w.stream(p)
			if q == 0 {
				return n, raw
			}
			n, raw = q, raw+sum
		}
	}
}

type walker struct {
	r        io.ReaderAt
	off, end int64
	buf      [1024]byte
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

// stream geht einen Strom ab start durch und liefert die Stelle dahinter (0: unvollständig oder beschädigt).
func (w *walker) stream(start int64) (end, raw int64) {
	h := w.at(start, 12)
	if h == nil || !bytes.Equal(h[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) || h[6] != 0 || h[7] > 15 ||
		crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) {
		return 0, 0
	}
	flags := [2]byte{h[6], h[7]}
	check := int64([16]int{0, 4, 4, 4, 8, 8, 8, 16, 16, 16, 32, 32, 32, 64, 64, 64}[h[7]])
	p, blocks := start+12, uint64(0)
	for ; ; blocks++ {
		b := w.at(p, 1)
		if b == nil {
			return 0, 0
		}
		if b[0] == 0 {
			break
		}
		k := (int(b[0]) + 1) * 4
		if b = w.at(p, k); b == nil || crc32.ChecksumIEEE(b[:k-4]) != binary.LittleEndian.Uint32(b[k-4:]) {
			return 0, 0
		}
		if p = w.lzma2(p + int64(k)); p == 0 {
			return 0, 0
		}
		for ; (p-start)%4 != 0; p++ {
			if b = w.at(p, 1); b == nil || b[0] != 0 {
				return 0, 0
			}
		}
		p += check
	}
	return w.index(start, p, blocks, flags)
}

// lzma2 springt von Stück zu Stück.
func (w *walker) lzma2(p int64) int64 {
	for {
		b := w.at(p, 1)
		switch {
		case b == nil:
			return 0
		case b[0] == 0:
			return p + 1
		case b[0] <= 2: // ungepackt
			if b = w.at(p, 3); b == nil {
				return 0
			}
			p += 3 + int64(binary.BigEndian.Uint16(b[1:])) + 1
		case b[0] >= 0x80:
			if b = w.at(p, 5); b == nil {
				return 0
			}
			if b[0] >= 0xC0 { // mit neuen Einstellungen
				p++
			}
			p += 5 + int64(binary.BigEndian.Uint16(b[3:])) + 1
		default:
			return 0
		}
	}
}

// index prüft das Verzeichnis ab p und den Schluss.
func (w *walker) index(start, p int64, blocks uint64, flags [2]byte) (end, raw int64) {
	sum, from := crc32.NewIEEE(), p
	next := func() (byte, bool) {
		b := w.at(p, 1)
		if b == nil {
			return 0, false
		}
		sum.Write(b)
		p++
		return b[0], true
	}
	num := func() (v uint64, ok bool) {
		for s := uint(0); s < 63; s += 7 {
			b, ok := next()
			if !ok {
				return 0, false
			}
			if v |= uint64(b&0x7F) << s; b < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	next()
	if n, ok := num(); !ok || n != blocks {
		return 0, 0
	}
	for i := uint64(0); i < blocks; i++ {
		_, ok1 := num()
		u, ok2 := num()
		if !ok1 || !ok2 || u > 1<<62 || raw > 1<<62 {
			return 0, 0
		}
		raw += int64(u)
	}
	for (p-from)%4 != 0 {
		if b, ok := next(); !ok || b != 0 {
			return 0, 0
		}
	}
	size := p + 4 - from
	b := w.at(p, 16)
	if b == nil || binary.LittleEndian.Uint32(b) != sum.Sum32() {
		return 0, 0
	}
	f := b[4:]
	if crc32.ChecksumIEEE(f[4:10]) != binary.LittleEndian.Uint32(f) || (int64(binary.LittleEndian.Uint32(f[4:]))+1)*4 != size ||
		f[8] != flags[0] || f[9] != flags[1] || f[10] != 'Y' || f[11] != 'Z' {
		return 0, 0
	}
	return p + 16, raw
}
