package lvm

import (
	"encoding/binary"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Versatz im Label knapp unter 2³¹: off+40 lief auf 32 Bit über.
func TestLabelOffset(t *testing.T) {
	d := testutil.NewMemDisk(64 << 10)
	for _, off := range []uint32{0x7FFFFFF0, 0xFFFFFFFF, 500, 0} {
		copy(d.Data, labelMagic)
		copy(d.Data[24:], "LVM2 001")
		binary.LittleEndian.PutUint32(d.Data[20:], off)
		if _, err := ReadPV(d); err == nil {
			t.Errorf("Versatz %#x: kein Fehler", off)
		}
	}
}
