package udf

import (
	"encoding/binary"
	"testing"
)

// Fortsetzungsblock der Allokationsdeskriptoren: Länge ab 2³¹ (auf 32 Bit negativ) ergab
// eine Obergrenze unter 24 und damit einen Absturz.
func TestContADsLength(t *testing.T) {
	for _, c := range []struct {
		l    uint32
		want int
	}{{0xFFFFFF00, 40}, {0x7FFFFFFF, 40}, {16, 16}, {0, 0}} {
		nb := make([]byte, 64)
		binary.LittleEndian.PutUint32(nb[20:], c.l)
		if got := len(contADs(nb)); got != c.want {
			t.Errorf("Länge %#x: %d Byte, erwartet %d", c.l, got, c.want)
		}
	}
}
