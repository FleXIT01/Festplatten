package fsx

import "errors"

var errLZO = errors.New("LZO-Daten beschädigt")

// lzo1xDecompress dekomprimiert einen LZO1X-Block (wie lzo1x_decompress_safe)
// auf höchstens max Bytes. Alle Zugriffe sind grenzgeprüft. Beginnt der Block
// mit 17 und einer Versionsnummer, ist es LZO-RLE (Linux, z. B. F2FS, zram):
// dann gibt es zusätzlich kodierte Null-Läufe.
func lzo1xDecompress(in []byte, max int) ([]byte, error) {
	out := make([]byte, 0, max)
	ip := 0
	next := func() (int, error) {
		if ip >= len(in) {
			return 0, errLZO
		}
		ip++
		return int(in[ip-1]), nil
	}
	lit := func(n int) error {
		if n < 0 || ip+n > len(in) || len(out)+n > max {
			return errLZO
		}
		out = append(out, in[ip:ip+n]...)
		ip += n
		return nil
	}
	match := func(dist, n int) error {
		if dist <= 0 || dist > len(out) || len(out)+n > max {
			return errLZO
		}
		p := len(out) - dist
		for i := 0; i < n; i++ {
			out = append(out, out[p+i])
		}
		return nil
	}
	zeros := func() (int, error) { // Längenerweiterung: Nullbytes zählen je 255
		n := 0
		for ip < len(in) && in[ip] == 0 {
			n += 255
			ip++
			if n > 1<<24 {
				return 0, errLZO
			}
		}
		b, err := next()
		return n + b, err
	}
	const (
		top = iota
		firstLit
		inMatch
	)
	var t int
	var err error
	phase := top
	rle := -1
	if len(in) == 0 {
		return nil, errLZO
	}
	version := 0
	if len(in) >= 5 && in[0] == 17 {
		version = int(in[1])
		ip = 2
	}
	if in[ip] > 17 {
		t = int(in[ip]) - 17
		ip++
		if err := lit(t); err != nil {
			return out, err
		}
		if t < 4 {
			if t, err = next(); err != nil {
				return out, err
			}
			phase = inMatch
		} else {
			phase = firstLit
		}
	}
	for iter := 0; iter < 1<<26; iter++ {
		switch phase {
		case top:
			if t, err = next(); err != nil {
				return out, err
			}
			if t >= 16 {
				phase = inMatch
				continue
			}
			if t == 0 {
				z, err := zeros()
				if err != nil {
					return out, err
				}
				t = 15 + z
			}
			if err := lit(t + 3); err != nil {
				return out, err
			}
			phase = firstLit
			continue
		case firstLit:
			if t, err = next(); err != nil {
				return out, err
			}
			if t >= 16 {
				phase = inMatch
				continue
			}
			b, err := next()
			if err != nil {
				return out, err
			}
			if err := match(1+0x800+(t>>2)+(b<<2), 3); err != nil {
				return out, err
			}
		case inMatch:
			var dist, n int
			rle = -1
			switch {
			case t >= 64:
				b, err := next()
				if err != nil {
					return out, err
				}
				dist, n = 1+((t>>2)&7)+(b<<3), (t>>5)+1
			case t >= 32:
				n = t & 31
				if n == 0 {
					z, err := zeros()
					if err != nil {
						return out, err
					}
					n = 31 + z
				}
				n += 2
				if ip+2 > len(in) {
					return out, errLZO
				}
				v := int(in[ip]) | int(in[ip+1])<<8
				ip += 2
				dist = 1 + v>>2
			case t >= 16 && version > 0 && t&0xf8 == 0x18 && ip+3 <= len(in) && in[ip]&0xfc == 0xfc && in[ip+1] == 0xff:
				// Null-Lauf (nur LZO-RLE)
				n = (t & 7) | int(in[ip+2])<<3 + 4
				if len(out)+n > max {
					return out, errLZO
				}
				out = append(out, make([]byte, n)...)
				rle = int(in[ip] & 3)
				ip += 3
			case t >= 16:
				dist = (t & 8) << 11
				n = t & 7
				if n == 0 {
					z, err := zeros()
					if err != nil {
						return out, err
					}
					n = 7 + z
				}
				n += 2
				if ip+2 > len(in) {
					return out, errLZO
				}
				v := int(in[ip]) | int(in[ip+1])<<8
				ip += 2
				dist += v >> 2
				if dist == 0 { // Endemarke
					return out, nil
				}
				dist += 0x4000
			default:
				b, err := next()
				if err != nil {
					return out, err
				}
				dist, n = 1+(t>>2)+(b<<2), 2
			}
			if rle < 0 {
				if err := match(dist, n); err != nil {
					return out, err
				}
			}
		}
		// nach einem Match: 0–3 Literale laut den unteren Bits des vorletzten Bytes
		if ip < 2 {
			return out, errLZO
		}
		s := int(in[ip-2] & 3)
		if rle >= 0 {
			s, rle = rle, -1
		}
		if s == 0 {
			phase = top
			continue
		}
		if err := lit(s); err != nil {
			return out, err
		}
		if t, err = next(); err != nil {
			return out, err
		}
		phase = inMatch
	}
	return out, errLZO
}
