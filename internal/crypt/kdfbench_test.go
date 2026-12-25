package crypt

import (
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"testing"
)

// BenchmarkPBKDF2 misst eine Runde der Schlüsselableitung; VeraCrypt rechnet 500.000 davon je 32 bzw. 64 Byte.
func BenchmarkPBKDF2(b *testing.B) {
	for _, h := range []struct {
		name string
		new  func() hash.Hash
	}{{"sha256", sha256.New}, {"sha512", sha512.New}, {"blake2s", NewBlake2s256}, {"whirlpool", NewWhirlpool}, {"streebog", NewStreebog512}} {
		b.Run(h.name, func(b *testing.B) {
			NewPBKDF2Stream(h.new, []byte("Kennwort"), []byte("Salz"), b.N).block(1)
		})
	}
}
