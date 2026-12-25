package part

import (
	"bytes"
	"encoding/binary"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/testutil"
)

func types(cs []Candidate) map[int64]Candidate {
	m := map[int64]Candidate{}
	for _, c := range cs {
		m[c.Start>>20] = c
	}
	return m
}

// LUKS nennt seine Größe nicht, und LVM steht erst im zweiten Sektor. Beide wurden früher stillschweigend verworfen.
func TestScanFindsLUKSAndLVM(t *testing.T) {
	d := testutil.NewMemDisk(100 << 20)
	copy(d.Data[5<<20:], "LUKS\xba\xbe\x00\x02")
	lvm := d.Data[40<<20:]
	copy(lvm[512:], "LABELONE")
	binary.LittleEndian.PutUint64(lvm[512+64:], 20<<20)
	copy(d.Data[70<<20:], "LUKS\xba\xbe\x00\x01")
	cs, err := Scan(d, ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	m := types(cs)
	for _, w := range []struct {
		at, size  int64
		typ       string
		estimated bool
	}{{5, 35, "LUKS2", true}, {40, 20, "LVM2-PV", false}, {70, 29, "LUKS1", true}} {
		c, ok := m[w.at]
		if !ok || c.FS.Type != w.typ || c.Size != w.size<<20 || c.Estimated != w.estimated {
			t.Errorf("bei %d MiB: %+v, erwartet %+v", w.at, c, w)
		}
	}
	if n := len(SelectNonOverlapping(cs)); n != 3 {
		t.Errorf("%d Partitionen im Vorschlag, erwartet 3", n)
	}
}

type countDisk struct {
	disk.Device
	reads int
	stop  *int32
}

func (c *countDisk) ReadAt(p []byte, off int64) (int, error) {
	if c.reads++; c.stop != nil && c.reads == 20 {
		atomic.StoreInt32(c.stop, 1)
	}
	return c.Device.ReadAt(p, off)
}

// Ein defekter Sektor kostet nicht 8 MB lang jeden Sektor einzeln, und Anhalten wirkt auch mitten im defekten Bereich.
func TestScanBadSectors(t *testing.T) {
	m := testutil.NewMemDisk(64 << 20)
	if err := fsx.FormatFAT32(m, 3<<20, 50<<20, 512, "DATEN", 6144); err != nil {
		t.Fatal(err)
	}
	m.BadRead[100] = true
	d := &countDisk{Device: m}
	cs, err := Scan(d, ScanOptions{})
	if err != nil || len(cs) == 0 || cs[0].Start != 3<<20 || cs[0].FS.Label != "" && cs[0].FS.Label != "DATEN" {
		t.Fatalf("%+v %v", cs, err)
	}
	if d.reads > 700 {
		t.Errorf("%d Lesezugriffe für einen defekten Sektor", d.reads)
	}
	for i := int64(0); i < int64(len(m.Data))/512; i++ {
		m.BadRead[i] = true
	}
	var stop int32
	d = &countDisk{Device: m, stop: &stop}
	if _, err := Scan(d, ScanOptions{Stop: &stop}); err != nil {
		t.Fatal(err)
	}
	if d.reads > 25 {
		t.Errorf("nach dem Anhalten noch %d Lesezugriffe", d.reads-20)
	}
}

// Der Fund darf nicht davon abhängen, ob er über eine Stückgrenze (8 MiB) reicht.
func TestScanChunkBorder(t *testing.T) {
	d := testutil.NewMemDisk(40 << 20)
	at := int64(8<<20 - 4096)
	copy(d.Data[at:], bytes.Repeat([]byte{0}, 8192))
	copy(d.Data[at+4086:], "SWAPSPACE2")
	binary.LittleEndian.PutUint32(d.Data[at+1024+4:], 2047)
	cs, err := Scan(d, ScanOptions{})
	if err != nil || len(cs) != 1 || cs[0].Start != at {
		t.Fatalf("%+v %v", cs, err)
	}
}
