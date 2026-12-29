package fde

import (
	"bytes"
	"errors"
	"syscall"
	"testing"
	"time"
)

// zickig liest wie ein USB-Stick, der kurz aussetzt oder sich ganz abmeldet.
type zickig struct {
	*stromDev
	good int   // so viele gelingen vorher
	fail int   // so viele Lesezugriffe scheitern noch (-1: alle)
	bad  int64 // dieser Sektor ist immer unlesbar (0: keiner)
}

func (z *zickig) ReadAt(p []byte, off int64) (int, error) {
	if z.good > 0 {
		z.good--
	} else if z.fail != 0 {
		z.fail--
		return 0, syscall.EIO
	}
	if z.bad > 0 && off <= z.bad && z.bad < off+int64(len(p)) {
		return 0, syscall.EIO
	}
	return z.stromDev.ReadAt(p, off)
}

func TestReadSource(t *testing.T) {
	old := ipReadWait
	ipReadWait = []time.Duration{0, 0}
	defer func() { ipReadWait = old }()
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i * 7)
	}
	const off, n = 512 << 10, 64 << 10
	read := func(good, fail int, bad int64, skip bool) ([]byte, *ipJob, error) {
		z := &zickig{newStrom(data, 512, -1, 1), good, fail, bad}
		j := &ipJob{d: z, st: &InPlaceState{Sector: 512}, opt: InPlaceOptions{SkipBad: skip}}
		p := make([]byte, n)
		return p, j, j.readSource(p, off)
	}
	if p, _, err := read(0, 2, 0, false); err != nil || !bytes.Equal(p, data[off:off+n]) {
		t.Errorf("kurzer Aussetzer: %v", err)
	}
	if _, _, err := read(0, -1, 0, true); !errors.Is(err, ErrInPlaceGone) { // nie mit Nullen weitermachen
		t.Errorf("Laufwerk weg: %v", err)
	}
	if _, _, err := read(4, -1, off+1024, true); !errors.Is(err, ErrInPlaceGone) { // erst beim Lesen in kleinen Stücken weg
		t.Errorf("Laufwerk zwischendurch weg: %v", err)
	}
	if _, _, err := read(0, 0, off+1024, false); err == nil || errors.Is(err, ErrInPlaceGone) {
		t.Errorf("defekter Sektor: %v", err)
	}
	p, j, err := read(0, 0, off+1024, true)
	want := append([]byte(nil), data[off:off+n]...)
	copy(want[1024:], make([]byte, 512))
	if err != nil || !bytes.Equal(p, want) || len(j.st.BadBytes) != 1 {
		t.Errorf("defekten Sektor überspringen: %v, %v", err, j.st.BadBytes)
	}
}
