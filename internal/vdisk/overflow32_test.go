package vdisk

import (
	"encoding/binary"
	"testing"
)

// Offsets ab 2³¹ werden auf 32 Bit als int negativ, ko+kl kann dort überlaufen.
// Vor der Korrektur ergab das einen Absturz (Slice mit negativem Index).
func TestVHDXParentPathsOverflow(t *testing.T) {
	b := make([]byte, 64)
	binary.LittleEndian.PutUint16(b[18:], 2)
	e := b[20:]
	binary.LittleEndian.PutUint32(e[0:], 0x7FFFFFFF) // ko+kl läuft auf 32 Bit über
	binary.LittleEndian.PutUint16(e[8:], 16)
	binary.LittleEndian.PutUint16(e[10:], 2)
	e = b[32:]
	binary.LittleEndian.PutUint32(e[0:], 0xFFFFFFF0) // auf 32 Bit negativ
	binary.LittleEndian.PutUint32(e[4:], 0xFFFFFFF0)
	binary.LittleEndian.PutUint16(e[8:], 4)
	binary.LittleEndian.PutUint16(e[10:], 4)
	if p := vhdxParentPaths(b); len(p) != 3 || p[0] != "" {
		t.Fatalf("beschädigte Einträge übernommen: %q", p)
	}
}
