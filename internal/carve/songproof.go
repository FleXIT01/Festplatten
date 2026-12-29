package carve

// Belege, dass zwei Rahmen wirklich aufeinander folgen – für Musik ohne Nummer je Rahmen.

// mpegSide liest aus einem Layer-III-Rahmen, wie weit vor ihm seine Tondaten beginnen (back), wie viele Byte sie lang
// sind (data) und wie viel Platz der Rahmen dafür mitbringt (room).
func mpegSide(b []byte, size int) (back, data, room int, ok bool) {
	if len(b) < 4+2+32 || b[1]>>1&3 != 1 {
		return 0, 0, 0, false
	}
	at := 4
	if b[1]&1 == 0 { // Prüfsumme hinter dem Kopf
		at += 2
	}
	br := bitReader{b: b, pos: at * 8}
	v1, chans := b[1]>>3&3 == 3, 2
	if b[3]>>6 == 3 {
		chans = 1
	}
	side, granules, skip := 17, 1, 63-12
	if v1 {
		side, granules, skip = 32, 2, 59-12
		back = int(br.read(9))
		br.read(map[int]int{1: 5, 2: 3}[chans] + 4*chans)
	} else {
		back = int(br.read(8))
		br.read(chans)
	}
	if chans == 1 {
		side = map[bool]int{true: 17, false: 9}[v1]
	}
	bits := 0
	for i := 0; i < granules*chans; i++ {
		bits += int(br.read(12))
		br.pos += skip
	}
	return back, (bits + 7) / 8, size - at - side, !br.bad
}

// mpegSlack: So viele Byte bleiben zwischen den Tondaten des Rahmens a und denen des nächsten Rahmens b ungenutzt.
// Negativ: Die beiden gehören nicht zusammen. Meist ist der Wert 0 oder sehr klein.
func mpegSlack(a []byte, sizeA int, b []byte, sizeB int) (int, bool) {
	backA, dataA, room, ok := mpegSide(a, sizeA)
	backB, _, _, ok2 := mpegSide(b, sizeB)
	return backA + room - dataA - backB, ok && ok2
}

// ac3Intact prüft die Prüfsumme eines ganzen AC-3- oder E-AC-3-Rahmens: Über alles hinter dem Erkennungswort gerechnet
// kommt null heraus.
func ac3Intact(b []byte) bool {
	crc := uint16(0)
	for _, c := range b[2:] {
		crc ^= uint16(c) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return crc == 0
}
