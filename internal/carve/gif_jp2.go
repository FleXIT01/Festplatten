package carve

import "encoding/binary"

// gifLen folgt den Abschnitten eines GIF bis zum Schlusszeichen. Nur nach „00 3B“ zu suchen schnitt Bilder ab: Die
// beiden Bytes kommen auch mitten in den Bilddaten vor.
func gifLen(r Reader, off, max int64) (int64, string) {
	w := bytesAt{r: r, end: off + max}
	h := w.at(off, 13)
	if h == nil {
		return 0, ""
	}
	table := func(flags byte) int64 {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (flags&7 + 1)
	}
	pos := off + 13 + table(h[10])
	images := 0
	blocks := func() bool { // Folge von Längenbyte und Daten, bis die Länge 0 ist
		for {
			b := w.at(pos, 1)
			if b == nil {
				return false
			}
			n := int64(b[0])
			pos += 1 + n
			if n == 0 {
				return true
			}
		}
	}
	for {
		b := w.at(pos, 1)
		if b == nil {
			break
		}
		if b[0] == 0x3B {
			if images == 0 {
				return 0, ""
			}
			return pos + 1 - off, ""
		}
		ok := false
		switch b[0] {
		case 0x21: // Erweiterung
			pos += 2
			ok = blocks()
		case 0x2C: // Bild
			if d := w.at(pos, 10); d != nil {
				pos += 11 + table(d[9])
				images++
				ok = blocks()
			}
		}
		if !ok {
			break
		}
	}
	if images == 0 {
		return 0, ""
	}
	if n := scanFor(r, pos, min64(off+max-pos, 32<<20), []byte{0x00, 0x3B}, false, nil); n > 0 { // beschädigt: Ende suchen
		return pos + n - off, ""
	}
	return 0, ""
}

// jp2Len: JPEG 2000 besteht aus Kästen mit Länge; nur der letzte (das Bild) darf „bis zum Dateiende“ heißen.
func jp2Len(r Reader, off, max int64) (int64, string) {
	pos := off
	for i := 0; i < 1000; i++ {
		h := rd(r, pos, 16)
		if len(h) < 16 || !boxName(h[4:8]) {
			break
		}
		n := int64(binary.BigEndian.Uint32(h))
		head := int64(8)
		if n == 1 {
			n, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		image := string(h[4:8]) == "jp2c"
		if n == 0 {
			if !image {
				return 0, ""
			}
			l := j2kLen(r, pos+head, off+max)
			if l <= 0 {
				return streamToNext(r, off, max, "jp2")
			}
			return pos + head + l - off, "jp2"
		}
		if n < head || pos+n-off > max {
			return 0, ""
		}
		if pos += n; image {
			if next := rd(r, pos, 8); len(next) < 8 || !boxName(next[4:8]) {
				return pos - off, "jp2"
			}
		}
	}
	return 0, ""
}

func boxName(b []byte) bool {
	for _, c := range b {
		if c != ' ' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// j2kLen folgt dem Bild: Kopfabschnitte, dann Kacheln mit Länge, dann das Endezeichen.
func j2kLen(r Reader, start, end int64) int64 {
	if b := rd(r, start, 2); len(b) < 2 || b[0] != 0xFF || b[1] != 0x4F {
		return 0
	}
	for pos := start + 2; pos < end; {
		h := rd(r, pos, 12)
		if len(h) < 2 || h[0] != 0xFF {
			return 0
		}
		if h[1] == 0xD9 {
			return pos + 2 - start
		}
		if len(h) < 12 {
			return 0
		}
		n := int64(binary.BigEndian.Uint16(h[2:])) + 2
		if h[1] == 0x90 { // Kachel
			if n = int64(binary.BigEndian.Uint32(h[6:])); n == 0 { // bis zum Endezeichen
				l := scanFor(r, pos, end-pos, []byte{0xFF, 0xD9}, false, nil)
				if l <= 0 {
					return 0
				}
				return pos + l - start
			}
		}
		if n < 4 {
			return 0
		}
		pos += n
	}
	return 0
}
