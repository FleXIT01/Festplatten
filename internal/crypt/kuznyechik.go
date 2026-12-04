package crypt

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"sync"
)

// Kuznyechik (GOST R 34.12-2015, RFC 7801), 128-Bit-Block, 256-Bit-Schlüssel. Bytes in der
// Schreibweise des Standards (erstes Byte = höchstwertiges), so wie VeraCrypt sie ablegt.
// Die Verknüpfung L∘S wird einmalig in Tabellen vorberechnet (je Byteposition 256 Einträge).

var kuzPi = [256]byte{
	252, 238, 221, 17, 207, 110, 49, 22, 251, 196, 250, 218, 35, 197, 4, 77, 233, 119, 240, 219, 147, 46, 153, 186, 23, 54, 241, 187, 20, 205, 95, 193,
	249, 24, 101, 90, 226, 92, 239, 33, 129, 28, 60, 66, 139, 1, 142, 79, 5, 132, 2, 174, 227, 106, 143, 160, 6, 11, 237, 152, 127, 212, 211, 31,
	235, 52, 44, 81, 234, 200, 72, 171, 242, 42, 104, 162, 253, 58, 206, 204, 181, 112, 14, 86, 8, 12, 118, 18, 191, 114, 19, 71, 156, 183, 93, 135,
	21, 161, 150, 41, 16, 123, 154, 199, 243, 145, 120, 111, 157, 158, 178, 177, 50, 117, 25, 61, 255, 53, 138, 126, 109, 84, 198, 128, 195, 189, 13, 87,
	223, 245, 36, 169, 62, 168, 67, 201, 215, 121, 214, 246, 124, 34, 185, 3, 224, 15, 236, 222, 122, 148, 176, 188, 220, 232, 40, 80, 78, 51, 10, 74,
	167, 151, 96, 115, 30, 0, 98, 68, 26, 184, 56, 130, 100, 159, 38, 65, 173, 69, 70, 146, 39, 94, 85, 47, 140, 163, 165, 125, 105, 213, 149, 59,
	7, 88, 179, 64, 134, 172, 29, 247, 48, 55, 107, 228, 136, 217, 231, 137, 225, 27, 131, 73, 76, 63, 248, 254, 141, 83, 170, 144, 202, 216, 133, 97,
	32, 113, 103, 164, 45, 43, 9, 91, 203, 155, 37, 208, 190, 229, 108, 82, 89, 166, 116, 210, 230, 244, 180, 192, 209, 102, 175, 194, 57, 75, 99, 182,
}

var (
	kuzOnce sync.Once
	kuzInv  [256]byte
	kuzLS   [16][256][2]uint64 // L(S(Byte b an Position i))
	kuzIL   [16][256][2]uint64 // L⁻¹(Byte b an Position i)
	kuzC    [32][16]byte
)

var kuzLCoef = [16]byte{148, 32, 133, 16, 194, 192, 1, 251, 1, 192, 194, 16, 133, 32, 148, 1}

func kuzR(a *[16]byte) {
	var x byte
	for i := 0; i < 16; i++ {
		x ^= gfMul(a[i], kuzLCoef[i], 0x1C3)
	}
	copy(a[1:], a[:15])
	a[0] = x
}

func kuzIR(a *[16]byte) {
	x := a[0]
	copy(a[:15], a[1:])
	a[15] = x
	var y byte
	for i := 0; i < 16; i++ {
		y ^= gfMul(a[i], kuzLCoef[i], 0x1C3)
	}
	a[15] = y
}

func kuzL(a *[16]byte) {
	for i := 0; i < 16; i++ {
		kuzR(a)
	}
}

func kuzILin(a *[16]byte) {
	for i := 0; i < 16; i++ {
		kuzIR(a)
	}
}

func kuzTables() {
	for i, v := range kuzPi {
		kuzInv[v] = byte(i)
	}
	for pos := 0; pos < 16; pos++ {
		for b := 0; b < 256; b++ {
			var a [16]byte
			a[pos] = kuzPi[b]
			kuzL(&a)
			kuzLS[pos][b] = [2]uint64{binary.LittleEndian.Uint64(a[:]), binary.LittleEndian.Uint64(a[8:])}
			a = [16]byte{}
			a[pos] = byte(b)
			kuzILin(&a)
			kuzIL[pos][b] = [2]uint64{binary.LittleEndian.Uint64(a[:]), binary.LittleEndian.Uint64(a[8:])}
		}
	}
	for i := 0; i < 32; i++ {
		var a [16]byte
		a[15] = byte(i + 1)
		kuzL(&a)
		kuzC[i] = a
	}
}

// kuzLSX berechnet L(S(x)) über die Tabellen.
func kuzLSX(x0, x1 uint64) (uint64, uint64) {
	var y0, y1 uint64
	for i := 0; i < 8; i++ {
		t := &kuzLS[i][byte(x0>>(8*i))]
		y0 ^= t[0]
		y1 ^= t[1]
		t = &kuzLS[8+i][byte(x1>>(8*i))]
		y0 ^= t[0]
		y1 ^= t[1]
	}
	return y0, y1
}

// kuzSInvLInv berechnet S⁻¹(L⁻¹(x)).
func kuzSInvLInv(x0, x1 uint64) (uint64, uint64) {
	var y0, y1 uint64
	for i := 0; i < 8; i++ {
		t := &kuzIL[i][byte(x0>>(8*i))]
		y0 ^= t[0]
		y1 ^= t[1]
		t = &kuzIL[8+i][byte(x1>>(8*i))]
		y0 ^= t[0]
		y1 ^= t[1]
	}
	var z0, z1 uint64
	for i := 0; i < 8; i++ {
		z0 |= uint64(kuzInv[byte(y0>>(8*i))]) << (8 * i)
		z1 |= uint64(kuzInv[byte(y1>>(8*i))]) << (8 * i)
	}
	return z0, z1
}

type kuznyechikCipher struct{ k [10][2]uint64 }

// NewKuznyechik erzeugt eine Kuznyechik-Blockchiffre (Schlüssel 32 Byte).
func NewKuznyechik(key []byte) (cipher.Block, error) {
	if len(key) != 32 {
		return nil, errors.New("Kuznyechik: Schlüssel muss 32 Byte lang sein")
	}
	kuzOnce.Do(kuzTables)
	c := &kuznyechikCipher{}
	le := func(b []byte) [2]uint64 {
		return [2]uint64{binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:])}
	}
	a1, a0 := le(key[:16]), le(key[16:])
	c.k[0], c.k[1] = a1, a0
	for i := 0; i < 4; i++ {
		for j := 0; j < 8; j++ {
			cc := le(kuzC[8*i+j][:])
			y0, y1 := kuzLSX(a1[0]^cc[0], a1[1]^cc[1])
			a1, a0 = [2]uint64{y0 ^ a0[0], y1 ^ a0[1]}, a1
		}
		c.k[2+2*i], c.k[3+2*i] = a1, a0
	}
	return c, nil
}

func (c *kuznyechikCipher) BlockSize() int { return 16 }

func (c *kuznyechikCipher) Encrypt(dst, src []byte) {
	x0 := binary.LittleEndian.Uint64(src)
	x1 := binary.LittleEndian.Uint64(src[8:])
	for i := 0; i < 9; i++ {
		x0, x1 = kuzLSX(x0^c.k[i][0], x1^c.k[i][1])
	}
	binary.LittleEndian.PutUint64(dst, x0^c.k[9][0])
	binary.LittleEndian.PutUint64(dst[8:], x1^c.k[9][1])
}

func (c *kuznyechikCipher) Decrypt(dst, src []byte) {
	x0 := binary.LittleEndian.Uint64(src)
	x1 := binary.LittleEndian.Uint64(src[8:])
	for i := 9; i > 0; i-- {
		x0, x1 = kuzSInvLInv(x0^c.k[i][0], x1^c.k[i][1])
	}
	binary.LittleEndian.PutUint64(dst, x0^c.k[0][0])
	binary.LittleEndian.PutUint64(dst[8:], x1^c.k[0][1])
}
