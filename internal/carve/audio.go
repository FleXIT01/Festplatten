package carve

import (
	"bytes"
	"encoding/binary"
)

// Musik aus gleichartigen Rahmen: MP3/MP2, AAC (ADTS), AC-3. Jeder Rahmen nennt seine Länge, der nächste beginnt
// direkt dahinter. Mitten in der Datei kann ein Stück fehlen (unlesbare oder überschriebene Sektoren); Player
// überspringen das. Deshalb wird dahinter weitergesucht, statt die Datei dort abzuschneiden.

const (
	frameGap  = 256 << 10 // so weit wird hinter einer Schadstelle nach dem nächsten Rahmen gesucht
	frameSure = 4         // so viele Rahmen in Folge belegen, dass es wirklich weitergeht
	frameMin  = 8         // so viele braucht eine Datei ohne Vorspann
	tagPad    = 64 << 10  // Leerraum zwischen Vorspann und erstem Rahmen
)

// frameParser liefert Länge und Kennung (Verfahren, Abtastrate) des Rahmens am Anfang von b; 0 = keiner. b hat
// mindestens 8 Byte.
type frameParser func(b []byte) (size int, key uint32)

// frameScan ist das Ergebnis eines Durchlaufs.
type frameScan struct {
	end    int64 // hinter dem letzten Rahmen
	frames int
	gaps   int   // Schadstellen, hinter denen es weiterging
	clean  int64 // so weit ist es sicher diese Datei; der letzte Rahmen davor kann schon in Fremdes ragen
}

// scanFrames folgt den Rahmen ab pos bis höchstens end. want ist die Zahl der Rahmen laut Datei (0 = unbekannt).
func scanFrames(r Reader, pos, end int64, want int, parse frameParser) (s frameScan) {
	w := bytesAt{r: r, end: end}
	b := w.at(pos, 8)
	if b == nil {
		return s
	}
	_, key := parse(b)
	s.end = pos
	for key != 0 {
		if want > 0 && s.frames >= want {
			return s
		}
		if b = w.at(pos, 8); b == nil {
			return s
		}
		n, k := parse(b)
		if n == 0 || k != key {
			next := w.resync(pos, key, parse)
			if next < 0 {
				return s
			}
			s.gaps++
			pos = next
			continue
		}
		if pos+int64(n) > end {
			return s
		}
		if s.gaps == 0 {
			s.clean = pos + 1
		}
		pos += int64(n)
		s.end = pos
		s.frames++
	}
	return s
}

// resync sucht hinter einer Schadstelle bei pos, wo dieselbe Aufnahme weitergeht; -1 = gar nicht. Beginnt etwas genau
// an einem Sektor, ist es eine neue Datei: Fortsetzungen fallen nur zufällig dorthin.
func (w *bytesAt) resync(pos int64, key uint32, parse frameParser) int64 {
	for q := pos; q < pos+frameGap; q++ {
		b := w.at(q, 8)
		if b == nil {
			return -1
		}
		if q%512 == 0 && startsFile(b) {
			return -1
		}
		if b[0] != 0xFF && b[0] != 0x0B {
			continue
		}
		if _, k := parse(b); k == key && w.chain(q, key, parse) {
			if q%512 == 0 && q > pos {
				return -1
			}
			return q
		}
	}
	return -1
}

func (w *bytesAt) chain(q int64, key uint32, parse frameParser) bool {
	for i := 0; i < frameSure; i++ {
		b := w.at(q, 8)
		if b == nil {
			return false
		}
		n, k := parse(b)
		if n == 0 || k != key {
			return false
		}
		q += int64(n)
	}
	return true
}

// startsFile: Signaturen, hinter denen sicher nicht die gesuchte Aufnahme weitergeht.
func startsFile(b []byte) bool {
	for _, m := range [][]byte{[]byte("ID3"), []byte("RIFF"), []byte("OggS"), []byte("fLaC"), {0xFF, 0xD8, 0xFF},
		[]byte("PK\x03\x04"), []byte("%PDF-"), []byte("\x89PNG")} {
		if bytes.HasPrefix(b, m) {
			return true
		}
	}
	return len(b) >= 8 && string(b[4:8]) == "ftyp"
}

// bytesAt liest in großen Stücken und gibt daraus kleine heraus.
type bytesAt struct {
	r    Reader
	end  int64
	buf  []byte
	base int64
}

func (w *bytesAt) at(off int64, n int) []byte {
	if off < w.base || off+int64(n) > w.base+int64(len(w.buf)) {
		if off+int64(n) > w.end {
			return nil
		}
		w.base, w.buf = off, rd(w.r, off, int(min64(64<<10, w.end-off)))
		if len(w.buf) < n {
			return nil
		}
	}
	return w.buf[off-w.base:][:n]
}

// ---------- MP3 und MP2 ----------

var mpegRates = [3][16]int{
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},  // MPEG-1 Layer III
	{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384}, // MPEG-1 Layer II
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},      // MPEG-2 und 2.5
}

// mpegFrame: MPEG-1, 2 und 2.5, Layer II und III.
func mpegFrame(b []byte) (int, uint32) {
	if b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return 0, 0
	}
	ver, layer := b[1]>>3&3, b[1]>>1&3 // ver: 3 = MPEG-1, 2 = MPEG-2, 0 = MPEG-2.5; layer: 1 = III, 2 = II
	rate := [4]int{44100, 48000, 32000, 0}[b[2]>>2&3]
	if ver == 1 || layer == 0 || layer == 3 || rate == 0 || b[3]&3 == 2 {
		return 0, 0
	}
	table, factor := 2, 144
	if ver == 3 {
		table = int(layer) - 1
	} else if layer == 1 {
		factor = 72
	}
	switch ver {
	case 2:
		rate /= 2
	case 0:
		rate /= 4
	}
	kbit := mpegRates[table][b[2]>>4]
	if kbit == 0 {
		return 0, 0
	}
	return factor*kbit*1000/rate + int(b[2]>>1&1), 1<<16 | uint32(ver)<<8 | uint32(layer)<<4 | uint32(b[2]>>2&3)
}

// mpegCount liefert die Zahl der Rahmen, die der erste Rahmen bei pos nennt (Xing/Info oder VBRI), samt diesem
// selbst; 0 = keine Angabe. listed: Es gibt so eine Angabe überhaupt.
func mpegCount(r Reader, pos int64) (n int, listed bool) {
	b := rd(r, pos, 64)
	if len(b) < 64 {
		return 0, false
	}
	at := 36 // Lage hinter den Seitendaten: MPEG-1 Stereo
	mono := b[3]>>6 == 3
	switch v1 := b[1]>>3&3 == 3; {
	case v1 && mono, !v1 && !mono:
		at = 21
	case !v1:
		at = 13
	}
	if t := string(b[at : at+4]); t == "Xing" || t == "Info" {
		if b[at+7]&1 != 0 {
			n = int(binary.BigEndian.Uint32(b[at+8:])&0x7FFFFFF) + 1
		}
		return n, true
	}
	if string(b[36:40]) == "VBRI" {
		return int(binary.BigEndian.Uint32(b[50:])&0x7FFFFFF) + 1, true
	}
	return 0, false
}

// id3Size: Länge des Vorspanns ID3v2 am Anfang von b, 0 = keiner.
func id3Size(b []byte) int64 {
	if len(b) < 10 || string(b[:3]) != "ID3" || b[3] < 2 || b[3] > 4 || b[4] == 0xFF || (b[6]|b[7]|b[8]|b[9])&0x80 != 0 {
		return 0
	}
	n := 10 + (int64(b[6])<<21 | int64(b[7])<<14 | int64(b[8])<<7 | int64(b[9]))
	if b[5]&0x10 != 0 {
		n += 10 // Nachspann
	}
	return n
}

// mp3Len: Musik mit Vorspann ID3v2 – meist MP3, seltener AAC, FLAC oder TTA.
func mp3Len(r Reader, off, max int64) (int64, string) {
	tag := id3Size(rd(r, off, 10))
	if tag == 0 || tag >= max {
		return 0, ""
	}
	pos := off + tag
	for _, x := range []struct {
		magic, ext string
		length     func(Reader, int64, int64) (int64, string)
	}{{"fLaC", "flac", flacLen}, {"TTA1", "tta", ttaLen}} {
		if string(rd(r, pos, 4)) == x.magic {
			if l, _ := x.length(r, pos, max-tag); l > 0 {
				return tag + l, x.ext
			}
			return 0, ""
		}
	}
	first, parse := firstFrame(r, pos, off+max)
	if first < 0 {
		return 0, ""
	}
	return framesLen(r, off, first, max, 3, parse)
}

// firstFrame sucht hinter dem Vorspann den ersten Rahmen; manche Programme lassen dazwischen Platz.
func firstFrame(r Reader, pos, end int64) (int64, frameParser) {
	w := bytesAt{r: r, end: end}
	for q := pos; q < pos+tagPad; q++ {
		b := w.at(q, 8)
		if b == nil {
			break
		}
		if b[0] != 0xFF {
			continue
		}
		for _, p := range []frameParser{mpegFrame, adtsFrame} {
			if _, k := p(b); k != 0 && w.chain(q, k, p) {
				return q, p
			}
		}
	}
	return -1, nil
}

// framesLen misst eine Datei, die bei off beginnt und deren Rahmen bei first beginnen.
func framesLen(r Reader, off, first, max int64, atLeast int, parse frameParser) (int64, string) {
	b := rd(r, first, 8)
	if len(b) < 8 {
		return 0, ""
	}
	n, key := parse(b)
	if n == 0 {
		return 0, ""
	}
	want := 0
	if isMPEG := key>>16 == 1; isMPEG {
		var listed bool
		if want, listed = mpegCount(r, first); listed {
			atLeast = 3
		}
	}
	s := scanFrames(r, first, off+max, want, parse)
	if s.frames < atLeast {
		return 0, ""
	}
	return tagsEnd(r, s.end, off+max) - off, frameExt(key)
}

func frameExt(key uint32) string {
	switch key >> 16 {
	case 1:
		if key>>4&3 == 2 {
			return "mp2"
		}
		return "mp3"
	case 2:
		return "aac"
	case 3:
		return "ac3"
	}
	return "eac3"
}

// bare macht aus einem Rahmenformat ein Dateiformat ohne Vorspann. Die Kennung ist nur zwei Byte lang; deshalb zählen
// nur Sektoranfänge und mehrere Rahmen in Folge.
func bare(parse frameParser) func(Reader, int64, int64) (int64, string) {
	return func(r Reader, off, max int64) (int64, string) {
		if off%512 != 0 {
			return 0, ""
		}
		return framesLen(r, off, off, max, frameMin, parse)
	}
}

// tagsEnd rechnet Angaben hinter der Musik dazu: APEv2, dann ID3v1.
func tagsEnd(r Reader, pos, end int64) int64 {
	if h := rd(r, pos, 32); len(h) == 32 && string(h[:8]) == "APETAGEX" && h[23]&0xA0 == 0xA0 {
		if n := 32 + int64(binary.LittleEndian.Uint32(h[12:])); n < 64<<20 && pos+n <= end {
			pos += n
		}
	}
	if string(rd(r, pos, 3)) == "TAG" && pos+128 <= end {
		pos += 128
	}
	return pos
}

// ---------- AAC (ADTS) und AC-3 ----------

func adtsFrame(b []byte) (int, uint32) {
	if b[0] != 0xFF || b[1]&0xF6 != 0xF0 || b[2]>>2&15 > 12 {
		return 0, 0
	}
	n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	if n < 9 {
		return 0, 0
	}
	return n, 2<<16 | uint32(b[1]&0x0F)<<8 | uint32(b[2]&0xFC)
}

var ac3Kbit = [19]int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640}

// ac3Frame: AC-3 und E-AC-3 (Dolby Digital, Dolby Digital Plus).
func ac3Frame(b []byte) (int, uint32) {
	if b[0] != 0x0B || b[1] != 0x77 {
		return 0, 0
	}
	id := b[5] >> 3
	if id > 10 && id <= 16 {
		if b[2]>>6 == 3 || b[4]>>6 == 3 && b[4]>>4&3 == 3 {
			return 0, 0
		}
		n := (int(b[2]&7)<<8 + int(b[3]) + 1) * 2
		if n < 64 {
			return 0, 0
		}
		return n, 4<<16 | uint32(b[4]>>6)<<8 | uint32(id)
	}
	rate, code := b[4]>>6, int(b[4]&63)
	if id > 10 || rate == 3 || code >= 38 {
		return 0, 0
	}
	kbit := ac3Kbit[code/2]
	n := kbit * 4 // 48 kHz
	switch rate {
	case 1:
		n = (kbit*96000/44100 + (code & 1)) * 2
	case 2:
		n = kbit * 6
	}
	return n, 3<<16 | uint32(rate)<<8 | uint32(id)
}
