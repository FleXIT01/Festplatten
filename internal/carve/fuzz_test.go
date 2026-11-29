package carve

import "testing"

type memR []byte

func (m memR) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, nil
	}
	return copy(p, m[off:]), nil
}

func FuzzFormats(f *testing.F) {
	for _, fm := range Formats {
		seed := make([]byte, fm.MagicAt+len(fm.Magic)+32)
		copy(seed[fm.MagicAt:], fm.Magic)
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, fm := range Formats {
			b := make([]byte, len(data)+fm.MagicAt+len(fm.Magic))
			copy(b[fm.MagicAt:], fm.Magic)
			copy(b[fm.MagicAt+len(fm.Magic):], data)
			l, _ := SafeLength(&fm, memR(b), 0, int64(len(b)))
			if l < 0 || l > int64(len(b)) {
				t.Fatalf("%s: Länge %d außerhalb (max %d)", fm.Ext, l, len(b))
			}
		}
	})
}
