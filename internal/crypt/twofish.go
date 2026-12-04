package crypt

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"math/bits"
)

// Twofish (Schneier u. a.), 128-Bit-Block, Schlüssel 128/192/256 Bit. Die Permutationen
// q0/q1 werden aus den 4-Bit-Tabellen der Spezifikation berechnet; die schlüsselabhängigen
// S-Boxen samt MDS-Multiplikation werden beim Anlegen vorberechnet.

var twofishT = [2][4][16]byte{
	{ // q0
		{0x8, 0x1, 0x7, 0xD, 0x6, 0xF, 0x3, 0x2, 0x0, 0xB, 0x5, 0x9, 0xE, 0xC, 0xA, 0x4},
		{0xE, 0xC, 0xB, 0x8, 0x1, 0x2, 0x3, 0x5, 0xF, 0x4, 0xA, 0x6, 0x7, 0x0, 0x9, 0xD},
		{0xB, 0xA, 0x5, 0xE, 0x6, 0xD, 0x9, 0x0, 0xC, 0x8, 0xF, 0x3, 0x2, 0x4, 0x7, 0x1},
		{0xD, 0x7, 0xF, 0x4, 0x1, 0x2, 0x6, 0xE, 0x9, 0xB, 0x3, 0x0, 0x8, 0x5, 0xC, 0xA},
	},
	{ // q1
		{0x2, 0x8, 0xB, 0xD, 0xF, 0x7, 0x6, 0xE, 0x3, 0x1, 0x9, 0x4, 0x0, 0xA, 0xC, 0x5},
		{0x1, 0xE, 0x2, 0xB, 0x4, 0xC, 0x3, 0x7, 0x6, 0xD, 0xA, 0x5, 0xF, 0x9, 0x0, 0x8},
		{0x4, 0xC, 0x7, 0x5, 0x1, 0x6, 0x9, 0xA, 0x0, 0xE, 0xD, 0x8, 0x2, 0xB, 0x3, 0xF},
		{0xB, 0x9, 0x5, 0x1, 0xC, 0x3, 0xD, 0xE, 0x6, 0x4, 0x7, 0xF, 0x2, 0x0, 0x8, 0xA},
	},
}

var twofishQ [2][256]byte

func init() {
	ror4 := func(x byte) byte { return (x>>1 | x<<3) & 15 }
	for q := 0; q < 2; q++ {
		t := &twofishT[q]
		for x := 0; x < 256; x++ {
			a0, b0 := byte(x>>4), byte(x&15)
			a1, b1 := a0^b0, (a0^ror4(b0)^(a0<<3))&15
			a2, b2 := t[0][a1], t[1][b1]
			a3, b3 := a2^b2, (a2^ror4(b2)^(a2<<3))&15
			a4, b4 := t[2][a3], t[3][b3]
			twofishQ[q][x] = b4<<4 | a4
		}
	}
}

// gfMul multipliziert in GF(2^8) mit dem Reduktionspolynom poly.
func gfMul(a, b byte, poly uint32) byte {
	var r uint32
	x, y := uint32(a), uint32(b)
	for y != 0 {
		if y&1 == 1 {
			r ^= x
		}
		x <<= 1
		if x&0x100 != 0 {
			x ^= poly
		}
		y >>= 1
	}
	return byte(r)
}

// twofishMDSCol: Spalte col der MDS-Matrix mal b (Polynom x^8+x^6+x^5+x^3+1).
func twofishMDSCol(b byte, col int) uint32 {
	m1, m5b, mef := uint32(b), uint32(gfMul(b, 0x5B, 0x169)), uint32(gfMul(b, 0xEF, 0x169))
	switch col {
	case 0:
		return m1 | m5b<<8 | mef<<16 | mef<<24
	case 1:
		return mef | mef<<8 | m5b<<16 | m1<<24
	case 2:
		return m5b | mef<<8 | m1<<16 | mef<<24
	}
	return m5b | m1<<8 | mef<<16 | m5b<<24
}

var twofishRS = [4][8]byte{
	{0x01, 0xA4, 0x55, 0x87, 0x5A, 0x58, 0xDB, 0x9E},
	{0xA4, 0x56, 0x82, 0xF3, 0x1E, 0xC6, 0x68, 0xE5},
	{0x02, 0xA1, 0xFC, 0xC1, 0x47, 0xAE, 0x3D, 0x19},
	{0xA4, 0x55, 0x87, 0x5A, 0x58, 0xDB, 0x9E, 0x03},
}

// twofishH ist die Funktion h der Spezifikation: y = Byte von x, L = Liste von k Wörtern
// (L[0] innen zuletzt angewendet). Liefert die 4 Bytes vor der MDS-Multiplikation.
func twofishH(y [4]byte, l [][4]byte) [4]byte {
	q0, q1 := &twofishQ[0], &twofishQ[1]
	k := len(l)
	if k == 4 {
		y = [4]byte{q1[y[0]] ^ l[3][0], q0[y[1]] ^ l[3][1], q0[y[2]] ^ l[3][2], q1[y[3]] ^ l[3][3]}
	}
	if k >= 3 {
		y = [4]byte{q1[y[0]] ^ l[2][0], q1[y[1]] ^ l[2][1], q0[y[2]] ^ l[2][2], q0[y[3]] ^ l[2][3]}
	}
	return [4]byte{
		q1[q0[q0[y[0]]^l[1][0]]^l[0][0]],
		q0[q0[q1[y[1]]^l[1][1]]^l[0][1]],
		q1[q1[q0[y[2]]^l[1][2]]^l[0][2]],
		q0[q1[q1[y[3]]^l[1][3]]^l[0][3]],
	}
}

func twofishMDS(y [4]byte) uint32 {
	return twofishMDSCol(y[0], 0) ^ twofishMDSCol(y[1], 1) ^ twofishMDSCol(y[2], 2) ^ twofishMDSCol(y[3], 3)
}

type twofishCipher struct {
	k [40]uint32
	s [4][256]uint32 // schlüsselabhängige S-Box samt MDS-Spalte
}

// NewTwofish erzeugt eine Twofish-Blockchiffre (Schlüssel 16, 24 oder 32 Byte).
func NewTwofish(key []byte) (cipher.Block, error) {
	n := len(key)
	if n != 16 && n != 24 && n != 32 {
		return nil, errors.New("Twofish: Schlüssel muss 16, 24 oder 32 Byte lang sein")
	}
	k := n / 8
	me := make([][4]byte, k)
	mo := make([][4]byte, k)
	sv := make([][4]byte, k) // S_{k-1} … S_0
	for i := 0; i < k; i++ {
		copy(me[i][:], key[8*i:8*i+4])
		copy(mo[i][:], key[8*i+4:8*i+8])
		var s [4]byte
		for r := 0; r < 4; r++ {
			for j := 0; j < 8; j++ {
				s[r] ^= gfMul(key[8*i+j], twofishRS[r][j], 0x14D)
			}
		}
		sv[k-1-i] = s
	}
	c := &twofishCipher{}
	for i := 0; i < 20; i++ {
		e, o := byte(2*i), byte(2*i+1)
		a := twofishMDS(twofishH([4]byte{e, e, e, e}, me))
		b := bits.RotateLeft32(twofishMDS(twofishH([4]byte{o, o, o, o}, mo)), 8)
		c.k[2*i] = a + b
		c.k[2*i+1] = bits.RotateLeft32(a+2*b, 9)
	}
	for x := 0; x < 256; x++ {
		b := byte(x)
		y := twofishH([4]byte{b, b, b, b}, sv)
		for j := 0; j < 4; j++ {
			c.s[j][x] = twofishMDSCol(y[j], j)
		}
	}
	return c, nil
}

func (c *twofishCipher) BlockSize() int { return 16 }

func (c *twofishCipher) g0(x uint32) uint32 {
	return c.s[0][byte(x)] ^ c.s[1][byte(x>>8)] ^ c.s[2][byte(x>>16)] ^ c.s[3][byte(x>>24)]
}

// g1 ist g(ROL(x, 8)).
func (c *twofishCipher) g1(x uint32) uint32 {
	return c.s[0][byte(x>>24)] ^ c.s[1][byte(x)] ^ c.s[2][byte(x>>8)] ^ c.s[3][byte(x>>16)]
}

func (c *twofishCipher) Encrypt(dst, src []byte) {
	a := binary.LittleEndian.Uint32(src[0:]) ^ c.k[0]
	b := binary.LittleEndian.Uint32(src[4:]) ^ c.k[1]
	cc := binary.LittleEndian.Uint32(src[8:]) ^ c.k[2]
	d := binary.LittleEndian.Uint32(src[12:]) ^ c.k[3]
	for i := 0; i < 8; i++ {
		k := c.k[8+4*i : 12+4*i]
		t0, t1 := c.g0(a), c.g1(b)
		cc = bits.RotateLeft32(cc^(t0+t1+k[0]), -1)
		d = bits.RotateLeft32(d, 1) ^ (t0 + 2*t1 + k[1])
		t0, t1 = c.g0(cc), c.g1(d)
		a = bits.RotateLeft32(a^(t0+t1+k[2]), -1)
		b = bits.RotateLeft32(b, 1) ^ (t0 + 2*t1 + k[3])
	}
	binary.LittleEndian.PutUint32(dst[0:], cc^c.k[4])
	binary.LittleEndian.PutUint32(dst[4:], d^c.k[5])
	binary.LittleEndian.PutUint32(dst[8:], a^c.k[6])
	binary.LittleEndian.PutUint32(dst[12:], b^c.k[7])
}

func (c *twofishCipher) Decrypt(dst, src []byte) {
	cc := binary.LittleEndian.Uint32(src[0:]) ^ c.k[4]
	d := binary.LittleEndian.Uint32(src[4:]) ^ c.k[5]
	a := binary.LittleEndian.Uint32(src[8:]) ^ c.k[6]
	b := binary.LittleEndian.Uint32(src[12:]) ^ c.k[7]
	for i := 7; i >= 0; i-- {
		k := c.k[8+4*i : 12+4*i]
		t0, t1 := c.g0(cc), c.g1(d)
		a = bits.RotateLeft32(a, 1) ^ (t0 + t1 + k[2])
		b = bits.RotateLeft32(b^(t0+2*t1+k[3]), -1)
		t0, t1 = c.g0(a), c.g1(b)
		cc = bits.RotateLeft32(cc, 1) ^ (t0 + t1 + k[0])
		d = bits.RotateLeft32(d^(t0+2*t1+k[1]), -1)
	}
	binary.LittleEndian.PutUint32(dst[0:], a^c.k[0])
	binary.LittleEndian.PutUint32(dst[4:], b^c.k[1])
	binary.LittleEndian.PutUint32(dst[8:], cc^c.k[2])
	binary.LittleEndian.PutUint32(dst[12:], d^c.k[3])
}
