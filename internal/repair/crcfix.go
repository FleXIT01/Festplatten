package repair

import (
	"hash/crc32"
	"math/bits"
)

// Einzelbitfehler über die CRC-32 finden.
//
// CRC-32 ist linear: Ein gekipptes Bit an Stelle i ändert die Prüfsumme um einen Wert, der nur von
// i und der Länge abhängt (das „Syndrom“). Statt jedes Bit probeweise zu kippen (n·8 Prüfsummen über
// n Bytes), wird das Syndrom Byte für Byte vom Ende her zurückgerechnet – ein Durchlauf, O(n). Für
// CRC-32 ist die Lösung eindeutig: zwei verschiedene Einzelbitfehler ergeben nie dasselbe Syndrom.

var crcTab = crc32.MakeTable(crc32.IEEE)

// crcTop ordnet dem obersten Byte eines Tabelleneintrags den Index zu (für CRC-32 eindeutig).
var crcTop = func() (t [256]byte) {
	for i := 0; i < 256; i++ {
		t[crcTab[i]>>24] = byte(i)
	}
	return
}()

// crcSingleBit sucht in data das eine Bit, dessen Kippen die Prüfsumme stored ergibt. inCRC: die
// gespeicherte Prüfsumme selbst hat das gekippte Bit (Daten heil).
func crcSingleBit(data []byte, stored uint32) (pos int, bit uint, inCRC, ok bool) {
	s := crc32.Checksum(data, crcTab) ^ stored
	if s == 0 {
		return 0, 0, false, false
	}
	if bits.OnesCount32(s) == 1 {
		return 0, 0, true, true
	}
	d := s
	for p := len(data) - 1; p >= 0; p-- {
		for j := uint(0); j < 8; j++ {
			if d == crcTab[1<<j] {
				return p, j, false, true
			}
		}
		// ein Nullbyte rückwärts: d = tab[x] ^ (vorher >> 8), x = unterstes Byte von vorher
		x := crcTop[d>>24]
		d = (d^crcTab[x])<<8 | uint32(x)
	}
	return 0, 0, false, false
}

// fixSingleBit korrigiert data an Ort und Stelle, wenn genau ein gekipptes Bit die Abweichung erklärt.
// Liefert die Bitstelle (Byte·8+Bit) oder -1; crcOnly: nur die gespeicherte Prüfsumme war falsch.
func fixSingleBit(data []byte, stored uint32) (at int, crcOnly bool) {
	p, j, inCRC, ok := crcSingleBit(data, stored)
	switch {
	case !ok:
		return -1, false
	case inCRC:
		return -1, true
	}
	data[p] ^= 1 << j
	if crc32.Checksum(data, crcTab) != stored { // Gegenprobe
		data[p] ^= 1 << j
		return -1, false
	}
	return p*8 + int(j), false
}
