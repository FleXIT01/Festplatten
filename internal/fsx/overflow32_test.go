package fsx

import (
	"encoding/binary"
	"testing"
)

// Längen ab 2 GiB aus beschädigten Dateisystemen: Auf 32 Bit waren sie negativ, oder ihre Summe lief über.
func TestHugeLengths(t *testing.T) {
	le := binary.LittleEndian
	b := &Btrfs{sector: 4096}
	n := make([]byte, 4096)
	le.PutUint32(n[0x60:], 1)
	for _, c := range [][2]uint32{{0x7FFFFFF0, 0x100}, {0x100, 0x7FFFFFF0}, {0xFFFFFFFF, 1}} {
		le.PutUint32(n[0x65+17:], c[0])
		le.PutUint32(n[0x65+21:], c[1])
		b.leafItems(n, func(btrfsKey, []byte) { t.Errorf("btrfs: Eintrag %#x angenommen", c) })
	}
	lzo := make([]byte, 64)
	for _, l := range []uint32{0x7FFFFFFF, 0xFFFFFFFF} {
		le.PutUint32(lzo, 64)
		le.PutUint32(lzo[4:], l)
		if _, err := b.lzoDecomp(lzo, 4096); err == nil {
			t.Errorf("LZO-Abschnitt mit %#x Bytes angenommen", l)
		}
	}
	f := &F2FS{bs: 4096}
	for _, l := range []uint32{0x80000001, 0xFFFFFFFF, 256} {
		le.PutUint32(n[88:], l)
		if f.parseInode(n, 5) != nil {
			t.Errorf("F2FS: Namenslänge %#x angenommen", l)
		}
	}
}
