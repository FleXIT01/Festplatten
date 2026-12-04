package crypt

import (
	"encoding/binary"
	"errors"
	"hash"
	"math/bits"
)

// BLAKE2s-256 (RFC 7693) ohne Schlüssel, Blockgröße 64 Byte – VeraCrypts „BLAKE2s-256“.

var blake2sIV = [8]uint32{0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A,
	0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19}

var blake2sSigma = [10][16]byte{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	{14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3},
	{11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4},
	{7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8},
	{9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13},
	{2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9},
	{12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11},
	{13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10},
	{6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5},
	{10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0},
}

type blake2s struct {
	h   [8]uint32
	t   uint64
	buf []byte
}

// NewBlake2s256 liefert BLAKE2s mit 32 Byte Ausgabe.
func NewBlake2s256() hash.Hash {
	b := &blake2s{}
	b.Reset()
	return b
}

// MarshalBinary/UnmarshalBinary sichern den Zwischenstand (für schnelles HMAC/PBKDF2).
func (b *blake2s) MarshalBinary() ([]byte, error) {
	out := make([]byte, 0, 40+len(b.buf))
	for _, v := range b.h {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	out = binary.LittleEndian.AppendUint64(out, b.t)
	return append(out, b.buf...), nil
}

func (b *blake2s) UnmarshalBinary(in []byte) error {
	if len(in) < 40 || len(in) > 40+64 {
		return errors.New("blake2s: ungültiger Zustand")
	}
	for i := range b.h {
		b.h[i] = binary.LittleEndian.Uint32(in[4*i:])
	}
	b.t = binary.LittleEndian.Uint64(in[32:])
	b.buf = append(b.buf[:0], in[40:]...)
	return nil
}

func (b *blake2s) Size() int      { return 32 }
func (b *blake2s) BlockSize() int { return 64 }

func (b *blake2s) Reset() {
	b.h = blake2sIV
	b.h[0] ^= 0x01010000 ^ 32 // Ausgabelänge 32, kein Schlüssel, Fan-out/Tiefe 1
	b.t = 0
	b.buf = b.buf[:0]
}

func (b *blake2s) compress(blk []byte, last bool) {
	var m [16]uint32
	for i := range m {
		m[i] = binary.LittleEndian.Uint32(blk[4*i:])
	}
	var v [16]uint32
	copy(v[:8], b.h[:])
	copy(v[8:], blake2sIV[:])
	v[12] ^= uint32(b.t)
	v[13] ^= uint32(b.t >> 32)
	if last {
		v[14] = ^v[14]
	}
	g := func(a, bb, c, d int, x, y uint32) {
		v[a] += v[bb] + x
		v[d] = bits.RotateLeft32(v[d]^v[a], -16)
		v[c] += v[d]
		v[bb] = bits.RotateLeft32(v[bb]^v[c], -12)
		v[a] += v[bb] + y
		v[d] = bits.RotateLeft32(v[d]^v[a], -8)
		v[c] += v[d]
		v[bb] = bits.RotateLeft32(v[bb]^v[c], -7)
	}
	for r := 0; r < 10; r++ {
		s := &blake2sSigma[r]
		g(0, 4, 8, 12, m[s[0]], m[s[1]])
		g(1, 5, 9, 13, m[s[2]], m[s[3]])
		g(2, 6, 10, 14, m[s[4]], m[s[5]])
		g(3, 7, 11, 15, m[s[6]], m[s[7]])
		g(0, 5, 10, 15, m[s[8]], m[s[9]])
		g(1, 6, 11, 12, m[s[10]], m[s[11]])
		g(2, 7, 8, 13, m[s[12]], m[s[13]])
		g(3, 4, 9, 14, m[s[14]], m[s[15]])
	}
	for i := 0; i < 8; i++ {
		b.h[i] ^= v[i] ^ v[i+8]
	}
}

func (b *blake2s) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		// Der letzte Block wird erst in Sum verarbeitet (er bekommt das Abschlusskennzeichen).
		if len(b.buf) == 64 {
			b.t += 64
			b.compress(b.buf, false)
			b.buf = b.buf[:0]
		}
		t := 64 - len(b.buf)
		if t > len(p) {
			t = len(p)
		}
		b.buf = append(b.buf, p[:t]...)
		p = p[t:]
	}
	return n, nil
}

func (b *blake2s) Sum(in []byte) []byte {
	c := *b
	var blk [64]byte
	copy(blk[:], c.buf)
	c.t += uint64(len(c.buf))
	c.compress(blk[:], true)
	out := make([]byte, 32)
	for i := range c.h {
		binary.LittleEndian.PutUint32(out[4*i:], c.h[i])
	}
	return append(in, out...)
}
