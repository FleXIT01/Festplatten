//go:build !windows

package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBrake(t *testing.T) {
	defer func() { Unwritten = nil }()
	p := filepath.Join(t.TempDir(), "x.img")
	if err := os.WriteFile(p, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := Open(p, OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	d := a.(*dev)
	write := func(want int64) {
		t.Helper()
		if _, err := d.WriteAt(make([]byte, 4096), 0); err != nil {
			t.Fatal(err)
		}
		if d.waiting.open != want {
			t.Errorf("offen: %d statt %d", d.waiting.open, want)
		}
	}
	write(0) // ohne Vorgabe wird nicht gezählt
	limit := int64(0)
	Unwritten = func() int64 { return limit }
	write(4096) // genug Speicher: nur mitzählen
	write(8192)
	limit = 12288
	write(0) // Grenze erreicht: gewartet
	write(4096)
}
