package carve

import (
	"bytes"
	"encoding/binary"
)

// Zerstückelte Lieder zusammensetzen (MP3, AAC, AC-3, Ogg, FLAC).
//
// Musik besteht aus vielen kleinen Einheiten: Rahmen oder Seiten. Wo die nächste nicht dort beginnt, wo sie müsste,
// endet ein Bruchstück. Die Fortsetzung muss an einem Clusterbeginn liegen und die angefangene Einheit genau zu Ende
// führen. Den Beleg liefert das Format: Ogg und FLAC haben je Einheit Nummer und Prüfsumme, bei MP3 steht die Zahl der
// Rahmen meist im ersten. Fehlt diese Angabe, gilt nur eine eindeutige Fortsetzung, und der Fund ist eine Hypothese.

const (
	songWindow = 32 << 20 // so weit vor und hinter der Bruchstelle suchen
	songFrags  = 64       // höchstens so viele Bruchstücke
	songTries  = 48       // so oft darf je Lied gesucht werden
)

type stepResult int

const (
	stepOK     stepResult = iota // Einheit in Ordnung
	stepBroken                   // hier beginnt keine gültige Einheit
	stepDone                     // letzte Einheit, das Lied ist vollständig
)

// songWalker prüft Einheit für Einheit. step ändert nichts, take übernimmt die zuletzt geprüfte.
type songWalker interface {
	step(r Reader, pos int64) (n int64, res stepResult)
	take(r Reader, pos int64) songWalker
	// resume liefert mögliche Fortsetzungen: Dateistelle der Bruchgrenze und Lage auf dem Datenträger.
	resume(s *songSolver, m *fragMap, prev, pos int64) [][2]int64
	proven() bool
}

type songSolver struct {
	src     Reader
	size    int64
	off     int64
	cluster int64
	window  int64
	tries   int
	stop    func() bool
	claimed func(int64) bool // gehört schon zu einer anderen zusammengesetzten Datei
}

// taken: Der Cluster x ist vergeben, an diese Datei (vor border) oder an eine andere.
func (s *songSolver) taken(m *fragMap, x, border int64) bool {
	return m.used(x, border) || s.claimed != nil && s.claimed(x)
}

// reassembleSong setzt das Lied zusammen, das bei off beginnt.
func reassembleSong(src Reader, size, off, max int64, ext string, o fragOpts, claimed func(int64) bool, stop func() bool) (*fragResult, bool) {
	s := &songSolver{src: src, size: size, off: off, cluster: fragBlock, window: o.Window, tries: songTries, stop: stop, claimed: claimed}
	if s.window <= 0 {
		s.window = songWindow
	}
	if o.Cluster > 0 {
		s.cluster = o.Cluster
	}
	first, w := songStart(src, off, max, ext)
	if w == nil {
		return nil, false
	}
	m, end, sure := s.solve(newFragMap(off, max), w, first-off, first-off)
	if m == nil || len(m.ext) < 2 {
		return nil, false
	}
	if ext != "ogg" {
		end = tagsEnd(&fragReader{src, m}, end, m.size)
	}
	m.trim(end)
	r := &fragResult{m: m, frags: len(m.ext), proof: "Rahmen für Rahmen lückenlos, Zahl der Rahmen wie in der Datei angegeben"}
	switch {
	case !sure:
		r.unsure = end - m.ext[1].File
		r.proof = "eindeutige Fortsetzung der Rahmen, Gesamtlänge nicht angegeben"
	case ext == "ogg":
		r.proof = "Prüfsumme und Nummer jeder Seite stimmen"
	case ext == "flac":
		r.proof = "Prüfsumme jedes Rahmens und Zahl der Abtastwerte stimmen"
	}
	return r, true
}

// trim kürzt die Zuordnung auf size Bytes.
func (m *fragMap) trim(size int64) {
	for len(m.ext) > 1 && m.ext[len(m.ext)-1].File >= size {
		m.ext = m.ext[:len(m.ext)-1]
	}
	last := &m.ext[len(m.ext)-1]
	last.Len, m.size = size-last.File, size
}

// songStart liefert die erste Einheit und den passenden Prüfer.
func songStart(r Reader, off, max int64, ext string) (int64, songWalker) {
	switch ext {
	case "ogg":
		return off, oggWalker{last: map[uint32]uint32{}}
	case "flac":
		st, pos, ok := flacHead(r, off, max)
		if !ok || st.total == 0 {
			return 0, nil // ohne Gesamtlänge kein Beleg
		}
		return pos, flacWalker{st: st}
	case "mp3", "aac", "ac3":
	default:
		return 0, nil
	}
	first, parse := off, frameParser(nil)
	if tag := id3Size(rd(r, off, 10)); tag > 0 {
		first, parse = firstFrame(r, off+tag, off+max)
	} else {
		parse = map[string]frameParser{"mp3": mpegFrame, "aac": adtsFrame, "ac3": ac3Frame}[ext]
	}
	b := rd(r, first, 8)
	if first < 0 || len(b) < 8 {
		return 0, nil
	}
	n, key := parse(b)
	if n == 0 {
		return 0, nil
	}
	w := mpegWalker{key: key, parse: parse}
	if key>>16 == 1 {
		w.want, _ = mpegCount(r, first)
	}
	return first, w
}

// solve folgt den Einheiten ab der Dateistelle pos und verzweigt an Bruchstellen. prev ist der Beginn der vorigen.
func (s *songSolver) solve(m *fragMap, w songWalker, prev, pos int64) (*fragMap, int64, bool) {
	r := &fragReader{s.src, m}
	for i := 0; ; i++ {
		if i&1023 == 0 && s.stop != nil && s.stop() {
			return nil, 0, false
		}
		n, res := w.step(r, pos)
		if res == stepBroken {
			break
		}
		w = w.take(r, pos)
		prev, pos = pos, pos+n
		if res == stepDone {
			return m, pos, true
		}
	}
	if !w.proven() && len(m.ext) > 1 && zeroRest(r, pos) {
		return m, pos, false
	}
	if len(m.ext) >= songFrags || s.tries <= 0 {
		return nil, 0, false
	}
	s.tries--
	next := w.resume(s, m, prev, pos)
	if !w.proven() {
		if len(next) == 0 && len(m.ext) > 1 && cleanEnd(r, pos, m.size) {
			return m, pos, false
		}
		if len(next) != 1 {
			return nil, 0, false
		}
	}
	for _, c := range next {
		n := m.clone()
		n.cut(c[0], c[1])
		if n.disk(c[0]) != c[1] {
			continue
		}
		if done, end, sure := s.solve(n, w, prev, pos); done != nil {
			return done, end, sure
		}
	}
	return nil, 0, false
}

// cleanEnd: Bei pos hört die Datei erkennbar auf – mit Titelangaben, dem Dateiende oder dem mit Nullen gefüllten Rest
// des Sektors, wie ihn Betriebssysteme schreiben.
func cleanEnd(r Reader, pos, max int64) bool {
	if pos >= max {
		return true
	}
	if h := rd(r, pos, 8); bytes.HasPrefix(h, []byte("TAG")) || string(h) == "APETAGEX" {
		return true
	}
	rest := rd(r, pos, int(min64(511-(pos+511)%512, max-pos)))
	return len(bytes.Trim(rest, "\x00")) == 0
}

// zeroRest: Der Rest des Clusters hinter pos ist leer – dahinter kommt nichts mehr.
func zeroRest(r Reader, pos int64) bool {
	rest := rd(r, pos, int((fragBlock-pos%fragBlock)%fragBlock))
	return len(rest) >= 16 && len(bytes.Trim(rest, "\x00")) == 0
}

// borders liefert die möglichen Bruchgrenzen in der Datei von lo bis hi.
func (s *songSolver) borders(lo, hi int64) (out []int64) {
	for b := (lo + s.cluster - 1) / s.cluster * s.cluster; b <= hi; b += s.cluster {
		if b > 0 {
			out = append(out, b)
		}
	}
	return out
}

// scan liest das Suchfenster um die Datenträgerstelle at, zuerst dahinter, dann davor. f bekommt Stücke mit Überhang.
func (s *songSolver) scan(at, over int64, f func(base int64, b []byte, n int64) bool) {
	const piece = 1 << 20
	at = s.off + (at-s.off)/s.cluster*s.cluster
	lo, hi := max64(at-s.window, s.off%s.cluster), min64(at+s.window, s.size)
	step := func(p, end int64) bool {
		if s.stop != nil && s.stop() {
			return false
		}
		n := min64(piece, end-p)
		return f(p, rd(s.src, p, int(min64(n+over, s.size-p))), n)
	}
	for p := at; p < hi; p += piece {
		if !step(p, hi) {
			return
		}
	}
	for e := at; e > lo; e -= piece {
		if !step(max64(e-piece, lo), e) {
			return
		}
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// ---------- MP3, AAC, AC-3 ----------

type mpegWalker struct {
	key          uint32
	parse        frameParser
	want, frames int
}

func (w mpegWalker) proven() bool { return w.want > 0 }

func (w mpegWalker) step(r Reader, pos int64) (int64, stepResult) {
	b := rd(r, pos, 8)
	if len(b) < 8 {
		return 0, stepBroken
	}
	n, k := w.parse(b)
	switch {
	case n == 0 || k != w.key:
		return 0, stepBroken
	case w.want > 0 && w.frames+1 >= w.want:
		return int64(n), stepDone
	}
	return int64(n), stepOK
}

func (w mpegWalker) take(Reader, int64) songWalker { w.frames++; return w }

func (w mpegWalker) resume(s *songSolver, m *fragMap, prev, pos int64) (out [][2]int64) {
	if w.frames == 0 {
		return nil
	}
	borders := s.borders(prev+4, pos+3)
	if len(borders) == 0 {
		return nil
	}
	var slacks []int
	sure := frameSure
	if w.want > 0 && w.want-w.frames < sure {
		sure = w.want - w.frames
	}
	s.scan(m.disk(pos), 4<<10+8, func(base int64, b []byte, n int64) bool {
		for x := int64(0); x < n; x += s.cluster {
			for _, c := range borders {
				at := x + pos - c // hier muss der nächste Rahmen beginnen
				if at >= 0 {
					if at+8 > int64(len(b)) {
						continue
					}
					if _, k := w.parse(b[at:]); k != w.key {
						continue
					}
				}
				if s.taken(m, base+x, c) || !w.follows(s, m, c, base+x, pos, sure) {
					continue
				}
				slack, ok := w.joint(s, m, c, base+x, prev, pos)
				if !ok {
					continue
				}
				out, slacks = append(out, [2]int64{c, base + x}), append(slacks, slack)
			}
		}
		return len(out) < 32
	})
	return bySlack(out, slacks)
}

// bySlack ordnet die Fortsetzungen: zuerst die, bei denen die Tondaten fast nahtlos anschließen. Gibt es genau eine
// solche, bleibt nur sie.
func bySlack(c [][2]int64, slack []int) [][2]int64 {
	var tight, loose [][2]int64
	for i, x := range c {
		if slack[i] < 4 {
			tight = append(tight, x)
		} else {
			loose = append(loose, x)
		}
	}
	if len(tight) == 1 {
		return tight
	}
	return append(tight, loose...)
}

// joint prüft die Naht selbst: bei AC-3 die Prüfsumme des durchtrennten Rahmens, bei MP3, ob die Tondaten der Rahmen
// davor und dahinter aneinanderpassen. slack: ungenutzte Bytes dazwischen, 0 = nahtlos.
func (w mpegWalker) joint(s *songSolver, m *fragMap, border, x, prev, pos int64) (slack int, ok bool) {
	n := m.clone()
	n.cut(border, x)
	r := &fragReader{s.src, n}
	if w.key>>16 >= 3 {
		at := prev
		if border >= pos {
			at = pos
		}
		b := rd(r, at, 8)
		if len(b) < 8 {
			return 0, false
		}
		l, _ := w.parse(b)
		b = rd(r, at, l)
		return 0, len(b) == l && l > 2 && ac3Intact(b)
	}
	if w.key>>16 != 1 || w.frames < 2 {
		return 0, true
	}
	for i, at := 0, prev; i < 3; i++ { // drei Nähte: Die Tondaten reichen über mehrere Rahmen
		a := rd(r, at, 64)
		if len(a) < 64 {
			break
		}
		la, k := w.parse(a)
		b := rd(r, at+int64(la), 64)
		if k != w.key || len(b) < 64 {
			break
		}
		lb, k := w.parse(b)
		if k != w.key {
			break
		}
		d, known := mpegSlack(a, la, b, lb)
		if !known {
			break
		}
		if d < 0 {
			return 0, false
		}
		if i == 0 {
			slack = d
		}
		at += int64(la)
	}
	return slack, true
}

// follows prüft, ob die Aufnahme bei x weitergeht und dort wirklich ein Bruchstück beginnt: Führt der Cluster davor
// schon Rahmen bis hierher, ist es die Mitte eines anderen Lieds.
func (w mpegWalker) follows(s *songSolver, m *fragMap, border, x, pos int64, sure int) bool {
	n := m.clone()
	n.cut(border, x)
	r := &fragReader{s.src, n}
	for q, i := pos, 0; i < sure; i++ {
		l, res := w.step(r, q)
		if res == stepBroken {
			return false
		}
		if res == stepDone {
			break
		}
		q += l
	}
	at := x + pos - border
	from := max64(at-4<<10, 0)
	b := rd(s.src, from, int(at-from)+8)
	for p := int64(0); p+8 <= int64(len(b)) && from+p < min64(at, x); p++ {
		if b[p] != 0xFF && b[p] != 0x0B {
			continue
		}
		if l, k := w.parse(b[p:]); k == w.key && from+p+int64(l) == at {
			return false
		}
	}
	return true
}

// ---------- Ogg ----------

type oggWalker struct {
	last map[uint32]uint32
	open int
	body bool
}

func (w oggWalker) proven() bool { return true }

func (w oggWalker) step(r Reader, pos int64) (int64, stepResult) {
	p, ok := oggAt(r, pos, false)
	if !ok {
		return 0, stepBroken
	}
	seq, known := w.last[p.serial]
	if first := p.flags&2 != 0; first && (w.body || known) || !first && (!known || p.seq != seq+1) {
		return 0, stepBroken
	}
	if _, ok = oggAt(r, pos, true); !ok {
		return 0, stepBroken
	}
	if p.flags&4 != 0 && w.open <= 1 {
		return p.size, stepDone
	}
	return p.size, stepOK
}

func (w oggWalker) take(r Reader, pos int64) songWalker {
	p, _ := oggAt(r, pos, false)
	last := make(map[uint32]uint32, len(w.last)+1)
	for k, v := range w.last {
		last[k] = v
	}
	last[p.serial] = p.seq
	w.last = last
	if p.flags&2 != 0 {
		w.open++
	} else {
		w.body = true
	}
	if p.flags&4 != 0 {
		w.open--
	}
	return w
}

func (w oggWalker) resume(s *songSolver, m *fragMap, _, pos int64) [][2]int64 {
	const maxPage = 27 + 255 + 255*255
	isNext := func(b []byte, skip uint32) bool {
		if len(b) < 27 || b[4] != 0 || b[5]&2 != 0 {
			return false
		}
		seq, known := w.last[binary.LittleEndian.Uint32(b[14:])]
		return known && binary.LittleEndian.Uint32(b[18:]) == seq+1+skip
	}
	if out := s.units(m, w, pos, maxPage, []byte("OggS"), isNext); len(out) > 0 {
		return out
	}
	if p, ok := oggAt(&fragReader{s.src, m}, pos, false); ok && p.flags&4 != 0 {
		return s.lastUnit(m, w, pos, p.size)
	}
	return nil
}

// ---------- FLAC ----------

type flacWalker struct {
	st      flacStream
	samples int64
	head    [4]byte // Anfang des letzten Rahmens: gleich bis zum vorletzten
	number  uint64
	frames  int
}

func (w flacWalker) proven() bool { return true }

func (w flacWalker) step(r Reader, pos int64) (int64, stepResult) {
	b := rd(r, pos, int(w.st.window()))
	l, n := parseFlacFrame(b, &w.st)
	if l <= 0 {
		return 0, stepBroken
	}
	if w.frames > 0 {
		if num, _ := flacNumber(b[4:]); num != w.number+w.advance() {
			return 0, stepBroken
		}
	}
	if w.samples+int64(n) >= w.st.total {
		return int64(l), stepDone
	}
	return int64(l), stepOK
}

// advance: um so viel steigt die Nummer je Rahmen – um 1 oder, bei veränderlicher Blockgröße, um die Abtastwerte.
func (w flacWalker) advance() uint64 {
	if w.head[1]&1 == 0 {
		return 1
	}
	return uint64(w.samples) - w.number
}

func (w flacWalker) take(r Reader, pos int64) songWalker {
	b := rd(r, pos, int(w.st.window()))
	_, n := parseFlacFrame(b, &w.st)
	copy(w.head[:], b)
	w.number, _ = flacNumber(b[4:])
	w.samples += int64(n)
	w.frames++
	return w
}

func (w flacWalker) resume(s *songSolver, m *fragMap, _, pos int64) [][2]int64 {
	if w.frames == 0 || w.head[1]&1 != 0 {
		return nil // die Nummer des übernächsten Rahmens ist bei veränderlicher Blockgröße unbekannt
	}
	isNext := func(b []byte, skip uint32) bool {
		if len(b) < 16 {
			return false
		}
		n, l := flacNumber(b[4:])
		return l > 0 && n == w.number+1+uint64(skip)
	}
	if out := s.units(m, w, pos, w.st.window(), w.head[:2], isNext); len(out) > 0 {
		return out
	}
	if w.st.total-w.samples <= int64(w.st.maxBlock) {
		return s.lastUnit(m, w, pos, w.st.window())
	}
	return nil
}

// flacNumber liest die Nummer im Rahmenkopf (wie UTF-8, bis 7 Byte); l = 0: ungültig.
func flacNumber(b []byte) (v uint64, l int) {
	if len(b) == 0 {
		return 0, 0
	}
	c := b[0]
	if c < 0x80 {
		return uint64(c), 1
	}
	for l = 2; l <= 7 && c>>(7-uint(l))&1 != 0; l++ {
	}
	if c&0xC0 != 0xC0 || l > 7 || len(b) < l {
		return 0, 0
	}
	v = uint64(c) & (1<<(7-uint(l)) - 1)
	for _, x := range b[1:l] {
		if x&0xC0 != 0x80 {
			return 0, 0
		}
		v = v<<6 | uint64(x&0x3F)
	}
	return v, l
}

// units sucht Fortsetzungen bei Formaten mit Nummer und Prüfsumme: Zuerst die übernächste Einheit (sie liegt ganz im
// neuen Bruchstück), dann alle Grenzen, mit denen die angefangene Einheit genau bis dorthin reicht. isNext(b, 0)
// erkennt die nächste, isNext(b, 1) die übernächste Einheit.
func (s *songSolver) units(m *fragMap, w songWalker, pos, maxUnit int64, magic []byte, isNext func([]byte, uint32) bool) (out [][2]int64) {
	borders := s.borders(pos, pos+maxUnit)
	try := func(border, x, h int64) {
		if x < 0 || s.taken(m, x, border) {
			return
		}
		n := m.clone()
		n.cut(border, x)
		if l, res := w.step(&fragReader{s.src, n}, pos); res != stepBroken && pos+l == border+h-x {
			out = append(out, [2]int64{border, x})
		}
	}
	s.scan(m.disk(pos), 512, func(base int64, b []byte, n int64) bool {
		for p := 0; ; p++ {
			i := bytes.Index(b[p:], magic)
			if i < 0 || int64(p+i) >= n {
				return len(out) == 0
			}
			p += i
			h := base + int64(p)
			if len(borders) > 0 && borders[0] == pos && (h-s.off)%s.cluster == 0 && isNext(b[p:], 0) {
				// genau zwischen zwei Einheiten getrennt
				if _, res := w.step(s.src, h); res != stepBroken && !s.taken(m, h, pos) {
					out = append(out, [2]int64{pos, h})
				}
			}
			if !isNext(b[p:], 1) {
				continue
			}
			for x := s.off + (h-s.off)/s.cluster*s.cluster; x > h-maxUnit; x -= s.cluster {
				for _, border := range borders {
					if border > pos {
						try(border, x, h)
					}
				}
			}
		}
	})
	return out
}

// lastUnit: Die Trennung liegt in der letzten Einheit; dahinter kommt keine mehr, nach der sich suchen ließe. Hier wird
// jeder Cluster probiert, die Prüfsumme entscheidet.
func (s *songSolver) lastUnit(m *fragMap, w songWalker, pos, size int64) (out [][2]int64) {
	borders := s.borders(pos+1, pos+size-1)
	s.scan(m.disk(pos), 0, func(base int64, _ []byte, n int64) bool {
		for x := base; x < base+n; x += s.cluster {
			for _, b := range borders {
				if s.taken(m, x, b) {
					continue
				}
				c := m.clone()
				c.cut(b, x)
				if _, res := w.step(&fragReader{s.src, c}, pos); res == stepDone {
					out = append(out, [2]int64{b, x})
					return false
				}
			}
		}
		return true
	})
	return out
}

// ---------- Erkennen ----------

// songBroken meldet, ob das am Stück gelesene Lied (l Bytes ab off) unvollständig ist oder Fremdes enthält, und bis
// wohin es sicher in Ordnung ist.
func songBroken(r Reader, off, l, max int64, ext, kind string, fl *flacScan) (clean int64, broken bool) {
	switch ext {
	case "ogg":
		s := scanOgg(r, off, max)
		if s.gaps > 0 || !s.closed {
			return s.clean, true
		}
		_, ok := oggAt(r, s.clean-1, true) // hinter der letzten Seite fällt eine Trennung sonst nicht auf
		return s.clean, !ok
	case "flac":
		if fl == nil {
			return 0, false
		}
		return fl.clean, fl.gaps > 0 || !fl.whole && fl.total > 0
	case "mp3", "aac", "ac3":
		if kind == "flac" || kind == "tta" {
			return 0, false
		}
	default:
		return 0, false
	}
	first, w := songStart(r, off, max, ext)
	mw, ok := w.(mpegWalker)
	if !ok {
		return 0, false
	}
	s := scanFrames(r, first, off+max, mw.want, mw.parse)
	if mw.want > 0 {
		return s.clean, s.gaps > 0 || s.frames < mw.want
	}
	return s.clean, s.gaps > 0 || !cleanEnd(r, off+l, off+max)
}
