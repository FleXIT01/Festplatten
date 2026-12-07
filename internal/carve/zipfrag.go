package carve

import (
	"bufio"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"io"
	"sort"
	"unicode/utf8"
)

// Zerstückelte ZIP-Archive (auch docx/xlsx/pptx/odt/epub/jar/apk) zusammensetzen.
//
// Am Ende eines ZIP steht das zentrale Verzeichnis: Name, Lage (Dateioffset), Größen und
// CRC-32 jedes Eintrags. Damit ist jede Zusammensetzung prüfbar: Ein Eintrag gilt nur, wenn
// er sich vollständig entpacken lässt und seine CRC-32 stimmt. Bricht ein Eintrag, liegt dort
// eine Bruchstückgrenze; das Folgestück wird am lokalen Kopf des nächsten Eintrags (Name
// bekannt) bzw. am zentralen Verzeichnis erkannt, die genaue Grenze daran, dass der gebrochene
// Eintrag mit genau dieser Grenze wieder seine CRC-32 ergibt.

type zipEnt struct {
	off, csize, usize int64
	crc               uint32
	method, flags     uint16
	name              string
}

type zipDir struct {
	ents         []zipEnt
	cdOff, cdLen int64 // Dateioffset und Länge des zentralen Verzeichnisses
	cdDisk       int64 // Lage auf dem Datenträger
	size         int64 // Dateigröße
}

// zipCentral liest Verzeichnis-Ende (bei eocd auf dem Datenträger) und zentrales Verzeichnis.
func zipCentral(r Reader, eocd int64) (*zipDir, bool) {
	e := rd(r, eocd, 22)
	if len(e) < 22 || string(e[:4]) != "PK\x05\x06" {
		return nil, false
	}
	n := int64(le.Uint16(e[10:]))
	cdLen, cdOff := int64(le.Uint32(e[12:])), int64(le.Uint32(e[16:]))
	tailLen := int64(22 + le.Uint16(e[20:]))
	eocdFile := cdOff + cdLen
	if n == 0xFFFF || cdLen == 0xFFFFFFFF || cdOff == 0xFFFFFFFF {
		// ZIP64: Locator (20 Byte) und ZIP64-Ende (56 Byte) direkt davor
		loc := rd(r, eocd-20, 20)
		z := rd(r, eocd-76, 56)
		if len(loc) < 20 || len(z) < 56 || string(loc[:4]) != "PK\x06\x07" || string(z[:4]) != "PK\x06\x06" {
			return nil, false
		}
		n, cdLen, cdOff = int64(le.Uint64(z[32:])), int64(le.Uint64(z[40:])), int64(le.Uint64(z[48:]))
		eocdFile = cdOff + cdLen + 76
	}
	if n <= 0 || n > 1<<20 || cdLen < 46*n || cdLen > 256<<20 || cdOff < 30 {
		return nil, false
	}
	d := &zipDir{cdOff: cdOff, cdLen: cdLen, size: eocdFile + tailLen}
	d.cdDisk = eocd - (eocdFile - cdOff)
	cd := rd(r, d.cdDisk, int(cdLen))
	if int64(len(cd)) < cdLen {
		return nil, false
	}
	for p, i := 0, int64(0); i < n; i++ {
		if p+46 > len(cd) || string(cd[p:p+4]) != "PK\x01\x02" {
			return nil, false
		}
		nl, el, cl := int(le.Uint16(cd[p+28:])), int(le.Uint16(cd[p+30:])), int(le.Uint16(cd[p+32:]))
		if p+46+nl+el+cl > len(cd) {
			return nil, false
		}
		z := zipEnt{off: int64(le.Uint32(cd[p+42:])), csize: int64(le.Uint32(cd[p+20:])), usize: int64(le.Uint32(cd[p+24:])),
			crc: le.Uint32(cd[p+16:]), method: le.Uint16(cd[p+10:]), flags: le.Uint16(cd[p+8:]), name: string(cd[p+46 : p+46+nl])}
		// ZIP64-Zusatzfeld: nur die mit FFFFFFFF markierten Werte, in dieser Reihenfolge
		ex := cd[p+46+nl : p+46+nl+el]
		for len(ex) >= 4 {
			id, sz := le.Uint16(ex), int(le.Uint16(ex[2:]))
			if 4+sz > len(ex) {
				break
			}
			if id == 1 {
				v := ex[4 : 4+sz]
				take := func(x *int64) {
					if *x == 0xFFFFFFFF && len(v) >= 8 {
						*x, v = int64(le.Uint64(v)), v[8:]
					}
				}
				take(&z.usize)
				take(&z.csize)
				take(&z.off)
			}
			ex = ex[4+sz:]
		}
		if z.off < 0 || z.csize < 0 || z.off >= cdOff {
			return nil, false
		}
		d.ents = append(d.ents, z)
		p += 46 + nl + el + cl
	}
	sort.Slice(d.ents, func(i, j int) bool { return d.ents[i].off < d.ents[j].off })
	return d, d.ents[0].off == 0
}

// inflCounter zählt die vom Entpacker verbrauchten Bytes (flate liest per ReadByte).
type inflCounter struct {
	r *bufio.Reader
	n int64
}

func (c *inflCounter) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n += int64(k)
	return k, err
}

func (c *inflCounter) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.n++
	}
	return b, err
}

// zipCheck prüft Eintrag e in der Datei r: lokaler Kopf (Kennung, Name) und Daten (CRC-32,
// Größe). Liefert die Stelle, an der der Fehler spätestens liegt (Dateioffset).
func zipCheck(r Reader, e zipEnt, size int64) (ok bool, failAt int64, unchecked bool) {
	h := rd(r, e.off, 30)
	if len(h) < 30 || string(h[:4]) != "PK\x03\x04" {
		return false, e.off + 3, false
	}
	nl, el := int64(le.Uint16(h[26:])), int64(le.Uint16(h[28:]))
	if string(rd(r, e.off+30, int(nl))) != e.name {
		return false, e.off + 30 + nl - 1, false
	}
	data := e.off + 30 + nl + el
	if data+e.csize > size {
		return false, size - 1, false
	}
	sec := io.NewSectionReader(r, data, e.csize)
	sum := crc32.NewIEEE()
	var n int64
	switch e.method {
	case 0:
		k, err := io.Copy(sum, sec)
		if err != nil || k != e.csize {
			return false, data + k, false
		}
		n = k
	case 8:
		cr := &inflCounter{r: bufio.NewReaderSize(sec, 64<<10)}
		fr := flate.NewReader(cr)
		k, err := io.Copy(sum, fr)
		fr.Close()
		if err != nil {
			return false, data + cr.n, false
		}
		n = k
	default:
		return true, 0, true // andere Verfahren: ohne Prüfung übernommen
	}
	if n != e.usize || sum.Sum32() != e.crc {
		return false, data + e.csize - 1, false
	}
	return true, 0, false
}

// reassembleZIP setzt das ZIP ab disk0 zusammen; eocds sind Fundstellen von Verzeichnis-Enden.
func reassembleZIP(src Reader, devSize, disk0 int64, eocds []int64, o fragOpts, stop func() bool) (*fragResult, bool) {
	h := rd(src, disk0, 30)
	if len(h) < 30 || string(h[:4]) != "PK\x03\x04" {
		return nil, false
	}
	name0 := string(rd(src, disk0+30, int(le.Uint16(h[26:]))))
	near := append([]int64(nil), eocds...)
	sort.Slice(near, func(i, j int) bool { return abs64(near[i]-disk0) < abs64(near[j]-disk0) })
	tried := 0
	for _, e := range near {
		if tried >= 8 {
			continue
		}
		d, ok := zipCentral(src, e)
		if !ok || d.ents[0].name != name0 || ((d.cdDisk-disk0-d.cdOff)%fragBlock+fragBlock)%fragBlock != 0 {
			continue
		}
		tried++
		if r, ok := zipPass(src, devSize, disk0, d, o, stop); ok {
			return r, true
		}
	}
	return nil, false
}

func zipPass(src Reader, devSize, disk0 int64, d *zipDir, o fragOpts, stop func() bool) (*fragResult, bool) {
	m := newFragMap(disk0, d.size)
	tail := d.cdDisk - d.cdOff
	res := &fragResult{}
	verified := int64(0)
	unchecked, geo := 0, 0
	budget := int64(16 << 30) // höchstens so viel entpacken
	end := func(k int) int64 {
		if k+1 < len(d.ents) {
			return d.ents[k+1].off
		}
		return d.cdOff
	}
	floor, lastK, lastFail := int64(0), -1, int64(-1)
	for k := 0; k < len(d.ents); {
		e := d.ents[k]
		ok, fail, unch := zipCheck(&fragReader{src, m}, e, d.size)
		budget -= e.csize
		if budget < 0 {
			return nil, false
		}
		if ok {
			if unch {
				unchecked++
			}
			verified = end(k)
			k++
			continue
		}
		if e.method == 8 {
			// Deflate meldet fremde Daten oft erst am Ende über die Prüfsumme (Nullen und Text
			// entpacken als gültige Rückverweise). Engere Fehlerstelle: erstes Steuerzeichen bei
			// Text, erster Block, der nicht wie komprimierte Daten aussieht.
			fr := &fragReader{src, m}
			if zipText(fr, e) {
				if _, f2 := zipProgress(fr, e, d.size, true); f2 < fail {
					fail = f2
				}
			}
			if a, z := zipData(fr, e); a >= 0 {
				if p := sparseAt(fr, maxI64(a, floor), z); p >= 0 && p < fail {
					fail = p
				}
			}
		}
		if k == lastK && fail == lastFail {
			return nil, false
		}
		lastK, lastFail = k, fail
		// Grenze zwischen dem Ende des letzten geprüften Eintrags und der Fehlerstelle.
		var bs []int64
		lo := verified
		if floor > lo {
			lo = floor
		}
		for b := (lo + fragBlock - 1) / fragBlock * fragBlock; b <= fail && b <= end(k); b += fragBlock {
			if b > 0 {
				bs = append(bs, b)
			}
		}
		bs = m.onDev(bs, devSize)
		// nahe der Fehlerstelle zuerst (beim Entpacken fällt der Fehler kurz nach der Grenze auf)
		sort.Slice(bs, func(i, j int) bool { return bs[i] > bs[j] })
		if len(bs) == 0 || len(m.ext) > 4096 {
			return nil, false
		}
		next := end(k)
		// test probiert die Verschiebung dd (Datenträger − Datei) für das Folgestück.
		test := func(dd int64) bool {
			var good []int64
			for _, b := range bs {
				if b+dd < 0 || b+dd >= devSize {
					continue
				}
				mm := m.clone()
				mm.cut(b, b+dd)
				fr := &fragReader{src, mm}
				ok, _, _ := zipCheck(fr, e, d.size)
				budget -= e.csize
				if budget < 0 {
					return false
				}
				if !ok {
					continue
				}
				if k+1 < len(d.ents) {
					// der nächste Kopf muss passen (Kennung + Name)
					nh := rd(fr, next, 30+len(d.ents[k+1].name))
					if len(nh) < 30+len(d.ents[k+1].name) || string(nh[:4]) != "PK\x03\x04" || string(nh[30:]) != d.ents[k+1].name {
						continue
					}
				}
				good = append(good, b)
				if e.method == 0 || e.method == 8 {
					break // CRC-32 bestätigt: weitere Grenzen ergäben andere Bytes
				}
			}
			if len(good) == 0 {
				return false
			}
			b, unsure, g := good[0], int64(0), false
			if len(good) > 1 {
				sort.Slice(good, func(i, j int) bool { return good[i] < good[j] })
				b, unsure, g = pickBoundary(good, dd, disk0, o, nil, nil)
			}
			if g {
				geo++
			}
			res.unsure += unsure
			m.cut(b, b+dd)
			return true
		}
		if test(tail) {
			continue
		}
		found := false
		if k+1 < len(d.ents) {
			// Folgestück am lokalen Kopf des nächsten Eintrags suchen
			nm := d.ents[k+1].name
			cur := m.disk(verified)
			win := o.window()
			seen := map[int64]bool{tail: true}
			look := func(from, to int64) bool {
				return fragDisk(src, devSize, from, to, disk0+next, stop, func(y int64, at func(off int64, n int) []byte) bool {
					b := at(y, 30+len(nm))
					if len(b) < 30+len(nm) || string(b[:4]) != "PK\x03\x04" || string(b[30:]) != nm {
						return false
					}
					dd := y - next
					if seen[dd] {
						return false
					}
					seen[dd] = true
					return test(dd)
				})
			}
			found = look(cur, cur+win) || look(cur-win, cur)
		}
		if !found && e.method == 8 {
			// Der Eintrag selbst ist mehrteilig: Folgestück über den Entpacker suchen. Ein
			// falsches Stück fällt beim Entpacken meist nach wenigen hundert Bytes auf; trägt
			// eines über seinen ganzen ersten Block, liegt die nächste Grenze dahinter.
			b, x, ok := zipInner(src, devSize, m, e, d.size, bs, disk0, o, stop, &budget)
			if ok {
				m.cut(b, x)
				floor = b + fragBlock
				continue
			}
		}
		if !found {
			return nil, false
		}
	}
	// zentrales Verzeichnis an seinen Platz
	if m.disk(d.cdOff) != d.cdDisk {
		var bs []int64
		for b := (verified + fragBlock - 1) / fragBlock * fragBlock; b <= d.cdOff; b += fragBlock {
			bs = append(bs, b)
		}
		bs = m.onDev(bs, devSize)
		if len(bs) == 0 {
			return nil, false
		}
		b, unsure, g := pickBoundary(bs, tail, disk0, o, nil, nil)
		if g {
			geo++
		}
		res.unsure += unsure
		m.cut(b, b+tail)
	}
	res.m, res.frags = m, len(m.ext)
	res.proof = fmt.Sprintf("%d Bruchstücke; alle %d Einträge entpackt, CRC-32 und Größe stimmen mit dem zentralen Verzeichnis überein", res.frags, len(d.ents)-unchecked)
	if unchecked > 0 {
		res.proof += fmt.Sprintf("; %d Einträge mit anderem Packverfahren ungeprüft", unchecked)
	}
	if geo > 0 {
		res.proof += fmt.Sprintf("; %d Grenze(n) über die Clustergröße (%d KiB) festgelegt", geo, o.Cluster>>10)
	}
	if res.unsure > 0 {
		res.proof += fmt.Sprintf("; Herkunft von %d Bytes zwischen Einträgen nicht eindeutig", res.unsure)
	}
	return res, true
}

// zipProgress entpackt Eintrag e und liefert, ob er stimmt, und wie weit (Dateioffset) die
// Daten plausibel gelesen wurden: bis zum Entpackfehler – bei Text (text=true) schon bis zum
// ersten Steuerzeichen in der Ausgabe. Deflate erkennt fremde Daten nämlich schlecht: Sind schon
// einige KiB entpackt, bleiben fast alle Rückverweise gültig.
func zipProgress(r Reader, e zipEnt, size int64, text bool) (bool, int64) {
	if !text {
		ok, fail, _ := zipCheck(r, e, size)
		return ok, fail
	}
	h := rd(r, e.off, 30)
	if len(h) < 30 || string(h[:4]) != "PK\x03\x04" {
		return false, e.off
	}
	data := e.off + 30 + int64(le.Uint16(h[26:])) + int64(le.Uint16(h[28:]))
	if data+e.csize > size {
		return false, data
	}
	cr := &inflCounter{r: bufio.NewReaderSize(io.NewSectionReader(r, data, e.csize), 64<<10)}
	fr := flate.NewReader(cr)
	defer fr.Close()
	sum := crc32.NewIEEE()
	buf := make([]byte, 256)
	var n int64
	var carry []byte // angefangene UTF-8-Folge vom Ende des letzten Stücks
	for {
		k, err := fr.Read(buf)
		for _, c := range buf[:k] {
			if c < 0x20 && c != '\n' && c != '\r' && c != '\t' || c == 0x7F {
				return false, data + cr.n
			}
		}
		chunk := append(carry, buf[:k]...)
		cut := len(chunk)
		for i := len(chunk) - 1; i >= 0 && i >= len(chunk)-3; i-- {
			if chunk[i] >= 0xC0 { // Anfang einer Folge, die eventuell erst im nächsten Stück endet
				if !utf8.FullRune(chunk[i:]) {
					cut = i
				}
				break
			}
			if chunk[i] < 0x80 {
				break
			}
		}
		if !utf8.Valid(chunk[:cut]) {
			return false, data + cr.n
		}
		carry = append([]byte(nil), chunk[cut:]...)
		sum.Write(buf[:k])
		n += int64(k)
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, data + cr.n
		}
	}
	return n == e.usize && sum.Sum32() == e.crc, data + cr.n
}

// zipData liefert Anfang und Ende der Daten von Eintrag e (-1: Kopf unlesbar).
func zipData(r Reader, e zipEnt) (int64, int64) {
	h := rd(r, e.off, 30)
	if len(h) < 30 || string(h[:4]) != "PK\x03\x04" {
		return -1, -1
	}
	a := e.off + 30 + int64(le.Uint16(h[26:])) + int64(le.Uint16(h[28:]))
	return a, a + e.csize
}

// sparseAt liefert den ersten ganzen 4-KiB-Block der Datei in [a, z), der nicht wie
// komprimierte Daten aussieht (Leeres, Text, Entropie unter 7 Bit je Byte), sonst -1.
func sparseAt(r Reader, a, z int64) int64 {
	for k := (a + fragBlock - 1) / fragBlock * fragBlock; k+fragBlock <= z; k += fragBlock {
		b := rd(r, k, fragBlock)
		if len(b) < fragBlock || emptyOrText(b) || entropy(b) < 7 {
			return k
		}
	}
	return -1
}

// zipText meldet, ob Eintrag e (soweit lesbar) Text enthält: die ersten 512 entpackten Bytes
// ohne Steuerzeichen.
func zipText(r Reader, e zipEnt) bool {
	h := rd(r, e.off, 30)
	if len(h) < 30 || e.method != 8 {
		return false
	}
	data := e.off + 30 + int64(le.Uint16(h[26:])) + int64(le.Uint16(h[28:]))
	fr := flate.NewReader(io.NewSectionReader(r, data, e.csize))
	defer fr.Close()
	buf := make([]byte, 512)
	k, _ := io.ReadFull(fr, buf)
	if k < 64 {
		return false
	}
	for _, c := range buf[:k] {
		if c < 0x20 && c != '\n' && c != '\r' && c != '\t' || c == 0x7F {
			return false
		}
	}
	return true
}

// zipInner sucht für einen in sich zerstückelten Deflate-Eintrag das nächste Bruchstück.
func zipInner(src Reader, devSize int64, m *fragMap, e zipEnt, size int64, bs []int64, disk0 int64, o fragOpts, stop func() bool, budget *int64) (int64, int64, bool) {
	win := o.window()
	if win > 64<<20 {
		win = 64 << 20 // jedes Probieren entpackt den Eintrag ab Anfang
	}
	cur := m.disk(bs[len(bs)-1])
	text := zipText(&fragReader{src, m}, e)
	var bestB, bestX, bestP int64
	bestP = -1
	done := false
	look := func(from, to int64) {
		fragDisk(src, devSize, from, to, disk0, stop, func(x int64, at func(off int64, n int) []byte) bool {
			if h := at(x, 1024); len(h) < 1024 || emptyOrText(h) || entropy(h) < 6.5 {
				return false // Deflate-Daten sind dicht
			}
			for _, b := range bs {
				if x == m.disk(b) || m.used(x, b) {
					continue
				}
				mm := m.clone()
				mm.cut(b, x)
				fr := &fragReader{src, mm}
				ok, p := zipProgress(fr, e, size, text)
				if a, z := zipData(fr, e); !ok && a >= 0 {
					if q := sparseAt(fr, maxI64(a, b), z); q >= 0 && q < p {
						p = q
					}
				}
				*budget -= p - e.off
				if *budget < 0 {
					done = true
					return true
				}
				if ok {
					bestB, bestX, bestP, done = b, x, 1<<62, true
					return true
				}
				if p >= b+fragBlock && (p > bestP || (p == bestP && abs64(x-cur) < abs64(bestX-cur))) {
					bestB, bestX, bestP = b, x, p
				}
			}
			return false
		})
	}
	// von der bisherigen Stelle nach außen, abwechselnd dahinter und davor
	const step = 4 << 20
	for d := int64(0); d < win && !done && !(stop != nil && stop()); d += step {
		look(cur+d, cur+d+step)
		if !done && cur-d > 0 {
			look(cur-d-step, cur-d)
		}
	}
	return bestB, bestX, bestP >= 0 && *budget >= 0
}

// zipContiguous prüft ein ZIP am Stück: alle Einträge mit CRC-32. ok=false: kein Verzeichnis.
func zipContiguous(src Reader, disk0, max int64) (intact, ok bool) {
	l, _ := zipLen(src, disk0, max)
	if l < 22 {
		return false, false
	}
	// Verzeichnis-Ende samt Kommentar: rückwärts suchen
	eo := int64(-1)
	tailb := rd(src, disk0+maxI64(0, l-22-65535), int(minI64(l, 22+65535)))
	for i := len(tailb) - 22; i >= 0; i-- {
		if string(tailb[i:i+4]) == "PK\x05\x06" {
			eo = disk0 + maxI64(0, l-22-65535) + int64(i)
			break
		}
	}
	if eo < 0 {
		return false, false
	}
	d, okc := zipCentral(src, eo)
	if !okc || d.cdDisk != disk0+d.cdOff {
		return false, false
	}
	fr := &fragReader{src, newFragMap(disk0, d.size)}
	for _, e := range d.ents {
		if ok, _, _ := zipCheck(fr, e, d.size); !ok {
			return false, true
		}
	}
	return true, true
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func minI64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
