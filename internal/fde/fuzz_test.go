package fde

import (
	"encoding/binary"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func FuzzBitLockerMeta(f *testing.F) {
	f.Add([]byte{0x52, 0, 0x07, 0, 0x02, 0, 1, 0}, uint16(0x8004))
	f.Fuzz(func(t *testing.T, datums []byte, method uint16) {
		d := testutil.NewMemDisk(1 << 20)
		copy(d.Data[3:], "-FVE-FS-")
		binary.LittleEndian.PutUint64(d.Data[0xB0:], 0x10000)
		b := d.Data[0x10000:]
		copy(b, "-FVE-FS-")
		binary.LittleEndian.PutUint16(b[10:], 2)
		binary.LittleEndian.PutUint16(b[12:], 4)
		h := b[64:]
		if len(datums) > 60000 {
			datums = datums[:60000]
		}
		binary.LittleEndian.PutUint32(h, uint32(48+len(datums)))
		binary.LittleEndian.PutUint32(h[8:], 48)
		binary.LittleEndian.PutUint16(h[36:], method)
		copy(h[48:], datums)
		InspectBitLocker(d, 0)
		OpenBitLocker(d, 0, Credentials{FVEK: make([]byte, 64)})
		OpenBitLocker(d, 0, Credentials{})
	})
}
