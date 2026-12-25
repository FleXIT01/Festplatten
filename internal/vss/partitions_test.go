package vss

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// Eine beschädigte GPT nannte Eintragsgröße 4 GiB; fpt forderte dafür 1 TB Speicher an und stürzte ab.
func TestPartitionsBrokenGPT(t *testing.T) {
	b := make([]byte, 64<<10)
	copy(b[512:], "EFI PART")
	binary.LittleEndian.PutUint64(b[512+72:], 2)
	binary.LittleEndian.PutUint32(b[512+80:], 128)
	binary.LittleEndian.PutUint64(b[1024+32:], 40)
	binary.LittleEndian.PutUint64(b[1024+40:], 49)
	for _, c := range []struct {
		size uint32
		want int
	}{{128, 1}, {0xFFFFFFFF, 0}, {0x7FFFFFFF, 0}, {8, 0}} {
		binary.LittleEndian.PutUint32(b[512+84:], c.size)
		if got := partitions(bytes.NewReader(b), int64(len(b))); len(got) != c.want {
			t.Errorf("Eintragsgröße %#x: %v", c.size, got)
		}
	}
}
