// Package carve stellt Dateien anhand ihrer Signaturen wieder her
// (File Carving), auch ohne Dateisystem. Für die meisten Formate wird die
// exakte Länge durch Parsen der Dateistruktur ermittelt.
package carve

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"io"

	"github.com/flexit01/festplatten/internal/num"
)

// Reader liest zufällig aus der Quelle.
type Reader interface {
	ReadAt(p []byte, off int64) (int, error)
}

// Format beschreibt einen Dateityp.
type Format struct {
	Ext     string
	Name    string
	Group   string
	Magic   []byte
	MagicAt int // Offset der Signatur innerhalb der Datei
	Max     int64
	// Length ermittelt die Dateilänge ab off (0 = ungültig/Fehlalarm).
	Length func(r Reader, off int64, max int64) (int64, string)
}

func rd(r Reader, off int64, n int) []byte {
	b := make([]byte, n)
	k, _ := r.ReadAt(b, off)
	return b[:k]
}

// view ist rd ohne Kopie, wenn die Daten in einem Suchblock liegen. Gilt nur, solange dieser Fund ausgewertet wird.
func view(r Reader, off int64, n int) []byte {
	if c, ok := r.(*cacheReader); ok {
		if b := c.block(off); len(b) >= n {
			return b[:n]
		}
	}
	return rd(r, off, n)
}

// scanFor sucht eine Endmarkierung innerhalb von max Bytes.
// lastIndex liefert dasselbe wie bytes.LastIndex, sucht aber vorwärts mit
// bytes.Index: das ist in Go per SIMD um ein Vielfaches schneller als das
// Rabin-Karp-Verfahren von LastIndex (Marker kommen selten vor).
func lastIndex(b, sep []byte) int {
	last := -1
	for from := 0; from <= len(b)-len(sep); {
		i := bytes.Index(b[from:], sep)
		if i < 0 {
			break
		}
		last = from + i
		from = last + 1
	}
	return last
}

func scanFor(r Reader, off, max int64, marker []byte, last bool, stopAt []byte) int64 {
	const chunk = 1 << 20
	var found int64 = -1
	ov := int64(len(marker) + len(stopAt))
	for pos := off; pos < off+max; pos += chunk - ov {
		n := int64(chunk)
		if pos+n > off+max {
			n = off + max - pos
		}
		b := rd(r, pos, int(n))
		if len(b) == 0 {
			break
		}
		start := 0
		if pos == off {
			start = 1
		}
		if stopAt != nil {
			if i := bytes.Index(b[start:], stopAt); i >= 0 {
				b = b[:start+i]
				if j := lastIndex(b, marker); j >= 0 {
					return pos + int64(j) + int64(len(marker)) - off
				}
				if found >= 0 {
					return found
				}
				return 0
			}
		}
		if last {
			if j := lastIndex(b, marker); j >= 0 {
				found = pos + int64(j) + int64(len(marker)) - off
			}
		} else if j := bytes.Index(b[start:], marker); j >= 0 {
			return pos + int64(start+j) + int64(len(marker)) - off
		}
		if int64(len(b)) < n {
			break
		}
	}
	if found > 0 {
		return found
	}
	return 0
}

// ---------- Format-Parser ----------

func jpegLen(r Reader, off, max int64) (int64, string) {
	n, _ := jpegScan(r, off, max)
	return n, ""
}

// jpegScan liefert die Länge eines JPEG und ob es mit EOI (FFD9) endet. Ohne EOI endet es dort,
// wo die Entropiedaten erkennbar aufhören: an einer Markierung, die mitten im Bild nicht
// vorkommen darf (etwa der Anfang der nächsten Datei), oder vor einem leeren MiB.
// Das abgeschnittene Bild wird so trotzdem gerettet, ohne bis zu 100 MB weiterzulesen
// und ohne die folgende Datei zu verschlucken.
func jpegScan(r Reader, off, max int64) (int64, bool) {
	// Segmente bis SOS laufen, dann nach EOI (FFD9) suchen
	pos := off + 2
	for i := 0; i < 1000; i++ {
		h := rd(r, pos, 4)
		if len(h) < 4 || h[0] != 0xFF {
			return 0, false
		}
		m := h[1]
		if m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			pos += 2
			continue
		}
		l := int64(binary.BigEndian.Uint16(h[2:]))
		if l < 2 {
			return 0, false
		}
		if m == 0xDA { // Start of Scan
			pos += 2 + l
			break
		}
		pos += 2 + l
		if pos-off > max {
			return 0, false
		}
	}
	// Entropiedaten: FFD9 suchen, FF00 und RSTn überspringen
	const chunk = 1 << 20
	var prev []byte
	for p := pos; p < off+max; p += chunk - 1 {
		b := view(r, p, chunk)
		if len(b) < 2 {
			break
		}
		if len(b) == chunk && allZero(b) {
			// dahinter nur noch leerer Bereich: bei den letzten Bilddaten enden
			end := p
			if prev != nil {
				end = p - chunk + 1 + int64(len(bytes.TrimRight(prev, "\x00")))
			}
			return end - off, false
		}
		prev = b
		for i := 0; i+1 < len(b); i++ {
			k := bytes.IndexByte(b[i:len(b)-1], 0xFF)
			if k < 0 {
				break
			}
			i += k
			nx := b[i+1]
			if nx == 0xD9 {
				return p + int64(i) + 2 - off, true
			}
			if !jpegInScan(nx) {
				return p + int64(i) - off, false
			}
		}
	}
	return 0, false
}

// jpegInScan: darf FF nx innerhalb der Bilddaten stehen? Erlaubt sind Stopfbyte (00), Füllbytes
// (FF), Neustartmarken (D0–D7) und die Segmente zwischen den Durchgängen progressiver JPEGs.
func jpegInScan(nx byte) bool {
	switch {
	case nx == 0x00, nx == 0xFF:
		return true
	case nx >= 0xC0 && nx <= 0xCF, nx >= 0xDA && nx <= 0xEF, nx == 0xFE:
		return true
	case nx >= 0xD0 && nx <= 0xD7:
		return true
	}
	return false // u. a. FFD8: hier beginnt ein neues Bild
}

func pngLen(r Reader, off, max int64) (int64, string) {
	pos := off + 8
	for pos-off < max {
		h := rd(r, pos, 8)
		if len(h) < 8 {
			return 0, ""
		}
		l := int64(binary.BigEndian.Uint32(h))
		t := string(h[4:8])
		if l > 1<<31 || !isAlpha(h[4:8]) {
			return 0, ""
		}
		pos += 12 + l
		if t == "IEND" {
			return pos - off, ""
		}
	}
	return 0, ""
}

func isAlpha(b []byte) bool {
	for _, c := range b {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func gifLen(r Reader, off, max int64) (int64, string) {
	n := scanFor(r, off, max, []byte{0x00, 0x3B}, false, nil)
	return n, ""
}

// pdfLen sucht das Ende eines PDF: das erste „%%EOF“, auf das keine
// inkrementelle Aktualisierung folgt (neues Objekt „12 0 obj“, „xref“ oder
// Kommentar). Früher wurde bis zum nächsten PDF-Anfang (bis 2 GiB) weitergelesen
// und das letzte „%%EOF“ davor genommen – das kostete je PDF bis zu 2 GiB
// Lesezugriffe und schloss bei überschriebenen Altversionen fremde Daten mit ein.
func pdfLen(r Reader, off, max int64) (int64, string) {
	const chunk = 1 << 20
	eof, stopAt := []byte("%%EOF"), []byte("%PDF-")
	var n int64
	lastObj := off
	ov := int64(len(eof) + len(stopAt))
scan:
	for pos := off; pos < off+max; pos += chunk - ov {
		l := int64(chunk)
		if pos+l > off+max {
			l = off + max - pos
		}
		b := rd(r, pos, int(l))
		if len(b) == 0 {
			break
		}
		start := 0
		if pos == off {
			start = 1
		}
		lim := len(b)
		if i := bytes.Index(b[start:], stopAt); i >= 0 {
			lim = start + i
		}
		// Abgeschnittene PDF (Ende überschrieben) nicht bis 2 GiB weiterverfolgen: Ein
		// PDF enthält keine MiB Nullen am Stück und spätestens alle paar MiB ein Objekt.
		if pos > off && (allZero(b[:lim]) || pos-lastObj > pdfObjGap) {
			break
		}
		if bytes.Contains(b[:lim], []byte("obj")) {
			lastObj = pos
		}
		for from := 0; from < lim; {
			i := bytes.Index(b[from:lim], eof)
			if i < 0 {
				break
			}
			e := pos + int64(from+i+len(eof))
			from += i + 1
			if e-off <= n {
				continue // schon im vorigen Block gesehen (Überlappung)
			}
			n = e - off
			if !pdfContinues(rd(r, e, 64)) {
				break scan
			}
		}
		if lim < len(b) || int64(len(b)) < l {
			break
		}
	}
	if n == 0 {
		return 0, ""
	}
	// Zeilenende mitnehmen
	t := rd(r, off+n, 2)
	for _, c := range t {
		if c == '\r' || c == '\n' {
			n++
		} else {
			break
		}
	}
	return n, ""
}

// pdfObjGap: so weit darf ein PDF ohne „obj“ weiterlaufen (große Bild- oder
// Videoströme), bevor die Suche nach dem Ende aufgibt.
const pdfObjGap = 256 << 20

func allZero(b []byte) bool {
	for len(b) >= len(zeroBlock) {
		if !bytes.Equal(b[:len(zeroBlock)], zeroBlock[:]) {
			return false
		}
		b = b[len(zeroBlock):]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// pdfContinues meldet, ob nach einem „%%EOF“ eine inkrementelle Aktualisierung
// desselben PDF folgt.
func pdfContinues(b []byte) bool {
	i := 0
	for i < len(b) && i < 32 && (b[i] == '\r' || b[i] == '\n' || b[i] == ' ' || b[i] == '\t' || b[i] == '\f') {
		i++
	}
	b = b[i:]
	if bytes.HasPrefix(b, []byte("xref")) || (len(b) > 0 && b[0] == '%' && !bytes.HasPrefix(b, []byte("%PDF-"))) {
		return true
	}
	// „<Zahl> <Zahl> obj“
	j := 0
	for k := 0; k < 2; k++ {
		d := j
		for j < len(b) && b[j] >= '0' && b[j] <= '9' {
			j++
		}
		if j == d || j >= len(b) || (b[j] != ' ' && b[j] != '\r' && b[j] != '\n') {
			return false
		}
		for j < len(b) && (b[j] == ' ' || b[j] == '\r' || b[j] == '\n') {
			j++
		}
	}
	return bytes.HasPrefix(b[j:], []byte("obj"))
}

// zipScanEnd sucht ab from das nächste „End of Central Directory“ (Rückfall, wenn sich ein
// Eintrag nicht ablaufen lässt) und liefert dessen Ende (0: keins).
func zipScanEnd(r Reader, from, end int64) int64 {
	const chunk = 1 << 20
	sig := []byte("PK\x05\x06")
	for p := from; p < end; p += chunk - 22 {
		b := rd(r, p, chunk)
		if len(b) < 22 {
			break
		}
		if i := bytes.Index(b, sig); i >= 0 {
			e := rd(r, p+int64(i), 22)
			if len(e) < 22 {
				return 0
			}
			cl := int64(binary.LittleEndian.Uint16(e[20:]))
			return p + int64(i) + 22 + cl
		}
	}
	return 0
}

func zipKind(b []byte) string {
	switch {
	case bytes.Contains(b, []byte("word/")):
		return "docx"
	case bytes.Contains(b, []byte("xl/")):
		return "xlsx"
	case bytes.Contains(b, []byte("ppt/")):
		return "pptx"
	case bytes.Contains(b, []byte("mimetypeapplication/vnd.oasis.opendocument.text")):
		return "odt"
	case bytes.Contains(b, []byte("mimetypeapplication/vnd.oasis.opendocument.spreadsheet")):
		return "ods"
	case bytes.Contains(b, []byte("META-INF/MANIFEST.MF")):
		return "jar"
	case bytes.Contains(b, []byte("AndroidManifest.xml")):
		return "apk"
	case bytes.Contains(b, []byte("mimetypeapplication/epub+zip")):
		return "epub"
	}
	return ""
}

func riffLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 12)
	if len(h) < 12 {
		return 0, ""
	}
	l := int64(binary.LittleEndian.Uint32(h[4:])) + 8
	kind := ""
	switch string(h[8:12]) {
	case "WAVE":
		kind = "wav"
	case "AVI ":
		kind = "avi"
	case "WEBP":
		kind = "webp"
	default:
		return 0, ""
	}
	if l > max || l < 12 {
		return 0, ""
	}
	return l, kind
}

func bmpLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 30)
	if len(h) < 30 {
		return 0, ""
	}
	l := int64(binary.LittleEndian.Uint32(h[2:]))
	dataOff := binary.LittleEndian.Uint32(h[10:])
	hdr := binary.LittleEndian.Uint32(h[14:])
	if binary.LittleEndian.Uint32(h[6:]) != 0 || l < 54 || l > max || dataOff >= uint32(l) || (hdr != 40 && hdr != 108 && hdr != 124 && hdr != 12) {
		return 0, ""
	}
	return l, ""
}

func isoBMFFLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 12)
	if len(h) < 12 {
		return 0, ""
	}
	kind := ""
	brand := string(h[8:12])
	switch brand {
	case "heic", "heix", "mif1", "msf1":
		kind = "heic"
	case "qt  ":
		kind = "mov"
	case "M4A ", "M4B ":
		kind = "m4a"
	case "3gp4", "3gp5", "3gp6", "3g2a":
		kind = "3gp"
	case "crx ":
		kind = "cr3"
	case "avif":
		kind = "avif"
	}
	pos := off
	valid := map[string]bool{"ftyp": true, "moov": true, "mdat": true, "free": true, "skip": true, "wide": true, "uuid": true, "meta": true,
		"pnot": true, "PICT": true, "moof": true, "mfra": true, "sidx": true, "styp": true, "pdin": true, "iinf": true, "iloc": true, "idat": true, "emsg": true, "prft": true}
	for i := 0; i < 10000 && pos-off < max; i++ {
		b := rd(r, pos, 16)
		if len(b) < 8 {
			break
		}
		sz := int64(binary.BigEndian.Uint32(b))
		typ := string(b[4:8])
		if !valid[typ] {
			break
		}
		if sz == 1 && len(b) >= 16 {
			sz = int64(binary.BigEndian.Uint64(b[8:]))
		}
		if sz == 0 {
			return 0, kind // bis Dateiende – unbekannt
		}
		if sz < 8 {
			break
		}
		pos += sz
	}
	if pos-off <= 12 || pos-off > max {
		return 0, ""
	}
	return pos - off, kind
}

func sqliteLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 100)
	if len(h) < 100 {
		return 0, ""
	}
	ps := int64(binary.BigEndian.Uint16(h[16:]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		return 0, ""
	}
	pages := int64(binary.BigEndian.Uint32(h[28:]))
	l := ps * pages
	if pages == 0 || l > max {
		return 0, ""
	}
	return l, ""
}

func sevenZLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 32)
	if len(h) < 32 {
		return 0, ""
	}
	nho := int64(binary.LittleEndian.Uint64(h[12:]))
	nhs := int64(binary.LittleEndian.Uint64(h[20:]))
	l := 32 + nho + nhs
	if nho < 0 || nhs <= 0 || l > max {
		return 0, ""
	}
	return l, ""
}

type countReader struct {
	r   Reader
	pos int64
	end int64
}

func (c *countReader) Read(p []byte) (int, error) {
	if c.pos >= c.end {
		return 0, io.EOF
	}
	if int64(len(p)) > c.end-c.pos {
		p = p[:c.end-c.pos]
	}
	n, err := c.r.ReadAt(p, c.pos)
	c.pos += int64(n)
	if n > 0 {
		return n, nil
	}
	if err == nil {
		err = io.EOF
	}
	return n, err
}

// gzipLen dekomprimiert, um das exakte Ende zu finden.
func gzipLen(r Reader, off, max int64) (int64, string) {
	cr := &countReader{r: r, pos: off, end: off + max}
	br := &byteCounter{r: cr}
	zr, err := gzip.NewReader(br)
	if err != nil {
		return 0, ""
	}
	zr.Multistream(false)
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return 0, ""
	}
	return br.n, ""
}

// byteCounter zählt genau die vom Dekompressor konsumierten Bytes.
type byteCounter struct {
	r io.Reader
	n int64
}

func (b *byteCounter) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.n += int64(n)
	return n, err
}

func (b *byteCounter) ReadByte() (byte, error) {
	var one [1]byte
	n, err := b.r.Read(one[:])
	if n == 1 {
		b.n++
		return one[0], nil
	}
	if err == nil {
		err = io.EOF
	}
	return 0, err
}

var _ flate.Reader = (*byteCounter)(nil)

func peLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 64)
	if len(h) < 64 {
		return 0, ""
	}
	pe := int64(binary.LittleEndian.Uint32(h[60:]))
	if pe < 64 || pe > 4096 {
		return 0, ""
	}
	p := rd(r, off+pe, 24)
	if len(p) < 24 || string(p[:4]) != "PE\x00\x00" {
		return 0, ""
	}
	nsec := int(binary.LittleEndian.Uint16(p[6:]))
	optSize := int64(binary.LittleEndian.Uint16(p[20:]))
	chars := binary.LittleEndian.Uint16(p[22:])
	kind := "exe"
	if chars&0x2000 != 0 {
		kind = "dll"
	}
	if nsec == 0 || nsec > 96 {
		return 0, ""
	}
	st := off + pe + 24 + optSize
	sec := rd(r, st, 40*nsec)
	var end int64
	for i := 0; i < nsec && 40*i+40 <= len(sec); i++ {
		s := sec[40*i:]
		ptr := int64(binary.LittleEndian.Uint32(s[20:]))
		sz := int64(binary.LittleEndian.Uint32(s[16:]))
		if ptr+sz > end {
			end = ptr + sz
		}
	}
	// Signatur/Overlay (Zertifikatstabelle) berücksichtigen
	opt := rd(r, off+pe+24, int(optSize))
	if len(opt) >= 2 {
		dd := 96
		if binary.LittleEndian.Uint16(opt) == 0x20b {
			dd = 112
		}
		if len(opt) >= dd+5*8+8 {
			cp := int64(binary.LittleEndian.Uint32(opt[dd+4*8:]))
			cs := int64(binary.LittleEndian.Uint32(opt[dd+4*8+4:]))
			if cp+cs > end {
				end = cp + cs
			}
		}
	}
	if end <= 0 || end > max {
		return 0, ""
	}
	return end, kind
}

func ebmlVint(b []byte) (int64, int, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	l := 1
	mask := byte(0x80)
	for b[0]&mask == 0 {
		l++
		mask >>= 1
	}
	if len(b) < l {
		return 0, 0, false
	}
	v := int64(b[0] & (mask - 1))
	allOnes := v == int64(mask-1)
	for i := 1; i < l; i++ {
		v = v<<8 | int64(b[i])
		if b[i] != 0xFF {
			allOnes = false
		}
	}
	return v, l, !allOnes
}

func mkvLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 64)
	if len(h) < 16 {
		return 0, ""
	}
	sz, l, ok := ebmlVint(h[4:])
	if !ok {
		return 0, ""
	}
	hdrEnd := 4 + int64(l) + sz
	kind := "mkv"
	if bytes.Contains(h, []byte("webm")) {
		kind = "webm"
	}
	s := rd(r, off+hdrEnd, 16)
	if len(s) < 8 || !bytes.Equal(s[:4], []byte{0x18, 0x53, 0x80, 0x67}) {
		return 0, ""
	}
	ssz, sl, ok := ebmlVint(s[4:])
	if !ok {
		return 0, kind
	}
	total := hdrEnd + 4 + int64(sl) + ssz
	if total > max {
		return 0, ""
	}
	return total, kind
}

func oggLen(r Reader, off, max int64) (int64, string) {
	pos := off
	for i := 0; i < 1000000 && pos-off < max; i++ {
		h := rd(r, pos, 27)
		if len(h) < 27 || string(h[:4]) != "OggS" {
			if pos > off {
				return pos - off, ""
			}
			return 0, ""
		}
		nseg := int(h[26])
		segs := rd(r, pos+27, nseg)
		if len(segs) < nseg {
			return 0, ""
		}
		body := 0
		for _, s := range segs {
			body += int(s)
		}
		pos += int64(27 + nseg + body)
		if h[5]&0x04 != 0 {
			return pos - off, ""
		}
	}
	return pos - off, ""
}

func mp3Len(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 10)
	if len(h) < 10 {
		return 0, ""
	}
	tag := int64(h[6]&0x7f)<<21 | int64(h[7]&0x7f)<<14 | int64(h[8]&0x7f)<<7 | int64(h[9]&0x7f)
	pos := off + 10 + tag
	bitrates := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	srs := [4]int{44100, 48000, 32000, 0}
	frames := 0
	for pos-off < max {
		f := rd(r, pos, 4)
		if len(f) < 4 || f[0] != 0xFF || f[1]&0xE0 != 0xE0 {
			break
		}
		if (f[1]>>3)&3 != 3 || (f[1]>>1)&3 != 1 { // nur MPEG-1 Layer III
			break
		}
		br := bitrates[f[2]>>4] * 1000
		sr := srs[(f[2]>>2)&3]
		if br == 0 || sr == 0 {
			break
		}
		pad := int64((f[2] >> 1) & 1)
		pos += int64(144*br/sr) + pad
		frames++
	}
	if frames < 3 {
		return 0, ""
	}
	if t := rd(r, pos, 3); string(t) == "TAG" {
		pos += 128
	}
	return pos - off, ""
}

var msiCLSID = []byte{0x84, 0x10, 0x0C, 0x00, 0x00, 0x00, 0x00, 0x00, 0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}

func oleLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 512)
	if len(h) < 512 {
		return 0, ""
	}
	ss := int64(1) << binary.LittleEndian.Uint16(h[30:])
	if ss != 512 && ss != 4096 {
		return 0, ""
	}
	nfat := num.Len(binary.LittleEndian.Uint32(h[44:]))
	var maxSec int64 = -1
	for i := 0; i < 109 && i < nfat; i++ {
		fs := int64(binary.LittleEndian.Uint32(h[76+4*i:]))
		if fs > maxSec {
			maxSec = fs
		}
		fat := rd(r, off+(fs+1)*ss, int(ss))
		for j := 0; j+4 <= len(fat); j += 4 {
			v := binary.LittleEndian.Uint32(fat[j:])
			if v != 0xFFFFFFFF { // FREESECT
				idx := int64(i)*(ss/4) + int64(j/4)
				if idx > maxSec {
					maxSec = idx
				}
			}
		}
	}
	if maxSec < 0 {
		return 0, ""
	}
	l := (maxSec + 2) * ss
	if l > max {
		return 0, ""
	}
	kind := "doc"
	b := rd(r, off, int(min64(l, 1<<20)))
	switch {
	case bytes.Contains(b, utf16le("Workbook")) || bytes.Contains(b, utf16le("Book")):
		kind = "xls"
	case bytes.Contains(b, utf16le("PowerPoint Document")):
		kind = "ppt"
	case bytes.Contains(b, utf16le("__substg1.0_")):
		kind = "msg"
	case bytes.Contains(b, utf16le("VisioDocument")):
		kind = "vsd"
	case bytes.Contains(b, utf16le("Quill")) && bytes.Contains(b, utf16le("Contents")):
		kind = "pub"
	}
	// Windows Installer: Wurzelverzeichnis trägt die MSI-Kennung {000C1084-0000-0000-C000-000000000046}.
	dir := int64(binary.LittleEndian.Uint32(h[48:]))
	if root := rd(r, off+(dir+1)*ss+0x50, 16); dir < 1<<24 && bytes.Equal(root, msiCLSID) {
		kind = "msi"
	}
	return l, kind
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func utf16le(s string) []byte {
	out := make([]byte, 0, len(s)*2)
	for _, c := range s {
		out = append(out, byte(c), 0)
	}
	return out
}

// Formats ist die Liste aller unterstützten Typen.
var Formats = []Format{
	{Ext: "jpg", Name: "JPEG-Bild", Group: "Bilder", Magic: []byte{0xFF, 0xD8, 0xFF}, Max: 100 << 20, Length: jpegLen},
	{Ext: "png", Name: "PNG-Bild", Group: "Bilder", Magic: []byte("\x89PNG\r\n\x1a\n"), Max: 200 << 20, Length: pngLen},
	{Ext: "gif", Name: "GIF-Bild", Group: "Bilder", Magic: []byte("GIF89a"), Max: 50 << 20, Length: gifLen},
	{Ext: "gif", Name: "GIF-Bild (87a)", Group: "Bilder", Magic: []byte("GIF87a"), Max: 50 << 20, Length: gifLen},
	{Ext: "bmp", Name: "Bitmap", Group: "Bilder", Magic: []byte("BM"), Max: 200 << 20, Length: bmpLen},
	{Ext: "tif", Name: "TIFF / Kamera-RAW (CR2, NEF, ARW, DNG, PEF, SRW, IIQ …)", Group: "Bilder", Magic: []byte("II*\x00"), Max: 500 << 20, Length: tiffLen},
	{Ext: "tif", Name: "TIFF / Kamera-RAW (Motorola-Byteordnung)", Group: "Bilder", Magic: []byte("MM\x00*"), Max: 500 << 20, Length: tiffLen},
	{Ext: "orf", Name: "Olympus-RAW (ORF)", Group: "Bilder", Magic: []byte("IIRO"), Max: 500 << 20, Length: tiffLen},
	{Ext: "orf", Name: "Olympus-RAW (ORF, ältere)", Group: "Bilder", Magic: []byte("IIRS"), Max: 500 << 20, Length: tiffLen},
	{Ext: "rw2", Name: "Panasonic/Leica-RAW (RW2, RWL)", Group: "Bilder", Magic: []byte("IIU\x00"), Max: 500 << 20, Length: tiffLen},
	{Ext: "mp4", Name: "MP4/MOV/HEIC/3GP/CR3", Group: "Video", Magic: []byte("ftyp"), MagicAt: 4, Max: 64 << 30, Length: isoBMFFLen},
	{Ext: "mkv", Name: "Matroska/WebM", Group: "Video", Magic: []byte{0x1A, 0x45, 0xDF, 0xA3}, Max: 64 << 30, Length: mkvLen},
	{Ext: "riff", Name: "AVI/WAV/WebP", Group: "Video", Magic: []byte("RIFF"), Max: 8 << 30, Length: riffLen},
	{Ext: "mp3", Name: "MP3 (ID3)", Group: "Audio", Magic: []byte("ID3"), Max: 500 << 20, Length: mp3Len},
	{Ext: "ogg", Name: "Ogg (Vorbis/Opus)", Group: "Audio", Magic: []byte("OggS\x00\x02"), Max: 2 << 30, Length: oggLen},
	{Ext: "flac", Name: "FLAC", Group: "Audio", Magic: []byte("fLaC\x00"), Max: 2 << 30, Length: flacLen},
	{Ext: "pdf", Name: "PDF-Dokument", Group: "Dokumente", Magic: []byte("%PDF-"), Max: 2 << 30, Length: pdfLen},
	{Ext: "zip", Name: "ZIP/Office (docx, xlsx, pptx, odt, jar, apk, epub)", Group: "Dokumente", Magic: []byte("PK\x03\x04"), Max: 4 << 30, Length: zipLen},
	{Ext: "doc", Name: "MS Office alt (doc, xls, ppt, msg, vsd, pub, msi)", Group: "Dokumente", Magic: []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, Max: 2 << 30, Length: oleLen},
	{Ext: "sqlite", Name: "SQLite-Datenbank", Group: "Daten", Magic: []byte("SQLite format 3\x00"), Max: 16 << 30, Length: sqliteLen},
	{Ext: "7z", Name: "7-Zip-Archiv", Group: "Archive", Magic: []byte{'7', 'z', 0xBC, 0xAF, 0x27, 0x1C}, Max: 64 << 30, Length: sevenZLen},
	{Ext: "gz", Name: "gzip-Archiv", Group: "Archive", Magic: []byte{0x1f, 0x8b, 0x08}, Max: 4 << 30, Length: gzipLen},
	{Ext: "exe", Name: "Windows-Programm (exe/dll)", Group: "Programme", Magic: []byte("MZ"), Max: 2 << 30, Length: peLen},
}

// rawCarrier sind die Formate, unter denen Kamera-RAW-Dateien gefunden werden.
var rawCarrier = map[string]bool{"tif": true, "orf": true, "rw2": true, "raf": true, "x3f": true}

// rawExt sind Endungen, die tiffLen je nach Hersteller vergibt (Auswahl z. B. mit --types nef).
var rawExt = map[string]bool{"cr2": true, "nef": true, "arw": true, "sr2": true, "dng": true, "pef": true, "srw": true,
	"rwl": true, "erf": true, "3fr": true, "iiq": true, "mos": true, "mef": true, "dcr": true}

// oleExt sind Endungen, die oleLen je nach Inhalt vergibt.
var oleExt = map[string]bool{"xls": true, "ppt": true, "msg": true, "vsd": true, "pub": true, "msi": true}

// FormatByExt wählt Formate per Endung oder Gruppe.
func FormatByExt(sel []string) []Format {
	if len(sel) == 0 {
		return Formats
	}
	var out []Format
	for _, f := range Formats {
		for _, s := range sel {
			if s == f.Ext || s == f.Group || (s == "office" && (f.Ext == "zip" || f.Ext == "doc")) || (s == "bilder" && f.Group == "Bilder") ||
				(s == "video" && f.Group == "Video") || (s == "audio" && f.Group == "Audio") || (s == "dokumente" && f.Group == "Dokumente") ||
				(s == "jpeg" && f.Ext == "jpg") || (s == "mov" && f.Ext == "mp4") || (s == "heic" && f.Ext == "mp4") || (s == "raw" && rawCarrier[f.Ext]) || (rawExt[s] && (f.Ext == "tif" || f.Ext == s)) || (oleExt[s] && f.Ext == "doc") {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// SafeLength ruft den Format-Parser geschützt auf: Abstürze durch beschädigte
// Daten werden abgefangen, unplausible Längen verworfen.
func SafeLength(f *Format, r Reader, off, max int64) (l int64, kind string) {
	defer func() {
		if recover() != nil {
			l, kind = 0, ""
		}
	}()
	l, kind = f.Length(r, off, max)
	if l < 0 || l > max {
		return 0, ""
	}
	return l, kind
}
