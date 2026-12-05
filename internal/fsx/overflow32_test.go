package fsx

import (
	"encoding/binary"
	"testing"
)

// Ein Verzeichnisblock mit Eintragszahl ab 2³¹ (auf 32 Bit negativ) schob das Ende hinter den
// Block hinaus – der Leser griff dann über das Blockende (Absturz).
func TestXFSDirTailCountOverflow(t *testing.T) {
	b := make([]byte, 4096)
	copy(b, "XD2B")
	for p := 16; p < len(b)-24; p += 8 { // freie Bereiche à 8 Byte
		binary.BigEndian.PutUint16(b[p:], 0xFFFF)
		binary.BigEndian.PutUint16(b[p+2:], 8)
	}
	b[len(b)-16] = 50                                    // Namenslänge des letzten Eintrags reicht hinter das Blockende
	binary.BigEndian.PutUint32(b[len(b)-8:], 0xFFFFFFF0) // count
	x := &XFS{}
	if out := x.parseDirData(b); len(out) != 0 {
		t.Fatalf("Einträge aus beschädigtem Block: %v", out)
	}
}
