package crypt

import (
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/bits"
)

// Camellia (RFC 3713), 128-Bit-Block. Unterstützt 128- und 256-Bit-Schlüssel (VeraCrypt
// verwendet 256 Bit). Aufbau und Konstanten wie in RFC 3713, Abschnitt 2.

var camelliaS1 [256]byte

func init() {
	b, _ := hex.DecodeString("70822cecb327c0e5e4855735ea0cae4123ef6b934519a521ed0e4f4e1d6592bd" +
		"86b8af8f7ceb1fce3e30dc5f5ec50b1aa6e139cad5475d3dd9015ad651566c4d" +
		"8b0d9a66fbccb02d74122b20f0b18499df4ccbc2347e76056db7a931d11704d7" +
		"14583a61de1b111c320f9c165318f222fe44cfb2c3b57a912408e8a860fc6950" +
		"aad0a07da1896297545b1e95e0ff64d210c40048a3f775db8a03e6da093fdd94" +
		"875c8302cd4a90337367f6f39d7fbfe2529bd826c837c63b81966f4b13be632e" +
		"e979a78c9f6ebc8e29f5f9b62ffdb4597898066ae74671bad425ab4288a28dfa" +
		"7207b955f8eeac0a36492a683c38f1a44028d37bbbc943c115e3adf477c7809e")
	copy(camelliaS1[:], b)
}

func camS1(x byte) byte { return camelliaS1[x] }
func camS2(x byte) byte { return bits.RotateLeft8(camelliaS1[x], 1) }
func camS3(x byte) byte { return bits.RotateLeft8(camelliaS1[x], -1) }
func camS4(x byte) byte { return camelliaS1[bits.RotateLeft8(x, 1)] }

func camF(in, k uint64) uint64 {
	x := in ^ k
	t1 := camS1(byte(x >> 56))
	t2 := camS2(byte(x >> 48))
	t3 := camS3(byte(x >> 40))
	t4 := camS4(byte(x >> 32))
	t5 := camS2(byte(x >> 24))
	t6 := camS3(byte(x >> 16))
	t7 := camS4(byte(x >> 8))
	t8 := camS1(byte(x))
	y1 := t1 ^ t3 ^ t4 ^ t6 ^ t7 ^ t8
	y2 := t1 ^ t2 ^ t4 ^ t5 ^ t7 ^ t8
	y3 := t1 ^ t2 ^ t3 ^ t5 ^ t6 ^ t8
	y4 := t2 ^ t3 ^ t4 ^ t5 ^ t6 ^ t7
	y5 := t1 ^ t2 ^ t6 ^ t7 ^ t8
	y6 := t2 ^ t3 ^ t5 ^ t7 ^ t8
	y7 := t3 ^ t4 ^ t5 ^ t6 ^ t8
	y8 := t1 ^ t4 ^ t5 ^ t6 ^ t7
	return uint64(y1)<<56 | uint64(y2)<<48 | uint64(y3)<<40 | uint64(y4)<<32 |
		uint64(y5)<<24 | uint64(y6)<<16 | uint64(y7)<<8 | uint64(y8)
}

func camFL(in, k uint64) uint64 {
	x1, x2 := uint32(in>>32), uint32(in)
	k1, k2 := uint32(k>>32), uint32(k)
	x2 ^= bits.RotateLeft32(x1&k1, 1)
	x1 ^= x2 | k2
	return uint64(x1)<<32 | uint64(x2)
}

func camFLInv(in, k uint64) uint64 {
	y1, y2 := uint32(in>>32), uint32(in)
	k1, k2 := uint32(k>>32), uint32(k)
	y1 ^= y2 | k2
	y2 ^= bits.RotateLeft32(y1&k1, 1)
	return uint64(y1)<<32 | uint64(y2)
}

// u128 ist eine 128-Bit-Zahl (hi, lo).
type u128 struct{ hi, lo uint64 }

func (a u128) rol(n uint) u128 {
	n %= 128
	if n >= 64 {
		a = u128{a.lo, a.hi}
		n -= 64
	}
	if n == 0 {
		return a
	}
	return u128{a.hi<<n | a.lo>>(64-n), a.lo<<n | a.hi>>(64-n)}
}

var camSigma = [6]uint64{0xA09E667F3BCC908B, 0xB67AE8584CAA73B2, 0xC6EF372FE94F82BE,
	0x54FF53A5F1D36F1C, 0x10E527FADE682D1D, 0xB05688C2B3E6C1FD}

type camelliaCipher struct {
	long bool      // 192/256-Bit-Schlüssel: 24 Runden
	kw   [4]uint64 // Weißschlüssel
	k    [24]uint64
	ke   [6]uint64
}

// NewCamellia erzeugt eine Camellia-Blockchiffre (Schlüssel 16, 24 oder 32 Byte).
func NewCamellia(key []byte) (cipher.Block, error) {
	var kl, kr u128
	switch len(key) {
	case 16:
		kl = u128{binary.BigEndian.Uint64(key), binary.BigEndian.Uint64(key[8:])}
	case 24:
		kl = u128{binary.BigEndian.Uint64(key), binary.BigEndian.Uint64(key[8:])}
		h := binary.BigEndian.Uint64(key[16:])
		kr = u128{h, ^h}
	case 32:
		kl = u128{binary.BigEndian.Uint64(key), binary.BigEndian.Uint64(key[8:])}
		kr = u128{binary.BigEndian.Uint64(key[16:]), binary.BigEndian.Uint64(key[24:])}
	default:
		return nil, errors.New("Camellia: Schlüssel muss 16, 24 oder 32 Byte lang sein")
	}
	d1, d2 := kl.hi^kr.hi, kl.lo^kr.lo
	d2 ^= camF(d1, camSigma[0])
	d1 ^= camF(d2, camSigma[1])
	d1 ^= kl.hi
	d2 ^= kl.lo
	d2 ^= camF(d1, camSigma[2])
	d1 ^= camF(d2, camSigma[3])
	ka := u128{d1, d2}
	c := &camelliaCipher{long: len(key) > 16}
	if !c.long {
		c.kw[0], c.kw[1] = kl.hi, kl.lo
		set := func(dst []uint64, v u128) { dst[0], dst[1] = v.hi, v.lo }
		set(c.k[0:], ka)
		set(c.k[2:], kl.rol(15))
		set(c.k[4:], ka.rol(15))
		set(c.ke[0:], ka.rol(30))
		set(c.k[6:], kl.rol(45))
		c.k[8] = ka.rol(45).hi
		c.k[9] = kl.rol(60).lo
		set(c.k[10:], ka.rol(60))
		set(c.ke[2:], kl.rol(77))
		set(c.k[12:], kl.rol(94))
		set(c.k[14:], ka.rol(94))
		set(c.k[16:], kl.rol(111))
		set(c.kw[2:], ka.rol(111))
		return c, nil
	}
	d1, d2 = ka.hi^kr.hi, ka.lo^kr.lo
	d2 ^= camF(d1, camSigma[4])
	d1 ^= camF(d2, camSigma[5])
	kb := u128{d1, d2}
	set := func(dst []uint64, v u128) { dst[0], dst[1] = v.hi, v.lo }
	set(c.kw[0:], kl)
	set(c.k[0:], kb)
	set(c.k[2:], kr.rol(15))
	set(c.k[4:], ka.rol(15))
	set(c.ke[0:], kr.rol(30))
	set(c.k[6:], kb.rol(30))
	set(c.k[8:], kl.rol(45))
	set(c.k[10:], ka.rol(45))
	set(c.ke[2:], kl.rol(60))
	set(c.k[12:], kr.rol(60))
	set(c.k[14:], kb.rol(60))
	set(c.k[16:], kl.rol(77))
	set(c.ke[4:], ka.rol(77))
	set(c.k[18:], kr.rol(94))
	set(c.k[20:], ka.rol(94))
	set(c.k[22:], kl.rol(111))
	set(c.kw[2:], kb.rol(111))
	return c, nil
}

func (c *camelliaCipher) BlockSize() int { return 16 }

func (c *camelliaCipher) Encrypt(dst, src []byte) {
	d1 := binary.BigEndian.Uint64(src) ^ c.kw[0]
	d2 := binary.BigEndian.Uint64(src[8:]) ^ c.kw[1]
	n := 18
	if c.long {
		n = 24
	}
	for r := 0; r < n; r += 2 {
		if r > 0 && r%6 == 0 {
			i := r/6 - 1
			d1 = camFL(d1, c.ke[2*i])
			d2 = camFLInv(d2, c.ke[2*i+1])
		}
		d2 ^= camF(d1, c.k[r])
		d1 ^= camF(d2, c.k[r+1])
	}
	d2 ^= c.kw[2]
	d1 ^= c.kw[3]
	binary.BigEndian.PutUint64(dst, d2)
	binary.BigEndian.PutUint64(dst[8:], d1)
}

func (c *camelliaCipher) Decrypt(dst, src []byte) {
	d1 := binary.BigEndian.Uint64(src) ^ c.kw[2]
	d2 := binary.BigEndian.Uint64(src[8:]) ^ c.kw[3]
	n := 18
	if c.long {
		n = 24
	}
	for r := n - 1; r > 0; r -= 2 {
		if r < n-1 && (r+1)%6 == 0 {
			i := (r+1)/6 - 1
			d1 = camFL(d1, c.ke[2*i+1])
			d2 = camFLInv(d2, c.ke[2*i])
		}
		d2 ^= camF(d1, c.k[r])
		d1 ^= camF(d2, c.k[r-1])
	}
	d2 ^= c.kw[0]
	d1 ^= c.kw[1]
	binary.BigEndian.PutUint64(dst, d2)
	binary.BigEndian.PutUint64(dst[8:], d1)
}
