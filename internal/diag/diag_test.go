package diag

import (
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestFakeDetection(t *testing.T) {
	real := testutil.NewMemDisk(64 << 20)
	r, err := ProbeRaw(real)
	if err != nil || r.Fake {
		t.Fatalf("echtes Medium als Fälschung erkannt: %+v %v", r, err)
	}
	fake := testutil.NewMemDisk(64 << 20)
	fake.RealSize = 8 << 20 // nur 8 MB echt, 64 MB angegeben
	orig := make([]byte, 4096)
	copy(orig, fake.Data[:4096])
	r, err = ProbeRaw(fake)
	if err != nil || !r.Fake {
		t.Fatalf("Fälschung nicht erkannt: %+v %v", r, err)
	}
	if r.Real > 8<<20 || r.Real < 4<<20 {
		t.Fatalf("echte Größe unplausibel: %d", r.Real)
	}
}

func TestSurfaceFindsBadSectors(t *testing.T) {
	d := testutil.NewMemDisk(8 << 20)
	d.BadRead[777] = true
	r, err := Surface(d, SurfaceOptions{BlockSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.BadBlocks) != 1 || r.BadBlocks[0] != 777*512 {
		t.Fatalf("Bad Blocks: %v", r.BadBlocks)
	}
}
