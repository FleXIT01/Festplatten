package carve

// MPEG-Programmstrom (.mpg, .vob): eine Folge von Packs (00 00 01 BA), darin Pakete mit Längenangabe.
// Die Länge reicht bis zur Ende-Kennung oder so weit, wie Pack und Paket lückenlos folgen.

import "bytes"

// peeker liest in großen Stücken und gibt kleine Ausschnitte heraus.
type peeker struct {
	r    Reader
	base int64
	b    []byte
}

// at liefert höchstens n Bytes ab pos (am Ende der Quelle weniger).
func (w *peeker) at(pos int64, n int) []byte {
	if pos < w.base || pos+int64(n) > w.base+int64(len(w.b)) {
		w.base, w.b = pos, rd(w.r, pos, 1<<20)
	}
	b := w.b[pos-w.base:]
	if len(b) > n {
		b = b[:n]
	}
	return b
}

// psPack prüft den Kopf eines Packs: Länge (samt Füllbytes) und Systemzeit in 90-kHz-Takten.
func psPack(b []byte) (size int64, clock uint64, ok bool) {
	if len(b) < 14 || !bytes.Equal(b[:4], []byte{0, 0, 1, 0xBA}) {
		return 0, 0, false
	}
	switch {
	case b[4]&0xC4 == 0x44 && b[6]&4 != 0 && b[8]&4 != 0 && b[9]&1 != 0 && b[12]&3 == 3: // MPEG-2
		clock = uint64(b[4]>>3&7)<<30 | uint64(b[4]&3)<<28 | uint64(b[5])<<20 | uint64(b[6]>>3)<<15 | uint64(b[6]&3)<<13 | uint64(b[7])<<5 | uint64(b[8]>>3)
		return 14 + int64(b[13]&7), clock, true
	case b[4]&0xF1 == 0x21 && b[6]&1 != 0 && b[8]&1 != 0 && b[9]&0x80 != 0 && b[11]&1 != 0: // MPEG-1
		clock = uint64(b[4]>>1&7)<<30 | uint64(b[5])<<22 | uint64(b[6]>>1)<<15 | uint64(b[7])<<7 | uint64(b[8]>>1)
		return 12, clock, true
	}
	return 0, 0, false
}

// psStream sammelt beim Durchgehen, was für die Entscheidung zählt.
type psStream struct {
	packs, media, seen int
	nav                bool // DVD: Steuerpakete gleich am Anfang
	clock              uint64
}

// element liefert die Länge des Elements an pos; 0 = hier endet die Datei.
func (s *psStream) element(w *peeker, pos int64) int64 {
	b := w.at(pos, 32)
	if len(b) < 4 || b[0] != 0 || b[1] != 0 || b[2] != 1 {
		return 0
	}
	switch id := b[3]; {
	case id == 0xBA:
		size, clock, ok := psPack(b)
		if !ok {
			return 0
		}
		// Läuft die Uhr zurück und folgt wieder ein Systemkopf, beginnt hier eine neue Aufnahme.
		if s.packs > 0 && clock+90000 < s.clock && bytes.Equal(w.at(pos+size, 4), []byte{0, 0, 1, 0xBB}) {
			return 0
		}
		s.packs, s.clock = s.packs+1, clock
		return size
	case id >= 0xBB && len(b) >= 6:
		if id == 0xBD || id >= 0xC0 && id <= 0xEF {
			s.media++
		}
		s.nav = s.nav || id == 0xBF && s.seen < 32
		return 6 + (int64(b[4])<<8 | int64(b[5]))
	}
	return 0
}

func mpegPSLen(r Reader, off, max int64) (int64, string) {
	if _, _, ok := psPack(rd(r, off, 14)); !ok {
		return 0, ""
	}
	w := &peeker{r: r}
	var s psStream
	var n int64
	for n+4 <= max {
		if b := w.at(off+n, 4); len(b) == 4 && bytes.Equal(b, []byte{0, 0, 1, 0xB9}) {
			n += 4 // Ende-Kennung
			break
		}
		size := s.element(w, off+n)
		if size == 0 || n+size > max {
			break
		}
		n += size
		s.seen++
	}
	if s.packs < 2 || s.media == 0 {
		return 0, ""
	}
	if s.nav {
		return n, "vob"
	}
	return n, "mpg"
}
