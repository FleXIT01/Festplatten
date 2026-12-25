package crypt

import (
	"bytes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"math/rand"
	"testing"
)

// xtsSimple ist XTS Block für Block nach IEEE 1619, zum Vergleich mit der schnellen Fassung.
func xtsSimple(k1, k2 cipher.Block, data []byte, sector uint64, dec bool) {
	var t, b [16]byte
	binary.LittleEndian.PutUint64(t[:], sector)
	k2.Encrypt(t[:], t[:])
	for i := 0; i+16 <= len(data); i += 16 {
		subtle.XORBytes(b[:], data[i:i+16], t[:])
		if dec {
			k1.Decrypt(b[:], b[:])
		} else {
			k1.Encrypt(b[:], b[:])
		}
		subtle.XORBytes(data[i:i+16], b[:], t[:])
		var carry byte
		for j := range t {
			t[j], carry = t[j]<<1|carry, t[j]>>7
		}
		if carry != 0 {
			t[0] ^= 0x87
		}
	}
}

func TestXTSMatchesSimple(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"aes", "serpent", "twofish", "camellia", "kuznyechik"} {
		mk, err := BlockCipherByName(name)
		if err != nil {
			t.Fatal(err)
		}
		key := make([]byte, 64)
		r.Read(key)
		x, err := newXTSWith(mk, key)
		if err != nil {
			t.Fatal(err)
		}
		k1, _ := mk(key[:32])
		k2, _ := mk(key[32:])
		for _, n := range []int{0, 16, 48, 512, 520, 4096, 8192, 10000} {
			sector := r.Uint64()
			plain := make([]byte, n)
			r.Read(plain)
			want, got := append([]byte(nil), plain...), append([]byte(nil), plain...)
			xtsSimple(k1, k2, want, sector, false)
			x.EncryptSector(got, sector)
			if !bytes.Equal(got, want) {
				t.Errorf("%s, %d Byte: verschlüsseln", name, n)
			}
			xtsSimple(k1, k2, want, sector, true)
			x.DecryptSector(got, sector)
			if !bytes.Equal(got, want) || !bytes.Equal(got, plain) {
				t.Errorf("%s, %d Byte: entschlüsseln", name, n)
			}
		}
	}
}

func BenchmarkXTS(b *testing.B) {
	x, err := NewXTS(make([]byte, 64))
	if err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{512, 4096} {
		d := make([]byte, n)
		b.Run(fmt.Sprintf("verschlüsseln-%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			for i := 0; i < b.N; i++ {
				x.EncryptSector(d, uint64(i))
			}
		})
		b.Run(fmt.Sprintf("entschlüsseln-%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			for i := 0; i < b.N; i++ {
				x.DecryptSector(d, uint64(i))
			}
		})
	}
}
