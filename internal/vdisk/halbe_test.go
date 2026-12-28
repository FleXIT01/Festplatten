package vdisk

import (
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

type guckDisk struct {
	disk.Device
	look func()
}

func (g guckDisk) ReadAt(p []byte, off int64) (int, error) {
	g.look()
	return g.Device.ReadAt(p, off)
}

// Die Teile eines E01-Abbilds bekommen ihre Namen erst, wenn alles geschrieben ist.
func TestE01KeineHalbenTeile(t *testing.T) {
	d := testutil.NewMemDisk(8 << 20)
	rand.Read(d.Data)
	seen := &testutil.Halbe{Dir: t.TempDir()}
	res, err := CreateE01(guckDisk{d, seen.Look}, filepath.Join(seen.Dir, "beweis.E01"), E01Options{SegmentSize: 1 << 20, Level: 1})
	if err != nil || len(res.Segments) < 4 {
		t.Fatal(res, err)
	}
	seen.Check(t)
}
