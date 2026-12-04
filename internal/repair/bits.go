package repair

import "errors"

var errBits = errors.New("Bitstrom zu kurz")

// bitReader liest H.264/HEVC-Syntaxelemente (MSB zuerst) aus einem RBSP ohne Emulationsschutz-Bytes.
type bitReader struct {
	b   []byte
	pos int // in Bit
	err error
}

// rbsp entfernt die Emulationsschutz-Bytes (00 00 03 → 00 00) aus einer NAL-Einheit.
func rbsp(nal []byte) []byte {
	out := make([]byte, 0, len(nal))
	zeros := 0
	for _, c := range nal {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

func (r *bitReader) u(n int) uint64 {
	var v uint64
	for i := 0; i < n; i++ {
		if r.pos >= len(r.b)*8 {
			r.err = errBits
			return 0
		}
		v = v<<1 | uint64(r.b[r.pos/8]>>(7-uint(r.pos%8))&1)
		r.pos++
	}
	return v
}

func (r *bitReader) flag() bool { return r.u(1) == 1 }

func (r *bitReader) skip(n int) { r.u(n) }

// ue liest Exp-Golomb (vorzeichenlos).
func (r *bitReader) ue() uint64 {
	zeros := 0
	for r.u(1) == 0 {
		if r.err != nil || zeros > 31 {
			r.err = errBits
			return 0
		}
		zeros++
	}
	return (1<<uint(zeros) - 1) + r.u(zeros)
}

func (r *bitReader) se() int64 {
	v := r.ue()
	if v&1 == 1 {
		return int64(v+1) / 2
	}
	return -int64(v / 2)
}
