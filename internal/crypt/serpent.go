package crypt

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"math/bits"
)

// Serpent (Anderson, Biham, Knudsen), 128-Bit-Block, Schlüssel 128/192/256 Bit, in der
// „bitslice“-Darstellung der Spezifikation: Die vier 32-Bit-Wörter eines Blocks werden
// spaltenweise durch die 4-Bit-S-Boxen geschickt. Die S-Boxen werden nicht als
// handoptimierte Formeln, sondern aus ihrer algebraischen Normalform (aus der Tabelle
// berechnet) ausgewertet – so stammt alles nachprüfbar aus den Tabellen der Spezifikation.
// Byte-Reihenfolge wie bei VeraCrypt/libgcrypt (Wörter Little-Endian).

var serpentS = [8][16]byte{
	{3, 8, 15, 1, 10, 6, 5, 11, 14, 13, 4, 2, 7, 0, 9, 12},
	{15, 12, 2, 7, 9, 0, 5, 10, 1, 11, 14, 8, 6, 13, 3, 4},
	{8, 6, 7, 9, 3, 12, 10, 15, 13, 1, 14, 4, 0, 11, 5, 2},
	{0, 15, 11, 8, 12, 9, 6, 3, 13, 1, 2, 4, 10, 7, 5, 14},
	{1, 15, 8, 3, 12, 0, 11, 6, 2, 5, 4, 10, 9, 14, 7, 13},
	{15, 5, 2, 11, 4, 10, 9, 12, 0, 3, 14, 8, 13, 6, 7, 1},
	{7, 2, 12, 5, 8, 4, 6, 11, 14, 9, 1, 15, 13, 3, 10, 0},
	{1, 13, 15, 0, 14, 8, 2, 11, 7, 4, 12, 10, 9, 3, 5, 6},
}

// anf: je Ausgabebit eine Maske über die 16 Monome x^m (m = Teilmenge der Eingabebits).
type anf [4]uint16

var serpentANF, serpentInvANF [8]anf

func init() {
	for i, s := range serpentS {
		var inv [16]byte
		for x, y := range s {
			inv[y] = byte(x)
		}
		serpentANF[i] = toANF(s)
		serpentInvANF[i] = toANF(inv)
	}
}

// toANF berechnet die algebraische Normalform (Möbius-Transformation) jeder Ausgabebit-Funktion.
func toANF(s [16]byte) anf {
	var a anf
	for b := 0; b < 4; b++ {
		var f [16]byte
		for x := 0; x < 16; x++ {
			f[x] = s[x] >> b & 1
		}
		for i := 0; i < 4; i++ {
			for x := 0; x < 16; x++ {
				if x>>i&1 == 1 {
					f[x] ^= f[x^1<<i]
				}
			}
		}
		for m := 0; m < 16; m++ {
			if f[m] == 1 {
				a[b] |= 1 << m
			}
		}
	}
	return a
}

func applyANF(a *anf, x0, x1, x2, x3 uint32) (uint32, uint32, uint32, uint32) {
	var m [16]uint32
	m[0] = 0xffffffff
	m[1], m[2], m[4], m[8] = x0, x1, x2, x3
	m[3] = x0 & x1
	m[5], m[6], m[7] = x0&x2, x1&x2, m[3]&x2
	for i := 9; i < 16; i++ {
		m[i] = m[i-8] & x3
	}
	var y [4]uint32
	for b := 0; b < 4; b++ {
		var v uint32
		for mask := a[b]; mask != 0; mask &= mask - 1 {
			v ^= m[bits.TrailingZeros16(mask)]
		}
		y[b] = v
	}
	return y[0], y[1], y[2], y[3]
}

type serpentCipher struct{ k [33][4]uint32 }

// NewSerpent erzeugt eine Serpent-Blockchiffre (Schlüssel 16, 24 oder 32 Byte).
func NewSerpent(key []byte) (cipher.Block, error) {
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, errors.New("Serpent: Schlüssel muss 16, 24 oder 32 Byte lang sein")
	}
	var kb [32]byte
	copy(kb[:], key)
	if len(key) < 32 {
		kb[len(key)] = 1 // kürzere Schlüssel: eine 1 anhängen, Rest Nullen
	}
	var w [140]uint32
	for i := 0; i < 8; i++ {
		w[i] = binary.LittleEndian.Uint32(kb[4*i:])
	}
	for i := 0; i < 132; i++ {
		w[i+8] = bits.RotateLeft32(w[i]^w[i+3]^w[i+5]^w[i+7]^0x9e3779b9^uint32(i), 11)
	}
	c := &serpentCipher{}
	for i := 0; i < 33; i++ {
		p := w[8+4*i:]
		c.k[i][0], c.k[i][1], c.k[i][2], c.k[i][3] = applyANF(&serpentANF[(3-i)&7], p[0], p[1], p[2], p[3])
	}
	return c, nil
}

func (c *serpentCipher) BlockSize() int { return 16 }

func (c *serpentCipher) Encrypt(dst, src []byte) {
	x0 := binary.LittleEndian.Uint32(src[0:])
	x1 := binary.LittleEndian.Uint32(src[4:])
	x2 := binary.LittleEndian.Uint32(src[8:])
	x3 := binary.LittleEndian.Uint32(src[12:])
	for r := 0; r < 32; r++ {
		k := &c.k[r]
		x0, x1, x2, x3 = applyANF(&serpentANF[r&7], x0^k[0], x1^k[1], x2^k[2], x3^k[3])
		if r == 31 {
			k = &c.k[32]
			x0, x1, x2, x3 = x0^k[0], x1^k[1], x2^k[2], x3^k[3]
			break
		}
		x0 = bits.RotateLeft32(x0, 13)
		x2 = bits.RotateLeft32(x2, 3)
		x1 ^= x0 ^ x2
		x3 ^= x2 ^ x0<<3
		x1 = bits.RotateLeft32(x1, 1)
		x3 = bits.RotateLeft32(x3, 7)
		x0 ^= x1 ^ x3
		x2 ^= x3 ^ x1<<7
		x0 = bits.RotateLeft32(x0, 5)
		x2 = bits.RotateLeft32(x2, 22)
	}
	binary.LittleEndian.PutUint32(dst[0:], x0)
	binary.LittleEndian.PutUint32(dst[4:], x1)
	binary.LittleEndian.PutUint32(dst[8:], x2)
	binary.LittleEndian.PutUint32(dst[12:], x3)
}

func (c *serpentCipher) Decrypt(dst, src []byte) {
	k := &c.k[32]
	x0 := binary.LittleEndian.Uint32(src[0:]) ^ k[0]
	x1 := binary.LittleEndian.Uint32(src[4:]) ^ k[1]
	x2 := binary.LittleEndian.Uint32(src[8:]) ^ k[2]
	x3 := binary.LittleEndian.Uint32(src[12:]) ^ k[3]
	for r := 31; r >= 0; r-- {
		if r != 31 {
			x2 = bits.RotateLeft32(x2, -22)
			x0 = bits.RotateLeft32(x0, -5)
			x2 ^= x3 ^ x1<<7
			x0 ^= x1 ^ x3
			x3 = bits.RotateLeft32(x3, -7)
			x1 = bits.RotateLeft32(x1, -1)
			x3 ^= x2 ^ x0<<3
			x1 ^= x0 ^ x2
			x2 = bits.RotateLeft32(x2, -3)
			x0 = bits.RotateLeft32(x0, -13)
		}
		x0, x1, x2, x3 = applyANF(&serpentInvANF[r&7], x0, x1, x2, x3)
		k = &c.k[r]
		x0, x1, x2, x3 = x0^k[0], x1^k[1], x2^k[2], x3^k[3]
	}
	binary.LittleEndian.PutUint32(dst[0:], x0)
	binary.LittleEndian.PutUint32(dst[4:], x1)
	binary.LittleEndian.PutUint32(dst[8:], x2)
	binary.LittleEndian.PutUint32(dst[12:], x3)
}
