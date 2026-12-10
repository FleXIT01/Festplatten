package imaging

import (
	"bytes"
	"io"
	"testing"
)

// Komprimierte Images (gz/xz/zst/bz2) aus fremder Quelle: Entpacken darf nicht abstürzen.
func FuzzDecompress(f *testing.F) {
	f.Add([]byte("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("\xfd7zXZ\x00\x00\x04\xe6\xd6\xb4F\x00\x00\x00\x00\x1c\xdfD!\x1f\xb6\xf3}\x01\x00\x00\x00\x00\x04YZ"))
	f.Add([]byte("\x28\xb5\x2f\xfd\x00\x48\x01\x00\x00"))
	f.Add([]byte("BZh91AY&SY"))
	f.Add([]byte("unkomprimiert"))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, _, err := Decompress(bytes.NewReader(b))
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(r, 16<<20))
		r.Close()
	})
}
