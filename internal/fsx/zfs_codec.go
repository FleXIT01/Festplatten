package fsx

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/flexit01/festplatten/internal/num"
	"github.com/flexit01/festplatten/internal/zstd"
)

// ZFS-Kompressionsverfahren (enum zio_compress)
const (
	zcOff   = 2
	zcLZJB  = 3
	zcEmpty = 4
	zcGzip1 = 5
	zcGzip9 = 13
	zcZLE   = 14
	zcLZ4   = 15
	zcZstd  = 16
)

func zfsCompName(c int) string {
	switch {
	case c == zcOff || c == 0:
		return "keine"
	case c == zcLZJB:
		return "lzjb"
	case c == zcEmpty:
		return "leer"
	case c >= zcGzip1 && c <= zcGzip9:
		return fmt.Sprintf("gzip-%d", c-zcGzip1+1)
	case c == zcZLE:
		return "zle"
	case c == zcLZ4:
		return "lz4"
	case c == zcZstd:
		return "zstd"
	}
	return fmt.Sprintf("Verfahren %d", c)
}

// zfsDecompress entpackt einen physischen Block auf lsize Bytes.
func zfsDecompress(comp int, src []byte, lsize int) ([]byte, error) {
	switch {
	case comp == zcOff || comp == 0 || comp == 1:
		if len(src) >= lsize {
			return src[:lsize], nil
		}
		out := make([]byte, lsize)
		copy(out, src)
		return out, nil
	case comp == zcEmpty:
		return make([]byte, lsize), nil
	case comp == zcLZJB:
		return lzjbDecompress(src, lsize)
	case comp >= zcGzip1 && comp <= zcGzip9:
		zr, err := zlib.NewReader(bytes.NewReader(src))
		if err != nil {
			return nil, err
		}
		out := make([]byte, lsize)
		if _, err := io.ReadFull(zr, out); err != nil {
			return nil, fmt.Errorf("gzip: %v", err)
		}
		return out, nil
	case comp == zcZLE:
		return zleDecompress(src, lsize)
	case comp == zcLZ4:
		if len(src) < 4 {
			return nil, errors.New("lz4: Block zu kurz")
		}
		n := num.Len(binary.BigEndian.Uint32(src))
		if n > len(src)-4 || n < 0 {
			return nil, errors.New("lz4: Längenangabe unplausibel")
		}
		return lz4Block(src[4:4+n], lsize)
	case comp == zcZstd:
		if len(src) < 8 {
			return nil, errors.New("zstd: Block zu kurz")
		}
		n := num.Len(binary.BigEndian.Uint32(src))
		if n > len(src)-8 || n < 0 {
			return nil, errors.New("zstd: Längenangabe unplausibel")
		}
		// ZFS speichert den zstd-Rahmen ohne Magic (ZSTD_f_zstd1_magicless)
		frame := append([]byte{0x28, 0xB5, 0x2F, 0xFD}, src[8:8+n]...)
		out, err := zstd.Decode(frame, lsize)
		if err != nil {
			return nil, err
		}
		if len(out) < lsize {
			out = append(out, make([]byte, lsize-len(out))...)
		}
		return out[:lsize], nil
	}
	return nil, fmt.Errorf("Kompression %s nicht unterstützt", zfsCompName(comp))
}

func lzjbDecompress(src []byte, lsize int) ([]byte, error) {
	const matchBits, matchMin = 6, 3
	const offMask = 1<<(16-matchBits) - 1
	dst := make([]byte, lsize)
	d, s := 0, 0
	var copymap byte
	copymask := 1 << 7
	for d < lsize {
		if copymask <<= 1; copymask == 1<<8 {
			copymask = 1
			if s >= len(src) {
				return nil, errors.New("lzjb: Daten zu kurz")
			}
			copymap = src[s]
			s++
		}
		if int(copymap)&copymask != 0 {
			if s+2 > len(src) {
				return nil, errors.New("lzjb: Daten zu kurz")
			}
			mlen := int(src[s]>>(8-matchBits)) + matchMin
			off := (int(src[s])<<8 | int(src[s+1])) & offMask
			s += 2
			c := d - off
			if c < 0 || off == 0 {
				return nil, errors.New("lzjb: ungültiger Verweis")
			}
			for ; mlen > 0 && d < lsize; mlen-- {
				dst[d] = dst[c]
				d++
				c++
			}
		} else {
			if s >= len(src) {
				return nil, errors.New("lzjb: Daten zu kurz")
			}
			dst[d] = src[s]
			d++
			s++
		}
	}
	return dst, nil
}

func zleDecompress(src []byte, lsize int) ([]byte, error) {
	const n = 64
	dst := make([]byte, lsize)
	d, s := 0, 0
	for s < len(src) && d < lsize {
		l := 1 + int(src[s])
		s++
		if l <= n {
			if s+l > len(src) || d+l > lsize {
				return nil, errors.New("zle: Daten beschädigt")
			}
			copy(dst[d:], src[s:s+l])
			s += l
			d += l
		} else {
			d += l - n
		}
	}
	if d < lsize && s < len(src) {
		return nil, errors.New("zle: Daten beschädigt")
	}
	return dst, nil
}

// lz4Block entpackt einen LZ4-Block (ohne Rahmen) auf genau lsize Bytes (Rest: Nullen).
func lz4Block(src []byte, lsize int) ([]byte, error) {
	dst, err := lz4Raw(src, lsize)
	if err == nil && len(dst) < lsize {
		dst = append(dst, make([]byte, lsize-len(dst))...)
	}
	return dst, err
}

// lz4Raw liefert nur, was im Block steht (höchstens lsize Bytes).
func lz4Raw(src []byte, lsize int) ([]byte, error) {
	dst := make([]byte, 0, lsize)
	s := 0
	bad := errors.New("lz4: Daten beschädigt")
	for s < len(src) {
		tok := src[s]
		s++
		lit := int(tok >> 4)
		if lit == 15 {
			for {
				if s >= len(src) {
					return nil, bad
				}
				b := src[s]
				s++
				lit += int(b)
				if b != 255 {
					break
				}
			}
		}
		if s+lit > len(src) || len(dst)+lit > lsize {
			return nil, bad
		}
		dst = append(dst, src[s:s+lit]...)
		s += lit
		if s >= len(src) {
			break // letzte Sequenz: nur Literale
		}
		if s+2 > len(src) {
			return nil, bad
		}
		off := int(src[s]) | int(src[s+1])<<8
		s += 2
		ml := int(tok & 15)
		if ml == 15 {
			for {
				if s >= len(src) {
					return nil, bad
				}
				b := src[s]
				s++
				ml += int(b)
				if b != 255 {
					break
				}
			}
		}
		ml += 4
		if off == 0 || off > len(dst) || len(dst)+ml > lsize {
			return nil, bad
		}
		c := len(dst) - off
		for i := 0; i < ml; i++ {
			dst = append(dst, dst[c+i])
		}
	}
	return dst, nil
}

// ZFS-Prüfsummen (enum zio_checksum)
const (
	zckLabel    = 3
	zckGang     = 4
	zckFletch2  = 6
	zckFletch4  = 7
	zckSHA256   = 8
	zckNoparity = 10
	zckSHA512   = 11
)

// zfsChecksum berechnet die Prüfsumme; ok=false, wenn das Verfahren nicht nachgerechnet werden kann.
func zfsChecksum(typ int, b []byte) (sum [4]uint64, ok bool) {
	switch typ {
	case zckFletch4:
		var a, bb, c, d uint64
		for i := 0; i+4 <= len(b); i += 4 {
			a += uint64(binary.LittleEndian.Uint32(b[i:]))
			bb += a
			c += bb
			d += c
		}
		return [4]uint64{a, bb, c, d}, true
	case zckFletch2:
		var a0, a1, b0, b1 uint64
		for i := 0; i+16 <= len(b); i += 16 {
			a0 += binary.LittleEndian.Uint64(b[i:])
			a1 += binary.LittleEndian.Uint64(b[i+8:])
			b0 += a0
			b1 += a1
		}
		return [4]uint64{a0, a1, b0, b1}, true
	case zckSHA256, zckLabel, zckGang:
		h := sha256.Sum256(b)
		return beWords(h[:]), true
	case zckSHA512:
		h := sha512.Sum512_256(b)
		return beWords(h[:]), true
	}
	return sum, false
}

func beWords(h []byte) [4]uint64 {
	return [4]uint64{binary.BigEndian.Uint64(h), binary.BigEndian.Uint64(h[8:]), binary.BigEndian.Uint64(h[16:]), binary.BigEndian.Uint64(h[24:])}
}

// zfsEmbeddedOK prüft eine eingebettete Prüfsumme (zio_eck_t am Blockende) mit Prüfwert verifier.
func zfsEmbeddedOK(b []byte, verifier [4]uint64) bool {
	if len(b) < 40 {
		return false
	}
	t := len(b) - 40
	if binary.LittleEndian.Uint64(b[t:]) != 0x0210da7ab10c7a11 {
		return false
	}
	var want [4]uint64
	c := make([]byte, len(b))
	copy(c, b)
	for i := 0; i < 4; i++ {
		want[i] = binary.LittleEndian.Uint64(b[t+8+8*i:])
		binary.LittleEndian.PutUint64(c[t+8+8*i:], verifier[i])
	}
	got, _ := zfsChecksum(zckSHA256, c)
	return got == want
}
