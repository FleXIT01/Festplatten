package fde

import (
	"bytes"
	"encoding/hex"
	"hash/crc32"
	"testing"
)

// TestVeraCryptSectorBufVectors rechnet VeraCrypts eigenen Selbsttest nach
// (src/Common/Tests.c, TestSectorBufEncryption): für jedes Verfahren – Einzelchiffren und
// Kaskaden – vier Dateneinheiten zu 512 Byte mit festem Schlüssel verschlüsseln, CRC-32 des
// Puffers vergleichen. Die Prüfsummen stammen aus VeraCrypt; stimmen sie, sind Chiffren,
// XTS, Schlüsselanordnung und Kaskadenreihenfolge bitgenau wie im echten Programm.
func TestVeraCryptSectorBufVectors(t *testing.T) {
	key1, _ := hex.DecodeString("27182818284590452353602874713526624977572470936999595749669676273141592653589793238462643383279502884197169399375105820974944592" +
		"000000ffffffffff00000000000102030405060708090a0b0c0d0e0f10111213")
	key2 := make([]byte, 256)
	for i := range key2 {
		key2[i] = byte(i)
	}
	copy(key2, mustHex("3141592653589793238462643383279502884197169399375105820974944592"))
	pt := make([]byte, 512)
	for i := range pt {
		pt[i] = byte(i)
	}
	v14ct := mustHex("64497e5a831e4a932c09be3e5393376daa599548b816031d224bbf50a818ed2350eae7e96087c8a0db51ad290bd00c1ac1620857635bf246c176ab463be30b808da548081ac847b158e1264be25bb0910bbc92647108089415d45fab1b3d2604e8a8eff1ae4020cfa39936b66827b23f371b92200be90251e6d73c5f86de5fd4a950781933d79a28272b782a2ec313efdfcc0628f43d744c2dc2ff3dcb66999b50c7ca895b0c64791eeaa5f29499fb1c026f84ce5b5c72ba1083cddb5ce45434631665c333b60b11593fb253c5179a2c8db813782a004856a1653011e93fb6d876c18366dd8683f53412c0c180f9c848592d593f8609ca736317d356e13e2bff3a9f59cd9aeb19cd482593d8c46128bb32423b37a9adfb482b99453fbe25a41bf6feb4aa0bef5ed24bf73c762978025482c13115e4015aac992e5613a3b5c2f685b84795cb6e9b2656d8c88157e52c42f978d8634c43d06fea928f2822e465aa6576e9bf419384506cc3ce3c54ac1a6f67dc66f3b30191e698380bc999b05abce19dc0c6dcc2dd001ec535ba18deb2df1a101023108318c75dc98611a09dc48a0acdec676fabdf222f07e026f059b672b56e5cbc8e1d21bbd867dd927212054681d70ea737134cdfce93b6f82ae22423274e58a0821cc5502e2d0ab4585e94de6975be5e0b4efce51cd3e70c25a1fbbbd609d273ad5b0d59631c531f6a0a57b9")
	// Prüfsummen je Verfahren für die Testfälle 0–3 (Dateneinheit 0xFFFFFFFFFF wandert durch den Puffer),
	// danach die Prüfsumme der Pufferverschlüsselung ab Einheit 0 (Kopf-Fall).
	want := map[string][5]uint32{
		"AES":                         {0x888f2990, 0xea28ea34, 0xe058f5a2, 0x10473dc9, 0x33b91fab},
		"Serpent":                     {0x7edfecb3, 0x357baaaa, 0xc7b9fca5, 0xb5263e0c, 0x3494d480},
		"Twofish":                     {0x91525124, 0x2895cc47, 0x6bee346d, 0xb1c45759, 0xc4d65b46},
		"Camellia":                    {0x2436badb, 0x247d2272, 0x72b49cde, 0xb838d2c1, 0x8176b223},
		"Kuznyechik":                  {0x6b86e72e, 0xa4f8637d, 0xfd83e76d, 0xb24fc47b, 0xd6d39cdb},
		"AES-Twofish":                 {0x6cea7fa2, 0x69052c4c, 0x88db8de5, 0xf16fd8c5, 0x14ce7385},
		"AES-Twofish-Serpent":         {0xa2d7d82a, 0xdbf76412, 0xdf0ea03e, 0xdadedff7, 0x0ec81bf7},
		"Serpent-AES":                 {0x6dd133b3, 0x0e5717d2, 0x39f83cd9, 0x8a79fa2c, 0x42f919ad},
		"Serpent-Twofish-AES":         {0xe536daf8, 0x3ae89e7f, 0x2cc1301a, 0xcac7bdc7, 0x208d5c58},
		"Twofish-Serpent":             {0x2686c859, 0x8a201780, 0x8dd13796, 0xe95196cb, 0xbe78cec1},
		"Camellia-Kuznyechik":         {0x4ea34e89, 0xb3ad8559, 0xde361313, 0x519d2bf9, 0xe69d680d},
		"Kuznyechik-Twofish":          {0x748f8631, 0x8a4b0888, 0xe0310188, 0xfc2b6b45, 0xe0aef0d1},
		"Camellia-Serpent":            {0x10569a42, 0x4de95152, 0xe17b5fe7, 0xdbf993fa, 0x58aad727},
		"Kuznyechik-AES":              {0xc479f95d, 0x58eaf88d, 0xbe300cc2, 0x9b681c2e, 0x4641234a},
		"Kuznyechik-Serpent-Camellia": {0x9d8ac7ee, 0x5d7d347f, 0x884b62ee, 0x5c6c3997, 0x755dad72},
	}
	if len(want) != len(vcEAs) {
		t.Fatalf("%d Verfahren, %d Prüfsummensätze", len(vcEAs), len(want))
	}
	for _, ea := range vcEAs {
		w, ok := want[ea.Name()]
		if !ok {
			t.Fatalf("kein Vektor für %s", ea.Name())
		}
		n := ea.keySize()
		c, err := ea.sectorCipher(key1[:n], key2[:n])
		if err != nil {
			t.Fatal(ea.Name(), err)
		}
		run := func(first uint64) []byte {
			buf := bytes.Repeat(pt, 4)
			for i := 0; i < 4; i++ {
				c.EncryptSector(buf[512*i:512*i+512], first+uint64(i))
			}
			return buf
		}
		for tc := 0; tc < 5; tc++ {
			first := uint64(0xFFFFFFFFFF) - uint64(tc)
			if tc == 4 {
				first = 0
			}
			buf := run(first)
			if got := crc32.ChecksumIEEE(buf); got != w[tc] {
				t.Errorf("%s Fall %d: CRC %#08x, VeraCrypt %#08x", ea.Name(), tc, got, w[tc])
			}
			if ea.Name() == "AES" && tc < 4 && !bytes.Equal(buf[512*tc:512*tc+512], v14ct) {
				t.Errorf("AES Fall %d: IEEE-1619-Vektor 14 verfehlt", tc)
			}
			for i := 0; i < 4; i++ {
				c.DecryptSector(buf[512*i:512*i+512], first+uint64(i))
			}
			if !bytes.Equal(buf, bytes.Repeat(pt, 4)) {
				t.Errorf("%s Fall %d: Entschlüsseln liefert nicht den Klartext", ea.Name(), tc)
			}
		}
	}
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}
