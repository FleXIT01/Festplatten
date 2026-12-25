// Package keyfind sucht in Speicherabbildern (RAM-Dump, hiberfil.sys) nach AES-Schlüsseln. Es nutzt
// das Verfahren von aeskeyfind: Ein echter AES-Schlüssel steht im Speicher zusammen mit seinem
// expandierten Rundenschlüssel. Für jede Position wird der Schlüssel expandiert und mit den folgenden
// Bytes verglichen – stimmt die Expansion, ist es mit hoher Wahrscheinlichkeit ein echter Schlüssel.
package keyfind

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"runtime"
	"sync"
)

var sbox [256]byte

func init() {
	// AES-S-Box erzeugen
	var p, q byte = 1, 1
	for {
		// p * 3
		p = p ^ (p << 1) ^ (func() byte {
			if p&0x80 != 0 {
				return 0x1b
			}
			return 0
		}())
		// q / 3 (drei Divisionen durch 3 = Multiplikation mit 0xf6)
		q ^= q << 1
		q ^= q << 2
		q ^= q << 4
		if q&0x80 != 0 {
			q ^= 0x09
		}
		x := q ^ rotl8(q, 1) ^ rotl8(q, 2) ^ rotl8(q, 3) ^ rotl8(q, 4) ^ 0x63
		sbox[p] = x
		if p == 1 {
			break
		}
	}
	sbox[0] = 0x63
}

func rotl8(x byte, s uint) byte { return x<<s | x>>(8-s) }

var rcon = [15]byte{0x00, 0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40, 0x80, 0x1b, 0x36, 0x6c, 0xd8, 0xab, 0x4d}

// expand erzeugt den vollen AES-Schlüsselplan (keyLen 16 oder 32) als Bytes.
func expand(key []byte) []byte {
	nk := len(key) / 4
	var nr int
	if nk == 4 {
		nr = 10
	} else {
		nr = 14
	}
	total := 16 * (nr + 1)
	w := make([]byte, total)
	copy(w, key)
	for i := nk; i < 4*(nr+1); i++ {
		var t [4]byte
		copy(t[:], w[(i-1)*4:i*4])
		if i%nk == 0 {
			t = [4]byte{t[1], t[2], t[3], t[0]} // RotWord
			for j := range t {
				t[j] = sbox[t[j]]
			}
			t[0] ^= rcon[i/nk]
		} else if nk > 6 && i%nk == 4 {
			for j := range t {
				t[j] = sbox[t[j]]
			}
		}
		for j := 0; j < 4; j++ {
			w[i*4+j] = w[(i-nk)*4+j] ^ t[j]
		}
	}
	return w
}

// Key ist ein gefundener Schlüssel.
type Key struct {
	Offset int64
	Bits   int // 128 oder 256
	Hex    string
}

// Find durchsucht buf (Basis-Offset base für die Meldung) nach AES-128/256-Schlüsselplänen, auf allen Kernen.
// tol: erlaubte abweichende Bytes im Rundenschlüssel (0 = exakt; für leicht zerfallene RAM-Dumps höher).
func Find(buf []byte, base int64, tol int, want256, want128 bool) []Key {
	var out []Key
	if want256 {
		out = append(out, find(buf, base, tol, 8)...)
	}
	if want128 {
		out = append(out, find(buf, base, tol, 4)...)
	}
	return out
}

// find sucht Schlüssel aus nk Worten.
func find(buf []byte, base int64, tol, nk int) []Key {
	n := (len(buf)-16*(nk+7))/4 + 1 // mögliche Anfänge
	if n <= 0 {
		return nil
	}
	parts := make([][]Key, runtime.NumCPU())
	var wg sync.WaitGroup
	for w := range parts {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for off, end := n*w/len(parts)*4, n*(w+1)/len(parts)*4; off < end; off += 4 {
				if tol == 0 { // das erste Wort vorab: schließt fast alles aus
					t := binary.LittleEndian.Uint32(buf[off+4*nk-4:])
					if binary.LittleEndian.Uint32(buf[off:])^subWord(t>>8|t<<24)^1 != binary.LittleEndian.Uint32(buf[off+4*nk:]) {
						continue
					}
				}
				if isSchedule(buf[off:], nk, tol) {
					parts[w] = append(parts[w], Key{Offset: base + int64(off), Bits: nk * 32, Hex: hex.EncodeToString(buf[off : off+nk*4])})
				}
			}
		}(w)
	}
	wg.Wait()
	var out []Key
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// isSchedule: Folgt auf den Schlüssel am Anfang von b sein Rundenschlüssel, mit höchstens tol falschen Bytes? Gerechnet
// wird Wort für Wort, denn fast überall passt schon das erste nicht.
func isSchedule(b []byte, nk, tol int) bool {
	b = b[:16*(nk+7)]
	var w [60]uint32
	for i := 0; i < nk; i++ {
		w[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	for i := nk; i < 4*(nk+7); i++ {
		t := w[i-1]
		if i%nk == 0 {
			t = subWord(t>>8|t<<24) ^ uint32(rcon[i/nk])
		} else if nk > 6 && i%nk == 4 {
			t = subWord(t)
		}
		w[i] = w[i-nk] ^ t
		for d := w[i] ^ binary.LittleEndian.Uint32(b[4*i:]); d != 0; d >>= 8 {
			if d&0xff != 0 {
				if tol--; tol < 0 {
					return false
				}
			}
		}
	}
	return true
}

func subWord(t uint32) uint32 {
	return uint32(sbox[byte(t)]) | uint32(sbox[byte(t>>8)])<<8 | uint32(sbox[byte(t>>16)])<<16 | uint32(sbox[t>>24])<<24
}

// Describe gibt eine kurze Zusammenfassung.
func (k Key) Describe() string {
	return fmt.Sprintf("AES-%d @ %d (0x%X): %s", k.Bits, k.Offset, k.Offset, k.Hex)
}

// ExpandForTest macht den Schlüsselplan für Tests zugänglich.
func ExpandForTest(key []byte) []byte { return expand(key) }
