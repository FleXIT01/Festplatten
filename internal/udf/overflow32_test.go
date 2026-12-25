package udf

import (
	"bytes"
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

// Dateieintrag mit Längen knapp unter 2³¹: Ihre Summe lief auf 32 Bit über, die Prüfung ging durch (vom Fuzzing gefunden).
func TestFileEntryLengths(t *testing.T) {
	img := make([]byte, 4*sector)
	b := img[sector:]
	b[0], b[1] = 0x05, 0x01 // File Entry (261)
	b[2] = 2
	sum := byte(0)
	for i, v := range b[:16] {
		if i != 4 {
			sum += v
		}
	}
	b[4] = sum
	if !tagOK(b[:sector], 261) {
		t.Fatal("Testabbild taugt nichts")
	}
	for _, c := range [][2]uint32{{0x7FFFFFF0, 0x100}, {0x100, 0x7FFFFFF0}, {0x7FFFFFFF, 0x7FFFFFFF}, {0xFFFFFFFF, 1}, {2000, 2000}} {
		binary.LittleEndian.PutUint32(b[168:], c[0])
		binary.LittleEndian.PutUint32(b[172:], c[1])
		f := &FS{r: bytes.NewReader(img), bs: sector, partStart: map[uint16]int64{0: 0}, maps: []uint16{0}}
		if _, _, _, _, err := f.fileEntry(longAD{length: sector, lbn: 1}); err == nil {
			t.Errorf("Längen %#x: kein Fehler", c)
		}
	}
}
