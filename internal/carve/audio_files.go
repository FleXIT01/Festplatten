package carve

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

// Musikformate, die ihre Länge selbst nennen oder aus Blöcken mit Längenangabe bestehen.

// ---------- Ogg (Vorbis, Opus, FLAC, Theora) ----------

const oggGap = 1 << 20 // so weit wird hinter einer Schadstelle nach der nächsten Seite gesucht

type oggPage struct {
	size        int64
	flags       byte
	serial, seq uint32
}

// oggAt liest die Seite bei pos; check prüft auch ihre Prüfsumme.
func oggAt(r Reader, pos int64, check bool) (p oggPage, ok bool) {
	h := rd(r, pos, 27+255)
	if len(h) < 27 || string(h[:5]) != "OggS\x00" || h[5] > 7 || len(h) < 27+int(h[26]) {
		return p, false
	}
	p = oggPage{size: 27 + int64(h[26]), flags: h[5], serial: binary.LittleEndian.Uint32(h[14:]), seq: binary.LittleEndian.Uint32(h[18:])}
	for _, n := range h[27 : 27+int(h[26])] {
		p.size += int64(n)
	}
	if check {
		b := rd(r, pos, int(p.size))
		if int64(len(b)) < p.size || !oggIntact(b) {
			return p, false
		}
	}
	return p, true
}

var oggTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for k := 0; k < 8; k++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// oggIntact prüft die Prüfsumme einer Seite; ihr eigenes Feld zählt dabei als Null.
func oggIntact(b []byte) bool {
	crc := uint32(0)
	for i, c := range b {
		if i >= 22 && i < 26 {
			c = 0
		}
		crc = crc<<8 ^ oggTable[byte(crc>>24)^c]
	}
	return crc == binary.LittleEndian.Uint32(b[22:])
}

// oggLen folgt den Seiten, bis jeder Strom sein Ende gemeldet hat. Hinter einer Schadstelle geht es mit der nächsten
// Seite desselben Stroms weiter; Strom- und Seitennummer verhindern, dass eine andere Datei angehängt wird.
func oggLen(r Reader, off, max int64) (int64, string) {
	s := scanOgg(r, off, max)
	if s.pages < 2 {
		return 0, ""
	}
	return s.end - off, oggKind(rd(r, off, 128))
}

type oggScan struct {
	end    int64
	pages  int
	gaps   int
	clean  int64 // so weit ist es sicher diese Datei; die letzte Seite davor kann schon in Fremdes ragen
	closed bool  // jeder Strom ist zu Ende
}

func scanOgg(r Reader, off, max int64) (s oggScan) {
	last := map[uint32]uint32{} // Strom → letzte Seitennummer
	open, body := 0, false
	pos := off
	s.end = off
	for pos-off < max {
		p, ok := oggAt(r, pos, false)
		if ok && p.flags&2 != 0 && body {
			return s // neue Datei
		}
		if _, known := last[p.serial]; !ok || p.flags&2 == 0 && !known {
			if pos = oggNext(r, pos, min64(pos+oggGap, off+max), last); pos < 0 {
				return s
			}
			s.gaps++
			continue
		}
		if p.flags&2 != 0 {
			open++
		} else {
			body = true
		}
		if pos+p.size-off > max {
			return s
		}
		last[p.serial] = p.seq
		if s.gaps == 0 {
			s.clean = pos + 1
		}
		pos += p.size
		s.end = pos
		s.pages++
		if p.flags&4 != 0 {
			if open--; open <= 0 {
				s.closed = true
				return s
			}
		}
	}
	return s
}

// oggNext sucht die nächste unversehrte Seite eines der bekannten Ströme; -1 = keine.
func oggNext(r Reader, pos, end int64, last map[uint32]uint32) int64 {
	for pos++; pos < end; {
		b := rd(r, pos, int(min64(64<<10, end-pos)))
		i := bytes.Index(b, []byte("OggS"))
		if i < 0 {
			if len(b) < 8 {
				return -1
			}
			pos += int64(len(b)) - 3
			continue
		}
		pos += int64(i)
		if p, ok := oggAt(r, pos, true); ok {
			if seq, known := last[p.serial]; known && p.flags&2 == 0 && p.seq > seq {
				return pos
			}
			if p.flags&2 != 0 {
				return -1
			}
		}
		pos++
	}
	return -1
}

func oggKind(b []byte) string {
	switch {
	case bytes.Contains(b, []byte("OpusHead")):
		return "opus"
	case bytes.Contains(b, []byte("\x80theora")):
		return "ogv"
	case bytes.Contains(b, []byte("Speex   ")):
		return "spx"
	case bytes.Contains(b, []byte("\x7fFLAC")):
		return "oga"
	}
	return ""
}

// ---------- Windows Media ----------

var (
	asfData  = []byte{0x36, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}
	asfFile  = []byte{0xA1, 0xDC, 0xAB, 0x8C, 0x47, 0xA9, 0xCF, 0x11, 0x8E, 0xE4, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}
	asfAudio = []byte{0x40, 0x9E, 0x69, 0xF8, 0x4D, 0x5B, 0xCF, 0x11, 0xA8, 0xFD, 0x00, 0x80, 0x5F, 0x5C, 0x44, 0x2B}
	asfVideo = []byte{0xC0, 0xEF, 0x19, 0xBC, 0x4D, 0x5B, 0xCF, 0x11, 0xA8, 0xFD, 0x00, 0x80, 0x5F, 0x5C, 0x44, 0x2B}
)

// asfLen: WMA, WMV, ASF. Die Dateigröße steht im Kopf; fehlt sie (Mitschnitt), zählt der Datenteil.
func asfLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 30)
	if len(h) < 30 {
		return 0, ""
	}
	head := num64(h[16:])
	if head < 54 || head > 16<<20 || head > max {
		return 0, ""
	}
	h = rd(r, off, int(head))
	if int64(len(h)) < head {
		return 0, ""
	}
	kind := "wmv"
	if bytes.Contains(h, asfAudio) && !bytes.Contains(h, asfVideo) {
		kind = "wma"
	}
	d := rd(r, off+head, 24)
	if len(d) < 24 || !bytes.Equal(d[:16], asfData) {
		return 0, ""
	}
	data := num64(d[16:])
	total := int64(0)
	if i := bytes.Index(h, asfFile); i >= 0 && i+48 <= len(h) {
		total = num64(h[i+40:])
	}
	if total < head+50 || data > 0 && total < head+data {
		total = head + data
	}
	if total <= head+50 || total > max {
		return 0, ""
	}
	return total, kind
}

// num64 liest eine Länge; was nicht in int64 passt, ist Unsinn und wird negativ.
func num64(b []byte) int64 { return int64(binary.LittleEndian.Uint64(b)) }

// ---------- WavPack, TTA, Monkey's Audio, Musepack ----------

func wavpackLen(r Reader, off, max int64) (int64, string) {
	pos := off
	for pos-off < max {
		h := rd(r, pos, 32)
		if len(h) < 32 || string(h[:4]) != "wvpk" || h[9] != 4 {
			break
		}
		first := binary.LittleEndian.Uint32(h[16:]) == 0 && h[25]&8 != 0 // Anfang einer Aufnahme
		n := int64(binary.LittleEndian.Uint32(h[4:])) + 8
		if n < 32 || pos+n-off > max || first && pos > off && pos%512 == 0 {
			break
		}
		pos += n
	}
	if pos == off {
		return 0, ""
	}
	return tagsEnd(r, pos, off+max) - off, ""
}

// ttaLen: Kopf mit Prüfsumme, dann die Länge jedes Rahmens, dann die Rahmen.
func ttaLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 22)
	if len(h) < 22 || crc32.ChecksumIEEE(h[:18]) != binary.LittleEndian.Uint32(h[18:]) {
		return 0, ""
	}
	per := int64(binary.LittleEndian.Uint32(h[10:])) * 256 / 245
	if per <= 0 {
		return 0, ""
	}
	n := (int64(binary.LittleEndian.Uint32(h[14:])) + per - 1) / per
	if n <= 0 || n > 16<<20 {
		return 0, ""
	}
	t := rd(r, off+22, int(4*n+4))
	if int64(len(t)) < 4*n+4 || crc32.ChecksumIEEE(t[:4*n]) != binary.LittleEndian.Uint32(t[4*n:]) {
		return 0, ""
	}
	l := 22 + 4*n + 4
	for i := int64(0); i < n; i++ {
		l += int64(binary.LittleEndian.Uint32(t[4*i:]))
	}
	if l > max {
		return 0, ""
	}
	return tagsEnd(r, off+l, off+max) - off, ""
}

// apeLen: Monkey's Audio ab Version 3.98 (2003); ältere nennen ihre Länge nicht.
func apeLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 52)
	if len(h) < 52 || binary.LittleEndian.Uint16(h[4:]) < 3980 || binary.LittleEndian.Uint32(h[8:]) != 52 {
		return 0, ""
	}
	l := int64(binary.LittleEndian.Uint32(h[28:])) << 32 // obere Hälfte der Musikdaten
	for _, at := range []int{8, 12, 16, 20, 24, 32} {
		l += int64(binary.LittleEndian.Uint32(h[at:]))
	}
	if l <= 52 || l > max {
		return 0, ""
	}
	return tagsEnd(r, off+l, off+max) - off, ""
}

// mpcLen: Musepack SV8 – Pakete mit zwei Buchstaben und Länge, das letzte heißt SE.
func mpcLen(r Reader, off, max int64) (int64, string) {
	pos := off + 4
	for i := 0; pos-off < max; i++ {
		h := rd(r, pos, 12)
		if len(h) < 12 || h[0] < 'A' || h[0] > 'Z' || h[1] < 'A' || h[1] > 'Z' || i == 0 && string(h[:2]) != "SH" {
			return 0, ""
		}
		n, k := int64(0), 2
		for ; k < 11; k++ {
			n = n<<7 | int64(h[k]&0x7F)
			if h[k]&0x80 == 0 {
				break
			}
		}
		if n < int64(k+1) || n > max {
			return 0, ""
		}
		pos += n
		if string(h[:2]) == "SE" {
			if pos-off > max {
				return 0, ""
			}
			return tagsEnd(r, pos, off+max) - off, ""
		}
	}
	return 0, ""
}

// ---------- AU, CAF, DSD ----------

func auLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 24)
	if len(h) < 24 {
		return 0, ""
	}
	be := func(i int) int64 { return int64(binary.BigEndian.Uint32(h[i:])) }
	start, size, enc, rate, ch := be(4), be(8), be(12), be(16), be(20)
	if start < 24 || start > 1<<20 || size == 0 || size == 0xFFFFFFFF || enc < 1 || enc > 27 || rate < 1000 || rate > 768000 ||
		ch < 1 || ch > 32 || start+size > max {
		return 0, ""
	}
	return start + size, ""
}

var cafChunks = map[string]bool{"desc": true, "data": true, "kuki": true, "strg": true, "free": true, "pakt": true, "mark": true,
	"regn": true, "inst": true, "MIDI": true, "midi": true, "ovvw": true, "peak": true, "edct": true, "info": true, "umid": true,
	"uuid": true, "chan": true, "ldat": true}

func cafLen(r Reader, off, max int64) (int64, string) {
	pos, data := off+8, false
	for i := 0; i < 1000 && pos-off < max; i++ {
		h := rd(r, pos, 12)
		if len(h) < 12 || !cafChunks[string(h[:4])] || i == 0 && string(h[:4]) != "desc" {
			break
		}
		n := int64(binary.BigEndian.Uint64(h[4:]))
		if n < 0 || n > max-(pos-off)-12 {
			return 0, "" // „bis zum Dateiende“ oder Unsinn
		}
		data = data || string(h[:4]) == "data"
		pos += 12 + n
	}
	if !data {
		return 0, ""
	}
	return pos - off, ""
}

// dsfLen: DSD-Musik von Sony (Super Audio CD).
func dsfLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 32)
	if len(h) < 32 || num64(h[4:]) != 28 || string(h[28:32]) != "fmt " {
		return 0, ""
	}
	l := num64(h[12:])
	if l < 92 || l > max {
		return 0, ""
	}
	return l, ""
}

// dffLen: DSD-Musik von Philips.
func dffLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 16)
	if len(h) < 16 || string(h[12:16]) != "DSD " {
		return 0, ""
	}
	l := int64(binary.BigEndian.Uint64(h[4:]))
	if l < 16 || l > max-12 {
		return 0, ""
	}
	return 12 + l + l&1, ""
}

// rf64Len: WAV über 4 GB; die echte Länge steht im ersten Abschnitt.
func rf64Len(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 28)
	if len(h) < 28 || string(h[8:16]) != "WAVEds64" {
		return 0, ""
	}
	l := num64(h[20:])
	if l < 28 || l > max-8 {
		return 0, ""
	}
	return l + 8, ""
}
