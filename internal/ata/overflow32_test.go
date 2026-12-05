package ata

import (
	"encoding/binary"
	"testing"
)

// Eine Subpaket-Länge ab 2³¹ ist auf 32 Bit negativ und rutschte an der Längenprüfung vorbei.
func TestOpalUnpackLengthOverflow(t *testing.T) {
	for _, sl := range []uint32{0xFFFFFFFF, 0x80000000, 0x7FFFFFFF} {
		b := make([]byte, 128)
		binary.BigEndian.PutUint32(b[16:], 1)
		binary.BigEndian.PutUint32(b[52:], sl)
		if _, _, _, _, err := unpack(b); err == nil {
			t.Fatalf("Länge %#x angenommen", sl)
		}
	}
}
