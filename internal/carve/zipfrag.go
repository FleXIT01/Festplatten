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
	z := &zipJoin{src: src, devSize: devSize, disk0: disk0, d: d, o: o, stop: stop, m: newFragMap(disk0, d.size), budget: 16 << 30}
	lastK, lastFail := -1, int64(-1)
	for k := 0; k < len(d.ents); {
		ok, fail, unch := zipCheck(z.file(), d.ents[k], d.size)
		if z.budget -= d.ents[k].csize; z.budget < 0 {
			return nil, false
		}
		if ok {
			if unch {
				z.unchecked++
			}
			z.verified = z.end(k)
			k++
			continue
		}
		fail = z.narrow(d.ents[k], fail)
		if k == lastK && fail == lastFail || !z.join(k, fail) {
			return nil, false
		}
		lastK, lastFail = k, fail
	}
	if !z.placeDir() {
		return nil, false
	}
	return z.result(), true
}

// zipJoin setzt ein zerteiltes ZIP Eintrag für Eintrag zusammen; das zentrale Verzeichnis sagt, was wo stehen muss.
type zipJoin struct {
	src            Reader
	devSize, disk0 int64
	d              *zipDir
	o              fragOpts
	stop           func() bool
	m              *fragMap
	budget         int64 // höchstens so viel entpacken
	verified       int64 // bis hierher geprüft
	floor          int64 // davor keine Grenze mehr suchen
	unchecked, geo int
	unsure         int64
}

func (z *zipJoin) file() *fragReader { return &fragReader{z.src, z.m} }

// end: Dateiposition hinter Eintrag k.
func (z *zipJoin) end(k int) int64 {
	if k+1 < len(z.d.ents) {
		return z.d.ents[k+1].off
	}
	return z.d.cdOff
}

// narrow sucht eine engere Fehlerstelle. Deflate meldet fremde Daten oft erst am Ende über die Prüfsumme (Nullen und
// Text entpacken als gültige Rückverweise): erstes Steuerzeichen bei Text, erster Block, der nicht wie komprimierte
// Daten aussieht.
func (z *zipJoin) narrow(e zipEnt, fail int64) int64 {
	if e.method != 8 {
		return fail
	}
	fr := z.file()
	if zipText(fr, e) {
		if _, f := zipProgress(fr, e, z.d.size, true); f < fail {
			fail = f
		}
	}
	if a, end := zipData(fr, e); a >= 0 {
		if p := sparseAt(fr, maxI64(a, z.floor), end); p >= 0 && p < fail {
			fail = p
		}
	}
	return fail
}

// bounds: mögliche Grenzen von from bis to, die nächste an der Fehlerstelle zuerst (beim Entpacken fällt der Fehler
// kurz nach der Grenze auf).
func (z *zipJoin) bounds(from, to int64) []int64 {
	var bs []int64
	for b := (from + fragBlock - 1) / fragBlock * fragBlock; b <= to; b += fragBlock {
		if b > 0 {
			bs = append(bs, b)
		}
	}
	bs = z.m.onDev(bs, z.devSize)
	sort.Slice(bs, func(i, j int) bool { return bs[i] > bs[j] })
	return bs
}

// join findet zu Eintrag k mit einem Fehler bei fail das Folgestück.
func (z *zipJoin) join(k int, fail int64) bool {
	to := z.end(k)
	if fail < to {
		to = fail
	}
	bs := z.bounds(maxI64(z.verified, z.floor), to)
	if len(bs) == 0 || len(z.m.ext) > 4096 {
		return false
	}
	tail := z.d.cdDisk - z.d.cdOff
	if z.try(k, bs, tail) || z.atNextHead(k, bs, tail) {
		return true
	}
	e := z.d.ents[k]
	if e.method != 8 {
		return false
	}
	// Der Eintrag selbst ist mehrteilig: Folgestück über den Entpacker suchen. Ein
	// falsches Stück fällt beim Entpacken meist nach wenigen hundert Bytes auf; trägt
	// eines über seinen ganzen ersten Block, liegt die nächste Grenze dahinter.
	c, ok := z.inner(e, bs)
	if ok {
		z.m.cut(c.b, c.x)
		z.floor = c.b + fragBlock
	}
	return ok
}

// headAt: Steht an off der Kopf dieses Eintrags (Kennung und Name)?
func (e zipEnt) headAt(at func(off int64, n int) []byte, off int64) bool {
	n := 30 + len(e.name)
	h := at(off, n)
	return len(h) >= n && string(h[:4]) == "PK\x03\x04" && string(h[30:]) == e.name
}

// try probiert die Verschiebung dd (Datenträger − Datei) für das Folgestück.
func (z *zipJoin) try(k int, bs []int64, dd int64) bool {
	e := z.d.ents[k]
	var good []int64
	for _, b := range bs {
		if b+dd < 0 || b+dd >= z.devSize {
			continue
		}
		mm := z.m.clone()
		mm.cut(b, b+dd)
		fr := &fragReader{z.src, mm}
		ok, _, _ := zipCheck(fr, e, z.d.size)
		if z.budget -= e.csize; z.budget < 0 {
			return false
		}
		at := func(off int64, n int) []byte { return rd(fr, off, n) }
		if !ok || k+1 < len(z.d.ents) && !z.d.ents[k+1].headAt(at, z.end(k)) {
			continue
		}
		good = append(good, b)
		if e.method == 0 || e.method == 8 {
			break // CRC-32 bestätigt: weitere Grenzen ergäben andere Bytes
		}
	}
	if len(good) == 0 {
		return false
	}
	sort.Slice(good, func(i, j int) bool { return good[i] < good[j] })
	z.cutAt(good, dd)
	return true
}

// cutAt legt die Grenze auf eine der gleichwertigen Stellen (aufsteigend sortiert).
func (z *zipJoin) cutAt(good []int64, dd int64) {
	b := good[0]
	if len(good) > 1 {
		var unsure int64
		var g bool
		if b, unsure, g = pickBoundary(good, dd, z.disk0, z.o, nil, nil); g {
			z.geo++
		}
		z.unsure += unsure
	}
	z.m.cut(b, b+dd)
}

// atNextHead sucht das Folgestück am lokalen Kopf des nächsten Eintrags.
func (z *zipJoin) atNextHead(k int, bs []int64, tail int64) bool {
	if k+1 >= len(z.d.ents) {
		return false
	}
	next, cur, win := z.end(k), z.m.disk(z.verified), z.o.window()
	seen := map[int64]bool{tail: true}
	look := func(from, to int64) bool {
		return fragDisk(z.src, z.devSize, from, to, z.disk0+next, z.stop, func(y int64, at func(off int64, n int) []byte) bool {
			dd := y - next
			if !z.d.ents[k+1].headAt(at, y) || seen[dd] {
				return false
			}
			seen[dd] = true
			return z.try(k, bs, dd)
		})
	}
	return look(cur, cur+win) || look(cur-win, cur)
}

// placeDir setzt das zentrale Verzeichnis an seinen Platz.
func (z *zipJoin) placeDir() bool {
	if z.m.disk(z.d.cdOff) == z.d.cdDisk {
		return true
	}
	var bs []int64
	for b := (z.verified + fragBlock - 1) / fragBlock * fragBlock; b <= z.d.cdOff; b += fragBlock {
		bs = append(bs, b)
	}
	bs = z.m.onDev(bs, z.devSize)
	if len(bs) == 0 {
		return false
	}
	tail := z.d.cdDisk - z.d.cdOff
	b, unsure, g := pickBoundary(bs, tail, z.disk0, z.o, nil, nil)
	if g {
		z.geo++
	}
	z.unsure += unsure
	z.m.cut(b, b+tail)
	return true
}

func (z *zipJoin) result() *fragResult {
	res := &fragResult{m: z.m, frags: len(z.m.ext), unsure: z.unsure}
	res.proof = fmt.Sprintf("%d Bruchstücke; alle %d Einträge entpackt, CRC-32 und Größe stimmen mit dem zentralen Verzeichnis überein", res.frags, len(z.d.ents)-z.unchecked)
	if z.unchecked > 0 {
		res.proof += fmt.Sprintf("; %d Einträge mit anderem Packverfahren ungeprüft", z.unchecked)
	}
	if z.geo > 0 {
		res.proof += fmt.Sprintf("; %d Grenze(n) über die Clustergröße (%d KiB) festgelegt", z.geo, z.o.Cluster>>10)
	}
	if res.unsure > 0 {
		res.proof += fmt.Sprintf("; Herkunft von %d Bytes zwischen Einträgen nicht eindeutig", res.unsure)
	}
	return res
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

// zipSplit sucht für einen in sich zerstückelten Deflate-Eintrag das nächste Bruchstück.
type zipSplit struct {
	src   Reader
	m     *fragMap
	e     zipEnt
	size  int64
	data  int64          // Beginn der gepackten Daten in der Datei
	saves []inflaterSave // mögliche Grenzen, die nächste an der Fehlerstelle zuerst
}

// inflaterSave ist der Stand des Entpackers vor der Grenze b.
type inflaterSave struct {
	b int64
	d inflater
}

// zipCand: Fortsetzung ab x (Datenträger) hinter der Grenze b; p: bis hierher sahen die Daten richtig aus.
type zipCand struct {
	b, x, p int64
	ok      bool
	cost    int64
}

// maxSaves: weiter als 2 MiB vor der Fehlerstelle wird keine Grenze gesucht; jeder Versuch kostet Zeit.
const maxSaves = 512

func newZipSplit(src Reader, m *fragMap, e zipEnt, size int64, bs []int64) *zipSplit {
	fr := &fragReader{src, m}
	s := &zipSplit{src: src, m: m, e: e, size: size}
	a, _ := zipData(fr, e)
	if s.data = a; a < 0 {
		return s
	}
	if len(bs) > maxSaves {
		bs = bs[:maxSaves]
	}
	d := inflater{in: func(off int64) []byte { return rd(fr, off, int(minI64(4096, a+e.csize-off))) }, pos: a, isText: zipText(fr, e)}
	i := len(bs) - 1
	for i >= 0 && bs[i] < a {
		i--
	}
	for i >= 0 {
		before := d.save()
		ok, end := d.step()
		for ; i >= 0 && d.at() > bs[i]; i-- { // dieser Schritt hat über die Grenze gelesen
			s.saves = append(s.saves, inflaterSave{bs[i], before})
		}
		if !ok || end {
			break
		}
	}
	for l, r := 0, len(s.saves)-1; l < r; l, r = l+1, r-1 {
		s.saves[l], s.saves[r] = s.saves[r], s.saves[l]
	}
	return s
}

// try setzt den Eintrag an jeder möglichen Grenze mit den Daten ab x fort und liefert den besten Versuch (p < 0: keiner).
func (s *zipSplit) try(x int64, at func(off int64, n int) []byte) zipCand {
	best := zipCand{p: -1}
	if h := at(x, 1024); len(h) < 1024 || emptyOrText(h) || entropy(h) < 6.5 {
		return best // Deflate-Daten sind dicht
	}
	end := s.data + s.e.csize
	for i := range s.saves {
		b := s.saves[i].b
		if x == s.m.disk(b) || s.m.used(x, b) {
			continue
		}
		c := zipCand{b: b, x: x}
		c.p, c.ok = s.follow(&s.saves[i], x, end, at)
		best.cost += c.p - b
		if c.ok || c.p >= b+fragBlock && c.p > best.p {
			c.cost = best.cost
			best = c
		}
		if c.ok {
			break
		}
	}
	return best
}

// follow entpackt ab dem gesicherten Stand mit den Daten ab x weiter und liefert, bis wohin (Dateioffset) das gut ging.
func (s *zipSplit) follow(sv *inflaterSave, x, end int64, at func(off int64, n int) []byte) (int64, bool) {
	b := sv.b
	d := sv.d
	d.out = d.out[:len(d.out):len(d.out)] // gemeinsame Ausgabe nicht überschreiben
	d.in = func(off int64) []byte {
		if off < b {
			return rd(&fragReader{s.src, s.m}, off, int(b-off))
		}
		return at(x+off-b, int(minI64(4096, end-off)))
	}
	dense := b // bis hierher sind die Blöcke geprüft
	for {
		ok, last := d.step()
		p := d.at()
		for ; dense+fragBlock <= end && dense < p; dense += fragBlock {
			if h := at(x+dense-b, fragBlock); len(h) < fragBlock || emptyOrText(h) || entropy(h) < 7 {
				if s.whole(b, x) { // auch gepackte Daten können einmal so aussehen: Die Prüfsumme entscheidet
					return end, true
				}
				return minI64(p, dense), false
			}
		}
		if last && ok && p == end && d.n == s.e.usize && s.whole(b, x) {
			return end, true
		}
		if !ok || last || d.n > s.e.usize {
			return p, false
		}
	}
}

// whole: Stimmt der Eintrag mit dieser Grenze samt Prüfsumme?
func (s *zipSplit) whole(b, x int64) bool {
	mm := s.m.clone()
	mm.cut(b, x)
	ok, _, _ := zipCheck(&fragReader{s.src, mm}, s.e, s.size)
	return ok
}

// inner sucht die Fortsetzung von der bisherigen Stelle nach außen, abwechselnd dahinter und davor.
func (z *zipJoin) inner(e zipEnt, bs []int64) (zipCand, bool) {
	win := z.o.window()
	if win > 64<<20 {
		win = 64 << 20
	}
	src := &lockedReader{r: z.src}
	s := newZipSplit(src, z.m, e, z.d.size, bs)
	best, cur := zipCand{p: -1}, z.m.disk(bs[len(bs)-1])
	if len(s.saves) == 0 {
		return best, false
	}
	take := func(c zipCand) {
		if best.ok || z.budget < 0 {
			return
		}
		z.budget -= c.cost
		if c.ok || c.p > best.p || c.p >= 0 && c.p == best.p && abs64(c.x-cur) < abs64(best.x-cur) {
			best = c
		}
	}
	const step = 4 << 20
	for d := int64(0); d < win && !best.ok && z.budget >= 0 && !(z.stop != nil && z.stop()); d += step {
		fragDiskAll(src, z.devSize, cur+d, cur+d+step, z.disk0, z.stop, s.try, take)
		if !best.ok && cur-d > 0 {
			fragDiskAll(src, z.devSize, cur-d-step, cur-d, z.disk0, z.stop, s.try, take)
		}
	}
	return best, best.p >= 0 && z.budget >= 0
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
