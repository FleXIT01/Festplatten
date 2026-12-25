package carve

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/jpeg"
	"io"
	"os"
)

// checkHealth prüft eine geschriebene Datei auf Unversehrtheit und liefert "heil", "beschädigt", "teilweise" oder ""
// (nicht prüfbar).
func checkHealth(path, ext string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	if h := quickHealth(f, st.Size(), ext); h != "" {
		return h
	}
	return fullHealth(f, st.Size(), ext)
}

// quickHealth erkennt unversehrte Bilder ohne sie auszurechnen; "" heißt: genau prüfen.
func quickHealth(f io.ReaderAt, size int64, ext string) string {
	intact := map[string]func([]byte) bool{"jpg": intactJPEG, "png": intactPNG}[ext]
	if intact == nil || size > 64<<20 {
		return ""
	}
	var b []byte
	if m, ok := f.(memFile); ok {
		b = m
	} else {
		b = make([]byte, size)
		if n, _ := f.ReadAt(b, 0); int64(n) != size {
			return ""
		}
	}
	if intact(b) {
		return "heil"
	}
	return ""
}

// memFile ist eine Datei, die ganz im Speicher liegt.
type memFile []byte

func (m memFile) ReadAt(p []byte, off int64) (int, error) { return bytes.NewReader(m).ReadAt(p, off) }

// intactPNG: Jeder Abschnitt trägt eine Prüfsumme. Stimmen alle und ist vom Kopf bis zum Ende nichts ausgelassen, ist die
// Datei so, wie sie gespeichert wurde.
func intactPNG(b []byte) bool {
	if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return false
	}
	data := false
	for p := 8; p+12 <= len(b); {
		n := int64(binary.BigEndian.Uint32(b[p:]))
		if n > int64(len(b)-p-12) {
			return false
		}
		end := p + 8 + int(n)
		if crc32.ChecksumIEEE(b[p+4:end]) != binary.BigEndian.Uint32(b[end:]) {
			return false
		}
		typ := string(b[p+4 : p+8])
		if (p == 8) != (typ == "IHDR") {
			return false
		}
		data = data || typ == "IDAT" && n > 0
		if p = end + 4; typ == "IEND" {
			return data && p == len(b)
		}
	}
	return false
}

// fullHealth prüft vollständig. Nur für Formate, bei denen das bezahlbar ist.
func fullHealth(f io.ReaderAt, size int64, ext string) string {
	sr := io.NewSectionReader(f, 0, size)
	switch ext {
	case "jpg", "png", "gif":
		if _, _, err := image.Decode(sr); err == nil {
			return "heil"
		}
		_, _ = sr.Seek(0, io.SeekStart)
		if _, _, err := image.DecodeConfig(sr); err == nil {
			return "teilweise" // Kopf lesbar, Bilddaten unvollständig
		}
		return "beschädigt"
	case "bmp":
		return bmpHealth(sr, size)
	case "zip", "docx", "xlsx", "pptx", "odt", "ods", "jar", "apk", "epub":
		return zipHealth(f, size)
	case "gz":
		zr, err := gzip.NewReader(sr)
		if err != nil {
			return "beschädigt"
		}
		defer zr.Close()
		if _, err := io.Copy(io.Discard, zr); err != nil {
			return "teilweise"
		}
		return "heil"
	case "bz2":
		if _, err := io.Copy(io.Discard, bzip2.NewReader(sr)); err != nil {
			return "teilweise"
		}
		return "heil"
	case "pdf":
		b := make([]byte, size)
		n, _ := io.ReadFull(sr, b)
		if bytes.Contains(b[:n], []byte("%%EOF")) {
			return "heil"
		}
		return "teilweise" // kein %%EOF am Ende: abgeschnitten
	case "sqlite":
		h := make([]byte, 100)
		if _, err := io.ReadFull(sr, h); err != nil || string(h[:16]) != "SQLite format 3\x00" {
			return "beschädigt"
		}
		ps := int64(binary.BigEndian.Uint16(h[16:]))
		if ps == 1 {
			ps = 65536
		}
		if ps >= 512 && size >= int64(binary.BigEndian.Uint32(h[28:]))*ps {
			return "heil"
		}
		return "teilweise"
	}
	return ""
}

func zipHealth(f io.ReaderAt, size int64) string {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return "beschädigt"
	}
	bad := 0
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			bad++
			continue
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			bad++
		}
		rc.Close()
	}
	switch {
	case bad == 0:
		return "heil"
	case bad < len(zr.File):
		return "teilweise"
	}
	return "beschädigt"
}

// bmpHealth: BMP hat keine Prüfsummen; geprüft wird, ob die Bildpunkte vollständig da sind.
func bmpHealth(r io.Reader, size int64) string {
	h := make([]byte, 34)
	if _, err := io.ReadFull(r, h); err != nil {
		return "beschädigt"
	}
	le := binary.LittleEndian
	var w, ht, bpp, comp int64
	if le.Uint32(h[14:]) == 12 {
		w, ht, bpp = int64(le.Uint16(h[18:])), int64(le.Uint16(h[20:])), int64(le.Uint16(h[24:]))
	} else {
		w, ht, bpp = int64(int32(le.Uint32(h[18:]))), int64(int32(le.Uint32(h[22:]))), int64(le.Uint16(h[28:]))
		comp = int64(le.Uint32(h[30:]))
	}
	if ht < 0 {
		ht = -ht // von oben nach unten gespeichert
	}
	if w <= 0 || ht == 0 || bpp > 64 {
		return "beschädigt"
	}
	if comp != 0 && comp != 3 && comp != 6 || bpp == 0 {
		return "" // komprimiert: nicht prüfbar
	}
	if row := (w*bpp + 31) / 32 * 4; row > size || int64(le.Uint32(h[10:]))+row*ht > size {
		return "teilweise"
	}
	return "heil"
}

// intactJPEG: Die Bilddaten sind lückenlos gültig und enden genau nach dem letzten Bildblock. Dann nimmt sie auch der
// vollständige Dekoder an, der dafür rund zehnmal so lange rechnet. Alles, wobei die beiden verschieden urteilen
// könnten, gilt hier als nicht bewiesen (false).
func intactJPEG(b []byte) bool {
	get := func(off int64, n int) []byte {
		if off >= int64(len(b)) {
			return nil
		}
		return b[off:min64(off+int64(n), int64(len(b)))]
	}
	l, err := parseJPEGHead(get)
	if err != nil || len(l.comps) != 1 && len(l.comps) != 3 {
		return false
	}
	n := 0
	for i, c := range l.comps {
		if c.h > l.comps[0].h || c.v > l.comps[0].v || !l.dc[c.dc].plain(false) || !l.ac[c.ac].plain(true) {
			return false
		}
		n += l.blocks[i]
	}
	sos := l.scan - int64(8+2*len(l.comps))
	if n > 10 || sos < 2 || b[sos] != 0xFF || b[sos+1] != 0xDA || b[sos+3] != byte(6+2*len(l.comps)) {
		return false
	}
	for i := range l.comps { // jede Komponente genau einmal; Baseline kennt nur die Tabellen 0 und 1
		if b[sos+6+int64(2*i)]&0xEE != 0 {
			return false
		}
		for k := 0; k < i; k++ {
			if b[sos+5+int64(2*i)] == b[sos+5+int64(2*k)] {
				return false
			}
		}
	}
	// Den Kopf beurteilt der vollständige Dekoder selbst: Ohne Bilddaten darf ihm nur noch deren Anfang fehlen.
	head := append(append([]byte(nil), b[:sos]...), 0xFF, 0xD9)
	if _, err := jpeg.Decode(bytes.NewReader(head)); err != jpeg.FormatError("missing SOS marker") {
		return false
	}
	return l.intact(b[l.scan:])
}

// intact prüft die Bilddaten ab b: zwischen den Neustartmarken gültige Codes für genau die erwartete Zahl von Bildblöcken,
// die Marken in Folge, am Schluss das Bildende.
func (l *jpegLayout) intact(b []byte) bool {
	var buf []byte
	for mcu, rst := 0, 0; ; rst++ {
		// Abschnitt bis zur nächsten Marke, ohne die Stopfbytes
		buf = buf[:0]
		for {
			k := bytes.IndexByte(b, 0xFF)
			if k < 0 || k+1 >= len(b) {
				return false
			}
			if b[k+1] != 0 {
				buf, b = append(buf, b[:k]...), b[k:]
				break
			}
			buf, b = append(buf, b[:k+1]...), b[k+2:]
		}
		n := l.total - mcu
		if l.ri > 0 && n > l.ri {
			n = l.ri
		}
		if !l.validRun(buf, n) {
			return false
		}
		if mcu += n; mcu == l.total {
			return b[1] == 0xD9
		}
		if b[1] != 0xD0+byte(rst&7) {
			return false
		}
		b = b[2:]
	}
}

// validRun: seg enthält genau n gültige Bildblock-Verbünde und danach höchstens Füllbits.
func (l *jpegLayout) validRun(seg []byte, n int) bool {
	size := len(seg)
	b := append(seg, make([]byte, 16)...) // der Lader ist bis zu 4 Bytes voraus und liest 8 auf einmal
	p, acc, have := 0, uint64(0), uint(0) // acc: have gültige Bits, linksbündig
	for ; n > 0; n-- {
		for ci := range l.comps {
			dc, ac := l.dc[l.comps[ci].dc], l.ac[l.comps[ci].ac]
			for left := l.blocks[ci]; left > 0; left-- {
				h := dc
				for k := 0; k < 64; {
					if have < 32 { // reicht für einen Code (16) samt Wert (11)
						if p+8 > len(b) {
							return false
						}
						acc |= binary.BigEndian.Uint64(b[p:]) >> have
						p += int(63-have) >> 3
						have |= 56
					}
					if k > 0 {
						if e := ac.skip[acc>>(64-skipBits)]; e != 0 && k+int(e>>8&0xFF) < 64 {
							acc <<= e & 0xFF
							have -= uint(e & 0xFF)
							k += int(e >> 8 & 0xFF)
							if e>>16 != 0 {
								break
							}
							continue
						}
					}
					f := h.fast[acc>>56]
					if f == 0 {
						if f = h.long(uint16(acc >> 48)); f == 0 {
							return false
						}
					}
					run, bits := int(f>>4&15), uint(f&15)
					used := uint(f>>8) + bits
					acc <<= used
					have -= used
					switch {
					case k == 0:
						if f&0xFF > 11 {
							return false
						}
						h, k = ac, 1
						continue
					case bits > 10:
						return false
					case bits > 0:
						k += run + 1
					case run == 15:
						k += 16
					default:
						run = -1
					}
					if k > 64 {
						return false
					}
					if run < 0 {
						break
					}
				}
			}
		}
	}
	return p-int(have/8) == size
}

// plain: eine widerspruchsfreie Huffman-Tabelle nur mit Werten, die in einem gewöhnlichen JPEG vorkommen.
func (h *jhuff) plain(ac bool) bool {
	room := int32(1)
	for l := 1; l <= 16; l++ {
		room <<= 1
		if h.maxcode[l] >= 0 {
			room -= h.maxcode[l] - h.mincode[l] + 1
		}
		if room < 0 {
			return false
		}
	}
	for _, v := range h.vals {
		if ac && v&15 == 0 && v != 0 && v != 0xF0 {
			return false
		}
	}
	return true
}
