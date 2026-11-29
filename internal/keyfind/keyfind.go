// Package keyfind sucht in Speicherabbildern (RAM-Dump, hiberfil.sys) nach AES-Schlüsseln. Es nutzt
// das Verfahren von aeskeyfind: Ein echter AES-Schlüssel steht im Speicher zusammen mit seinem
// expandierten Rundenschlüssel. Für jede Position wird der Schlüssel expandiert und mit den folgenden
// Bytes verglichen – stimmt die Expansion, ist es mit hoher Wahrscheinlichkeit ein echter Schlüssel.
package keyfind

import (
	"encoding/hex"
	"fmt"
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

// Find durchsucht buf (Basis-Offset base für die Meldung) nach AES-128/256-Schlüsselplänen.
// tol: erlaubte abweichende Bytes im Rundenschlüssel (0 = exakt; für leicht zerfallene RAM-Dumps höher).
func Find(buf []byte, base int64, tol int, want256, want128 bool) []Key {
	var out []Key
	check := func(keyLen int) {
		sched := 16 * ((10) + 1)
		if keyLen == 32 {
			sched = 16 * (14 + 1)
		}
		for off := 0; off+sched <= len(buf); off += 4 {
			key := buf[off : off+keyLen]
			exp := expand(key)
			bad := 0
			ok := true
			// vergleiche ab dem zweiten Rundenschlüssel (die ersten keyLen Bytes sind der Schlüssel selbst)
			for i := keyLen; i < len(exp); i++ {
				if exp[i] != buf[off+i] {
					bad++
					if bad > tol {
						ok = false
						break
					}
				}
			}
			if ok {
				out = append(out, Key{Offset: base + int64(off), Bits: keyLen * 8, Hex: hex.EncodeToString(key)})
			}
		}
	}
	if want256 {
		check(32)
	}
	if want128 {
		check(16)
	}
	return out
}

// Describe gibt eine kurze Zusammenfassung.
func (k Key) Describe() string {
	return fmt.Sprintf("AES-%d @ %d (0x%X): %s", k.Bits, k.Offset, k.Offset, k.Hex)
}

// ExpandForTest macht den Schlüsselplan für Tests zugänglich.
func ExpandForTest(key []byte) []byte { return expand(key) }
