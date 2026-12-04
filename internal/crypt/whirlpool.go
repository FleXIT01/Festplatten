package crypt

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
)

// Whirlpool (ISO/IEC 10118-3, Barreto/Rijmen), 512-Bit-Ausgabe, Blockgröße 64 Byte.
// Umsetzung nach der Spezifikation: 8×8-Byte-Zustand, Runde = S-Box (γ), Spaltenrotation (π),
// Multiplikation mit der zirkulanten Matrix (1,1,4,1,8,5,2,9) über GF(2^8) mit x^8+x^4+x^3+x^2+1
// (θ) und Schlüsseladdition (σ); 10 Runden, Miyaguchi-Preneel-Verkettung.

var whirlS [256]byte

var whirlRC [10]uint64

// whirlT[k][x]: Zeile der Matrixmultiplikation für Byte S(x) in Spalte k, als 64-Bit-Wort (Big-Endian).
var whirlT [8][256]uint64

func init() {
	b, _ := hex.DecodeString(
		"1823c6e887b8014f36a6d2f5796f915260bc9b8ea30c7b351de0d7c22e4bfe57" +
			"157737e59ff04ada58c9290ab1a06b85bd5d10f4cb3e0567e427418ba77d95d8" +
			"fbee7c66dd17479eca2dbf07ad5a83336302aa71c81949d9f2e35b889a2632b0" +
			"e90fd580becd3448ff7a905f20681aaeb454932264f173124008c3ecdba18d3d" +
			"9700cf2b7682d61bb5af6a5045f330ef3f55a2ea65ba2fc0de1cfd4d9275068a" +
			"b2e60e1f62d4a896f9c525598472394c5e78388cd1a5e261b3219c1e43c7fc04" +
			"51996d0dfadf7e243babce118f4eb7eb3c8194f7b9132cd3e76ec40356447fa9" +
			"2abbc153dc0b9d6c3174f646ac8914e1163a690970b6d0edcc4298a4285cf886")
	copy(whirlS[:], b)
	for r := range whirlRC {
		whirlRC[r] = binary.BigEndian.Uint64(whirlS[8*r:])
	}
	c := [8]byte{1, 1, 4, 1, 8, 5, 2, 9}
	for x := 0; x < 256; x++ {
		var v uint64
		for j := 0; j < 8; j++ {
			v = v<<8 | uint64(gfMul(whirlS[x], c[j], 0x11D))
		}
		for k := 0; k < 8; k++ {
			whirlT[k][x] = v>>(8*uint(k)) | v<<(64-8*uint(k))
		}
	}
}

// whirlRound berechnet θ(π(γ(a))) nach b: Zeile i des Ergebnisses sammelt aus Zeile (i−k) mod 8
// das Byte der Spalte k (voll ausgeschrieben, da es die innerste Schleife ist).
func whirlRound(a, b *[8]uint64) {
	b[0] = whirlT[0][byte(a[0]>>56)] ^
		whirlT[1][byte(a[7]>>48)] ^
		whirlT[2][byte(a[6]>>40)] ^
		whirlT[3][byte(a[5]>>32)] ^
		whirlT[4][byte(a[4]>>24)] ^
		whirlT[5][byte(a[3]>>16)] ^
		whirlT[6][byte(a[2]>>8)] ^
		whirlT[7][byte(a[1]>>0)]
	b[1] = whirlT[0][byte(a[1]>>56)] ^
		whirlT[1][byte(a[0]>>48)] ^
		whirlT[2][byte(a[7]>>40)] ^
		whirlT[3][byte(a[6]>>32)] ^
		whirlT[4][byte(a[5]>>24)] ^
		whirlT[5][byte(a[4]>>16)] ^
		whirlT[6][byte(a[3]>>8)] ^
		whirlT[7][byte(a[2]>>0)]
	b[2] = whirlT[0][byte(a[2]>>56)] ^
		whirlT[1][byte(a[1]>>48)] ^
		whirlT[2][byte(a[0]>>40)] ^
		whirlT[3][byte(a[7]>>32)] ^
		whirlT[4][byte(a[6]>>24)] ^
		whirlT[5][byte(a[5]>>16)] ^
		whirlT[6][byte(a[4]>>8)] ^
		whirlT[7][byte(a[3]>>0)]
	b[3] = whirlT[0][byte(a[3]>>56)] ^
		whirlT[1][byte(a[2]>>48)] ^
		whirlT[2][byte(a[1]>>40)] ^
		whirlT[3][byte(a[0]>>32)] ^
		whirlT[4][byte(a[7]>>24)] ^
		whirlT[5][byte(a[6]>>16)] ^
		whirlT[6][byte(a[5]>>8)] ^
		whirlT[7][byte(a[4]>>0)]
	b[4] = whirlT[0][byte(a[4]>>56)] ^
		whirlT[1][byte(a[3]>>48)] ^
		whirlT[2][byte(a[2]>>40)] ^
		whirlT[3][byte(a[1]>>32)] ^
		whirlT[4][byte(a[0]>>24)] ^
		whirlT[5][byte(a[7]>>16)] ^
		whirlT[6][byte(a[6]>>8)] ^
		whirlT[7][byte(a[5]>>0)]
	b[5] = whirlT[0][byte(a[5]>>56)] ^
		whirlT[1][byte(a[4]>>48)] ^
		whirlT[2][byte(a[3]>>40)] ^
		whirlT[3][byte(a[2]>>32)] ^
		whirlT[4][byte(a[1]>>24)] ^
		whirlT[5][byte(a[0]>>16)] ^
		whirlT[6][byte(a[7]>>8)] ^
		whirlT[7][byte(a[6]>>0)]
	b[6] = whirlT[0][byte(a[6]>>56)] ^
		whirlT[1][byte(a[5]>>48)] ^
		whirlT[2][byte(a[4]>>40)] ^
		whirlT[3][byte(a[3]>>32)] ^
		whirlT[4][byte(a[2]>>24)] ^
		whirlT[5][byte(a[1]>>16)] ^
		whirlT[6][byte(a[0]>>8)] ^
		whirlT[7][byte(a[7]>>0)]
	b[7] = whirlT[0][byte(a[7]>>56)] ^
		whirlT[1][byte(a[6]>>48)] ^
		whirlT[2][byte(a[5]>>40)] ^
		whirlT[3][byte(a[4]>>32)] ^
		whirlT[4][byte(a[3]>>24)] ^
		whirlT[5][byte(a[2]>>16)] ^
		whirlT[6][byte(a[1]>>8)] ^
		whirlT[7][byte(a[0]>>0)]
}

func whirlBlock(h *[8]uint64, blk []byte) {
	var m, k, s [8]uint64
	for i := 0; i < 8; i++ {
		m[i] = binary.BigEndian.Uint64(blk[8*i:])
		k[i] = h[i]
		s[i] = m[i] ^ k[i]
	}
	var t [8]uint64
	for r := 0; r < 10; r++ {
		whirlRound(&k, &t)
		k = t
		// Rundenkonstante: erste Zeile = S-Box-Einträge 8r … 8r+7.
		k[0] ^= whirlRC[r]
		whirlRound(&s, &t)
		for i := 0; i < 8; i++ {
			s[i] = t[i] ^ k[i]
		}
	}
	for i := 0; i < 8; i++ {
		h[i] ^= s[i] ^ m[i]
	}
}

type whirlpool struct {
	h   [8]uint64
	buf []byte
	n   uint64 // verarbeitete Bytes
}

// NewWhirlpool liefert eine Whirlpool-Hashfunktion.
func NewWhirlpool() hash.Hash { return &whirlpool{} }

// MarshalBinary/UnmarshalBinary sichern den Zwischenstand; HMAC nutzt das, um die
// Schlüsselblöcke nicht bei jedem Durchlauf neu zu verarbeiten (wichtig für PBKDF2).
func (w *whirlpool) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, 8*9+len(w.buf))
	for _, v := range w.h {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	b = binary.BigEndian.AppendUint64(b, w.n)
	return append(b, w.buf...), nil
}

func (w *whirlpool) UnmarshalBinary(b []byte) error {
	if len(b) < 72 || len(b) >= 72+64 {
		return errors.New("whirlpool: ungültiger Zustand")
	}
	for i := range w.h {
		w.h[i] = binary.BigEndian.Uint64(b[8*i:])
	}
	w.n = binary.BigEndian.Uint64(b[64:])
	w.buf = append(w.buf[:0], b[72:]...)
	return nil
}

func (w *whirlpool) Size() int      { return 64 }
func (w *whirlpool) BlockSize() int { return 64 }
func (w *whirlpool) Reset()         { *w = whirlpool{} }

func (w *whirlpool) Write(p []byte) (int, error) {
	n := len(p)
	w.n += uint64(n)
	if len(w.buf) > 0 {
		t := 64 - len(w.buf)
		if t > len(p) {
			t = len(p)
		}
		w.buf = append(w.buf, p[:t]...)
		p = p[t:]
		if len(w.buf) == 64 {
			whirlBlock(&w.h, w.buf)
			w.buf = w.buf[:0]
		}
	}
	for len(p) >= 64 {
		whirlBlock(&w.h, p[:64])
		p = p[64:]
	}
	w.buf = append(w.buf, p...)
	return n, nil
}

func (w *whirlpool) Sum(in []byte) []byte {
	c := *w
	c.buf = append([]byte(nil), w.buf...)
	// Auffüllen: 1-Bit, Nullen bis 32 Byte vor Blockende, dann 256-Bit-Länge in Bits (Big-Endian).
	pad := []byte{0x80}
	for (len(c.buf)+len(pad))%64 != 32 {
		pad = append(pad, 0)
	}
	var l [32]byte
	binary.BigEndian.PutUint64(l[24:], c.n<<3)
	binary.BigEndian.PutUint64(l[16:], c.n>>61)
	n := c.n
	c.Write(pad)
	c.Write(l[:])
	c.n = n
	out := make([]byte, 64)
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint64(out[8*i:], c.h[i])
	}
	return append(in, out...)
}
