package rescue

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzLoadMap(f *testing.F) {
	f.Add([]byte("# x\n0x0 + 1\n0x0 0x200 +\n0x200 0x200 -\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		p := filepath.Join(t.TempDir(), "m")
		os.WriteFile(p, data, 0o644)
		m, err := LoadMap(p, 1<<20)
		if err == nil && m != nil {
			m.Totals()
			m.Set(100, 50, Finished)
			m.Find(NonTried)
		}
	})
}
