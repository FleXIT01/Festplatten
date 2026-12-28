package diag

import (
	"errors"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

type sampleDev struct {
	*testutil.MemDisk
	badFrom int64
	max     int64
}

func (d *sampleDev) ReadAt(b []byte, off int64) (int, error) {
	if off+int64(len(b)) > d.max {
		d.max = off + int64(len(b))
	}
	if off+int64(len(b)) > d.badFrom {
		return 0, errors.New("Lesefehler")
	}
	return d.MemDisk.ReadAt(b, off)
}

func TestSample(t *testing.T) {
	size := int64(64<<20 + 512)
	never := func() bool { return false }
	d := &sampleDev{MemDisk: testutil.NewMemDisk(size), badFrom: size}
	r := Sample(d, 100, time.Minute, ui.NewCount("x", 100), never)
	if r.Points != 100 || len(r.Bad) != 0 || r.Partial || d.max != size {
		t.Errorf("%+v, gelesen bis %d von %d", r, d.max, size)
	}
	d.badFrom = size / 2
	if r = Sample(d, 100, time.Minute, ui.NewCount("x", 100), never); len(r.Bad) != 5 || !r.Partial || r.Bad[0] < size/2-(2<<20) {
		t.Errorf("krankes Laufwerk: %+v", r)
	}
	if r = Sample(d, 100, time.Minute, ui.NewCount("x", 100), func() bool { return true }); !r.Stopped || r.Points != 0 {
		t.Errorf("angehalten: %+v", r)
	}
	if r = Sample(d, 100, -1, ui.NewCount("x", 100), never); !r.Partial {
		t.Errorf("Zeit um: %+v", r)
	}
}
