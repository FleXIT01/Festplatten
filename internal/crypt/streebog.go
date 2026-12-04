package crypt

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"sync"
)

// Streebog (GOST R 34.11-2012, RFC 6986), 512-Bit-Ausgabe, wie VeraCrypt sie verwendet.
// Zustand als 8 Wörter Little-Endian (Byte 0 der Nachricht = niederwertigstes Byte von Wort 0).
// LPS (S-Box π wie Kuznyechik, Transposition P, lineare Abbildung L mit den Konstanten A)
// wird beim ersten Gebrauch in Tabellen vorberechnet.

var streebogA = [64]uint64{
	0x8e20faa72ba0b470, 0x47107ddd9b505a38, 0xad08b0e0c3282d1c, 0xd8045870ef14980e,
	0x6c022c38f90a4c07, 0x3601161cf205268d, 0x1b8e0b0e798c13c8, 0x83478b07b2468764,
	0xa011d380818e8f40, 0x5086e740ce47c920, 0x2843fd2067adea10, 0x14aff010bdd87508,
	0xad97808d06cb404, 0x5e23c0468365a02, 0x8c711e02341b2d01, 0x46b60f011a83988e,
	0x90dab52a387ae76f, 0x486dd4151c3dfdb9, 0x24b86a840e90f0d2, 0x125c354207487869,
	0x92e94218d243cba, 0x8a174a9ec8121e5d, 0x4585254f64090fa0, 0xaccc9ca9328a8950,
	0x9d4df05d5f661451, 0xc0a878a0a1330aa6, 0x60543c50de970553, 0x302a1e286fc58ca7,
	0x18150f14b9ec46dd, 0xc84890ad27623e0, 0x642ca05693b9f70, 0x321658cba93c138,
	0x86275df09ce8aaa8, 0x439da0784e745554, 0xafc0503c273aa42a, 0xd960281e9d1d5215,
	0xe230140fc0802984, 0x71180a8960409a42, 0xb60c05ca30204d21, 0x5b068c651810a89e,
	0x456c34887a3805b9, 0xac361a443d1c8cd2, 0x561b0d22900e4669, 0x2b838811480723ba,
	0x9bcf4486248d9f5d, 0xc3e9224312c8c1a0, 0xeffa11af0964ee50, 0xf97d86d98a327728,
	0xe4fa2054a80b329c, 0x727d102a548b194e, 0x39b008152acb8227, 0x9258048415eb419d,
	0x492c024284fbaec0, 0xaa16012142f35760, 0x550b8e9e21f7a530, 0xa48b474f9ef5dc18,
	0x70a6a56e2440598e, 0x3853dc371220a247, 0x1ca76e95091051ad, 0xedd37c48a08a6d8,
	0x7e095624504536c, 0x8d70c431ac02a736, 0xc83862965601dd1b, 0x641c314b2b8ee083,
}

var (
	streebogOnce sync.Once
	streebogAx   [8][256]uint64
	streebogC    [12][8]uint64
)

func streebogTables() {
	for k := 0; k < 8; k++ {
		for x := 0; x < 256; x++ {
			w := uint64(kuzPi[x]) << (8 * uint(k))
			var r uint64
			for j := 0; j < 64; j++ {
				if w>>uint(j)&1 == 1 {
					r ^= streebogA[63-j]
				}
			}
			streebogAx[k][x] = r
		}
	}
	c, _ := hex.DecodeString(
		"0745a6f2596580dd234d74cc3674760515d360a4082a42a20169679291e07c4b" +
			"fcc485758db84e7116d0452e43766a2f1f7c65c0812fcbebe9daca1eda5b08b1" +
			"b79bb121700479e656cdcbd71ba2dd55caa70adbc261b55c5899d6126b17b59a" +
			"3101b5160f5ed561982b230a72eafef3d7b5700f469de34f1a2f9da98ab5a36f" +
			"b20aba0af5961e9931db7a8643f4b6c209db6260373ac9c1b19e3590e40fe2d3" +
			"7b7b29b11475eaf28b1f9c525f5ef10635843d6a28fc390ac72fce2bacdc74f5" +
			"2ed1e384bcbe0c22f137e893a1ea5334be0352933313b7d875d603ed822cd7a9" +
			"3f355e68ad1c729d7d3c5c337e858e48dde4715da0e148f9d26615e8b3df1fef" +
			"57fe6c7cfd581760f563eaa97ea2567a161a2723b700ffdfa3f53a254717cdbf" +
			"bdff0f80d7359e354a1086161f1c157f6323a96c0c413f9a994747adac6bea4b" +
			"6e7d64467a4068fa354f903672c571bfb6c6bec2661ff20ab4b79a1cb7a6facf" +
			"c68ef09ab49a7f186ca44251f9c4662dc039307a3bc3a46fd9d33a1daeae4fae" +
			"93d4143a4d568688f34a3ca24c45173504054a2883694706372c822dc5ab9209" +
			"c9937a19333e47d3c987bfe6c7c69e39540924bffe86ac51ecc5aaee160ec7f4" +
			"1ee702bfd40d7fa4d9a8515935c2ac362fc4a5d12b8dd16990069b92cb2b89f4" +
			"9ac4db4d3b44b4891ede369c71f8b74e41416e0c02aae703a7c9934d425b1f9b" +
			"db5a238351446172602a1fcb92dc380e549c07a69a8a2b7bb1ceb2db0b440a80" +
			"84090de0b755d93c244289251b3a7d3ade5f16ecd89a4c949b223116545a8f37" +
			"ed9c4598fbc7b474c3b63b15d1fa9836f452763b306c1e7a4b3369af0267e79f" +
			"0361331b8ae1ff1fdb788aff1ce74189f3f3e4b248e52a38526f0580a6debeab" +
			"1b2df381cda4ca6b5dd86fc04a59a2de986e477d1dcdbaefcab948eaef711d8a" +
			"79668414218001206107abebbb6bfad894fe5a63cdc60230fb89c8efd09ecd7b" +
			"20d71bf14a92bc48991bb2d9d517f4fa5228e188aaa41de786cc91189def805d" +
			"9b9f2130d41220f8771ddfbc323ca4cd7ab14904b08013d2ba3116f167e78e37")
	for i := 0; i < 12; i++ {
		for j := 0; j < 8; j++ {
			streebogC[i][j] = binary.LittleEndian.Uint64(c[64*i+8*j:])
		}
	}
}

// streebogLPS berechnet r = L(P(S(x))): Ausgabewort i sammelt Byte i aller Eingabewörter
// (voll ausgeschrieben, da es die innerste Schleife ist).
func streebogLPS(x, r *[8]uint64) {
	r[0] = streebogAx[0][byte(x[0]>>0)] ^
		streebogAx[1][byte(x[1]>>0)] ^
		streebogAx[2][byte(x[2]>>0)] ^
		streebogAx[3][byte(x[3]>>0)] ^
		streebogAx[4][byte(x[4]>>0)] ^
		streebogAx[5][byte(x[5]>>0)] ^
		streebogAx[6][byte(x[6]>>0)] ^
		streebogAx[7][byte(x[7]>>0)]
	r[1] = streebogAx[0][byte(x[0]>>8)] ^
		streebogAx[1][byte(x[1]>>8)] ^
		streebogAx[2][byte(x[2]>>8)] ^
		streebogAx[3][byte(x[3]>>8)] ^
		streebogAx[4][byte(x[4]>>8)] ^
		streebogAx[5][byte(x[5]>>8)] ^
		streebogAx[6][byte(x[6]>>8)] ^
		streebogAx[7][byte(x[7]>>8)]
	r[2] = streebogAx[0][byte(x[0]>>16)] ^
		streebogAx[1][byte(x[1]>>16)] ^
		streebogAx[2][byte(x[2]>>16)] ^
		streebogAx[3][byte(x[3]>>16)] ^
		streebogAx[4][byte(x[4]>>16)] ^
		streebogAx[5][byte(x[5]>>16)] ^
		streebogAx[6][byte(x[6]>>16)] ^
		streebogAx[7][byte(x[7]>>16)]
	r[3] = streebogAx[0][byte(x[0]>>24)] ^
		streebogAx[1][byte(x[1]>>24)] ^
		streebogAx[2][byte(x[2]>>24)] ^
		streebogAx[3][byte(x[3]>>24)] ^
		streebogAx[4][byte(x[4]>>24)] ^
		streebogAx[5][byte(x[5]>>24)] ^
		streebogAx[6][byte(x[6]>>24)] ^
		streebogAx[7][byte(x[7]>>24)]
	r[4] = streebogAx[0][byte(x[0]>>32)] ^
		streebogAx[1][byte(x[1]>>32)] ^
		streebogAx[2][byte(x[2]>>32)] ^
		streebogAx[3][byte(x[3]>>32)] ^
		streebogAx[4][byte(x[4]>>32)] ^
		streebogAx[5][byte(x[5]>>32)] ^
		streebogAx[6][byte(x[6]>>32)] ^
		streebogAx[7][byte(x[7]>>32)]
	r[5] = streebogAx[0][byte(x[0]>>40)] ^
		streebogAx[1][byte(x[1]>>40)] ^
		streebogAx[2][byte(x[2]>>40)] ^
		streebogAx[3][byte(x[3]>>40)] ^
		streebogAx[4][byte(x[4]>>40)] ^
		streebogAx[5][byte(x[5]>>40)] ^
		streebogAx[6][byte(x[6]>>40)] ^
		streebogAx[7][byte(x[7]>>40)]
	r[6] = streebogAx[0][byte(x[0]>>48)] ^
		streebogAx[1][byte(x[1]>>48)] ^
		streebogAx[2][byte(x[2]>>48)] ^
		streebogAx[3][byte(x[3]>>48)] ^
		streebogAx[4][byte(x[4]>>48)] ^
		streebogAx[5][byte(x[5]>>48)] ^
		streebogAx[6][byte(x[6]>>48)] ^
		streebogAx[7][byte(x[7]>>48)]
	r[7] = streebogAx[0][byte(x[0]>>56)] ^
		streebogAx[1][byte(x[1]>>56)] ^
		streebogAx[2][byte(x[2]>>56)] ^
		streebogAx[3][byte(x[3]>>56)] ^
		streebogAx[4][byte(x[4]>>56)] ^
		streebogAx[5][byte(x[5]>>56)] ^
		streebogAx[6][byte(x[6]>>56)] ^
		streebogAx[7][byte(x[7]>>56)]
}

// streebogG ist die Kompressionsfunktion g_N(h, m).
func streebogG(h, n, m *[8]uint64) {
	var k, s, t [8]uint64
	for i := range k {
		t[i] = h[i] ^ n[i]
	}
	streebogLPS(&t, &k)
	for r := 0; r < 12; r++ {
		for i := range t {
			t[i] = s[i] ^ k[i]
		}
		if r == 0 {
			for i := range t {
				t[i] = m[i] ^ k[i]
			}
		}
		streebogLPS(&t, &s)
		for i := range t {
			t[i] = k[i] ^ streebogC[r][i]
		}
		streebogLPS(&t, &k)
	}
	for i := range h {
		h[i] ^= s[i] ^ k[i] ^ m[i]
	}
}

// add512 addiert b zu a (512-Bit-Zahlen, Wort 0 niederwertig).
func add512(a, b *[8]uint64) {
	var carry uint64
	for i := 0; i < 8; i++ {
		s := a[i] + b[i]
		c1 := uint64(0)
		if s < a[i] {
			c1 = 1
		}
		s2 := s + carry
		if s2 < s {
			c1 = 1
		}
		a[i], carry = s2, c1
	}
}

type streebog struct {
	h, n, sigma [8]uint64
	buf         []byte
}

// NewStreebog512 liefert Streebog mit 512-Bit-Ausgabe.
func NewStreebog512() hash.Hash {
	streebogOnce.Do(streebogTables)
	return &streebog{}
}

// MarshalBinary/UnmarshalBinary sichern den Zwischenstand (für schnelles HMAC/PBKDF2).
func (s *streebog) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, 3*64+len(s.buf))
	for _, a := range []*[8]uint64{&s.h, &s.n, &s.sigma} {
		for _, v := range a {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
	}
	return append(b, s.buf...), nil
}

func (s *streebog) UnmarshalBinary(b []byte) error {
	if len(b) < 192 || len(b) >= 192+64 {
		return errors.New("streebog: ungültiger Zustand")
	}
	for j, a := range []*[8]uint64{&s.h, &s.n, &s.sigma} {
		for i := range a {
			a[i] = binary.LittleEndian.Uint64(b[64*j+8*i:])
		}
	}
	s.buf = append(s.buf[:0], b[192:]...)
	return nil
}

func (s *streebog) Size() int      { return 64 }
func (s *streebog) BlockSize() int { return 64 }
func (s *streebog) Reset()         { *s = streebog{} }

func (s *streebog) block(b []byte) {
	var m [8]uint64
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(b[8*i:])
	}
	streebogG(&s.h, &s.n, &m)
	add512(&s.n, &[8]uint64{512})
	add512(&s.sigma, &m)
}

func (s *streebog) Write(p []byte) (int, error) {
	n := len(p)
	if len(s.buf) > 0 {
		t := 64 - len(s.buf)
		if t > len(p) {
			t = len(p)
		}
		s.buf = append(s.buf, p[:t]...)
		p = p[t:]
		if len(s.buf) < 64 {
			return n, nil
		}
		s.block(s.buf)
		s.buf = s.buf[:0]
	}
	for len(p) >= 64 {
		s.block(p[:64])
		p = p[64:]
	}
	s.buf = append(s.buf, p...)
	return n, nil
}

func (s *streebog) Sum(in []byte) []byte {
	c := *s
	var b [64]byte
	copy(b[:], c.buf)
	b[len(c.buf)] = 1
	var m [8]uint64
	for i := range m {
		m[i] = binary.LittleEndian.Uint64(b[8*i:])
	}
	streebogG(&c.h, &c.n, &m)
	add512(&c.n, &[8]uint64{uint64(len(c.buf)) * 8})
	add512(&c.sigma, &m)
	var zero [8]uint64
	streebogG(&c.h, &zero, &c.n)
	streebogG(&c.h, &zero, &c.sigma)
	out := make([]byte, 64)
	for i := range c.h {
		binary.LittleEndian.PutUint64(out[8*i:], c.h[i])
	}
	return append(in, out...)
}
