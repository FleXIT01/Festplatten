package part

import (
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func FuzzTables(f *testing.F) {
	base := testutil.NewMemDisk(8 << 20)
	tb := NewTable(base, "gpt")
	tb.Add(0, 1<<20, "efi", "EFI")
	tb.Add(0, 0, "linux", "root")
	Write(base, tb)
	mb := testutil.NewMemDisk(8 << 20)
	tm := NewTable(mb, "mbr")
	for i := 0; i < 5; i++ {
		tm.Add(0, 1<<20, "linux", "")
	}
	Write(mb, tm)
	f.Add(false, uint16(0), []byte{0})
	f.Add(true, uint16(446), []byte{0x05, 0, 0, 0})
	f.Add(false, uint16(600), []byte{0xff, 0xff, 0xff, 0x7f})
	f.Fuzz(func(t *testing.T, useMBR bool, off uint16, patch []byte) {
		src := base
		if useMBR {
			src = mb
		}
		d := testutil.NewMemDisk(8 << 20)
		copy(d.Data, src.Data)
		o := int(off) % (64 * 512)
		copy(d.Data[o:], patch)
		// auch Ende (GPT-Sicherung) verändern
		e := len(d.Data) - 33*512 + o%(33*512)
		copy(d.Data[e:], patch)
		t2, err := Read(d)
		if err == nil {
			t2.FreeRegions()
		}
		_, _, _ = Fix(d)
		_, _ = Scan(d, ScanOptions{End: 4 << 20})
	})
}
