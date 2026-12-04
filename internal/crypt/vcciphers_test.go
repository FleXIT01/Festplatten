package crypt

import (
	"bytes"
	"crypto/cipher"
	"encoding/hex"
	"hash"
	"strings"
	"testing"
)

func hx(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// Einzelblock-Vektoren aus VeraCrypt (src/Common/Tests.c) und den Spezifikationen.
func TestBlockCipherVectors(t *testing.T) {
	cases := []struct {
		name        string
		new         func([]byte) (cipher.Block, error)
		key, pt, ct string
	}{
		{"Serpent", NewSerpent, "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "000102030405060708090a0b0c0d0e0f", "de269ff833e432b85b2e88d2701ce75c"},
		{"Twofish", NewTwofish, "D43BB7556EA32E46F2A282B7D45B4E0D57FF739D4DC92C1BD7FC01700CC8216F", "90AFE91BB288544F2C32DC239B2635E6", "6CB4561C40BF0A9705931CB6D408E7FA"},
		{"Camellia", NewCamellia, "0123456789ABCDEFFEDCBA987654321000112233445566778899AABBCCDDEEFF", "0123456789ABCDEFFEDCBA9876543210", "9ACC237DFF16D76C20EF7C919E3A7509"},
		{"Camellia-2", NewCamellia, "2BD6459F82C5B300952C49104881FF482BD6459F82C5B300952C49104881FF48", "E684421716FC0B01AEB5C6765120F95F", "EA024714AD5C4D84EA024714AD5C4D84"},
		// RFC 3713, Anhang A (128-Bit-Schlüssel).
		{"Camellia-128", NewCamellia, "0123456789abcdeffedcba9876543210", "0123456789abcdeffedcba9876543210", "67673138549669730857065648eabe43"},
		{"Kuznyechik-1", NewKuznyechik, "8899aabbccddeeff0011223344556677fedcba98765432100123456789abcdef", "1122334455667700ffeeddccbbaa9988", "7f679d90bebc24305a468d42b9d4edcd"},
		{"Kuznyechik-2", NewKuznyechik, "8899aabbccddeeff0011223344556677fedcba98765432100123456789abcdef", "00112233445566778899aabbcceeff0a", "b429912c6e0032f9285452d76718d08b"},
		{"Kuznyechik-3", NewKuznyechik, "8899aabbccddeeff0011223344556677fedcba98765432100123456789abcdef", "112233445566778899aabbcceeff0a00", "f0ca33549d247ceef3f5a5313bd4b157"},
		{"Kuznyechik-4", NewKuznyechik, "8899aabbccddeeff0011223344556677fedcba98765432100123456789abcdef", "2233445566778899aabbcceeff0a0011", "d0b09ccde830b9eb3a02c4c5aa8ada98"},
		// Twofish-Spezifikation: 128-Bit-Nullschlüssel, Nullblock.
		{"Twofish-128", NewTwofish, "00000000000000000000000000000000", "00000000000000000000000000000000", "9F589F5CF6122C32B6BFEC2F2AE8C35A"},
	}
	for _, c := range cases {
		b, err := c.new(hx(c.key))
		if err != nil {
			t.Fatal(c.name, err)
		}
		out := make([]byte, 16)
		b.Encrypt(out, hx(c.pt))
		if !bytes.Equal(out, hx(c.ct)) {
			t.Errorf("%s: verschlüsselt %x, erwartet %s", c.name, out, c.ct)
		}
		b.Decrypt(out, out)
		if !bytes.Equal(out, hx(c.pt)) {
			t.Errorf("%s: entschlüsselt %x, erwartet %s", c.name, out, c.pt)
		}
	}
}

func TestWhirlpool(t *testing.T) {
	cases := map[string]string{
		"":    "19fa61d75522a4669b44e39c1d2e1726c530232130d407f89afee0964997f7a73e83be698b288febcf88e3e03c4f0757ea8964e59b63d93708b138cc42a66eb3",
		"abc": "4e2448a4c6f486bb16b6562c73b4020bf3043e3a731bce721ae1b303d97e6d4c7181eebdb6c57e277d0e34957114cbd6c797fc9d95d8b582d225292076d4eef5",
	}
	for in, want := range cases {
		h := NewWhirlpool()
		h.Write([]byte(in))
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			t.Errorf("Whirlpool(%q) = %s", in, got)
		}
	}
}

// Streebog-512 und BLAKE2s-256: Werte aus libgcrypt bzw. RFC/GOST (63-Byte-Nachricht = Beispiel M1
// aus GOST R 34.11-2012), über verschiedene Längen inkl. ganzer und mehrerer Blöcke.
func TestStreebogBlake2s(t *testing.T) {
	m1 := "012345678901234567890123456789012345678901234567890123456789012"
	cases := []struct{ in, streebog, blake2s string }{
		{"", "8e945da209aa869f0455928529bcae4679e9873ab707b55315f56ceb98bef0a7362f715528356ee83cda5f2aac4c6ad2ba3a715c1bcd81cb8e9f90bf4c1c1a8a", "69217a3079908094e11121d042354a7c1f55b6482ca1a51e1b250dfd1ed0eef9"},
		{"abc", "28156e28317da7c98f4fe2bed6b542d0dab85bb224445fcedaf75d46e26d7eb8d5997f3e0915dd6b7f0aab08d9c8beb0d8c64bae2ab8b3c8c6bc53b3bf0db728", "508c5e8c327c14e2e1a72ba34eeb452f37458b209ed63a294d999b4c86675982"},
		{m1, "1b54d01a4af5b9d5cc3d86d68d285462b19abc2475222f35c085122be4ba1ffa00ad30f8767b3a82384c6574f024c311e2a481332b08ef7f41797891c1646f48", "e4d60c7bcc5e9d87b0ad66e100b557568db4191dd9dcd6c5c2ba86f12298667e"},
		{strings.Repeat("x", 64), "e918feab50fc7e6b31e403f196a1c0030a152c61c5d2848b5ab6a265e7d2de4074bac1ee0c8fdbaefc999a36b3cea9bf21818308d21c4af3bd6bddbd2ad66252", "c13eb20b85b1d6a72d52af717429fc54eacc63fecde1295b26f0fa251bdcf40e"},
		{strings.Repeat("y", 200), "b0714031670990266513c11e2ace41d884084937bf47705230042519c13173a055de4e7d598b213402002f78edc35677a42d268c59cd8bb108941c5b66d4e092", "0aae12b566824e026687946cc5f2cf6651879e8c5a5d1dc444a7f169997f2961"},
	}
	for _, c := range cases {
		for _, step := range []int{1, 7, 64, 1000} { // stückweises Schreiben
			s, b := NewStreebog512(), NewBlake2s256()
			for i := 0; i < len(c.in); i += step {
				e := i + step
				if e > len(c.in) {
					e = len(c.in)
				}
				s.Write([]byte(c.in[i:e]))
				b.Write([]byte(c.in[i:e]))
			}
			if got := hex.EncodeToString(s.Sum(nil)); got != c.streebog {
				t.Errorf("Streebog(%d Byte, Schritt %d) = %s", len(c.in), step, got)
			}
			if got := hex.EncodeToString(b.Sum(nil)); got != c.blake2s {
				t.Errorf("BLAKE2s(%d Byte, Schritt %d) = %s", len(c.in), step, got)
			}
		}
	}
}

// PBKDF2-Vektoren aus VeraCrypt (src/Common/Tests.c, test_pkcs5): Passwort „password“,
// Salz 12345678, 5 Durchläufe.
func TestVeraCryptPBKDF2Vectors(t *testing.T) {
	salt := hx("12345678")
	cases := []struct {
		name string
		h    func() hash.Hash
		want string
	}{
		{"BLAKE2s-256", NewBlake2s256, "8d51fa3146253767a3296b3c6bc15db2eee16c280026ea08659c12f107de0db99b4f39fac68026b18f8e4889852d242d"},
		{"Whirlpool", NewWhirlpool, "507c366fee102e9ae28ad582727d270fe84d7f687acfb5e74367aa9893522b096e42df2c594a916d7e10aeb21a898fb98fe631a9d89f9826f4dacd7d6565de109591b48426ae43a1005b1eb83897a41e4bd26564bcfa1f3585db4f97656fbd24"},
		{"Streebog", NewStreebog512, "d053a2306f4581ebbc0681c5e753a85dc7f123331ebe642c3b0f26d700e195c96526b185be1ee2f49bfc6b1484da2461a01b9e795cee696ef925b11dcaa031ba026f9e990fdb25015bf1c71019533b293f1800d6fc8503dcf2e5e95ab11e61de"},
	}
	for _, c := range cases {
		want := hx(c.want)
		if got := PBKDF2(c.h, []byte("password"), salt, 5, len(want)); !bytes.Equal(got, want) {
			t.Errorf("PBKDF2-%s = %x", c.name, got)
		}
	}
}
