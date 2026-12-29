package carve

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"

	"github.com/flexit01/festplatten/internal/num"
)

// Zerstückelte MP4/MOV-Videos zusammensetzen.
//
// Das Inhaltsverzeichnis eines Videos (moov) nennt für jedes Bild Lage (stco/co64 + stsc)
// und Größe (stsz) in der Datei. Ein H.264/H.265-Bild besteht aus NAL-Einheiten, jede mit
// Längenfeld und Kopf. Liegt die Datei am Stück, ergeben die Längenfelder in jedem Bild genau
// dessen Größe. Endet ein Bruchstück, bricht diese Kette an der Grenze: Die Grenze liegt dann
// zwischen dem letzten bestätigten NAL-Kopf und dem ersten falschen. Gesucht wird der Datenträger
// nach der Stelle, an der die Kette weitergeht – und zwar nicht nur ein Bild weit, sondern über
// mehrere vollständige Bilder mit genau den Größen aus dem Inhaltsverzeichnis. Andere Videos
// derselben Kamera bestehen diese Prüfung nicht, weil ihre Bildgrößen andere sind.
//
// Was die Struktur nicht entscheiden kann: Liegt eine Grenze mitten in den Nutzdaten eines
// großen Bildes, ist nicht feststellbar, ob die Bytes zwischen letztem Kopf und Grenze noch
// aus dem alten oder schon aus dem neuen Bruchstück stammen. Solche Stellen werden gezählt und
// das Ergebnis dann als Hypothese gekennzeichnet (Nachweis nennt die unsicheren Bytes).

type mp4Sample struct{ off, size int64 }

type mp4Layout struct {
	moovOff, moovLen int64
	mdatOff, mdatHdr int64 // Beginn der mdat-Box und Länge ihres Kopfes
	mdatLen          int64
	size             int64
	video            []mp4Sample // alle prüfbaren Videobilder, nach Offset
	nalLen           int
	hevc             bool
	minChunk         int64       // kleinster Chunk-Offset aller Spuren
	maxEnd           int64       // Ende des letzten Chunks aller Spuren
	audio            []mp4Sample // Tonblöcke, nur bei reiner Musik
	alac             bool
	unchecked        int // Bilder anderer Spuren/Codecs (nicht prüfbar)
}

// mp4Boxes ruft fn für jede Box in b auf (Typ, Nutzdaten, Beginn der Box in b).
func mp4Boxes(b []byte, fn func(typ string, p []byte, at int) bool) bool {
	for i := 0; i+8 <= len(b); {
		sz := int64(binary.BigEndian.Uint32(b[i:]))
		h := 8
		switch sz {
		case 1:
			if i+16 > len(b) {
				return false
			}
			sz, h = int64(binary.BigEndian.Uint64(b[i+8:])), 16
		case 0:
			sz = int64(len(b) - i)
		}
		if sz < int64(h) || sz > int64(len(b)-i) {
			return false
		}
		if !fn(string(b[i+4:i+8]), b[i+h:i+int(sz)], i) {
			return true
		}
		i += int(sz)
	}
	return true
}

func mp4Child(b []byte, typ string) []byte {
	var out []byte
	mp4Boxes(b, func(t string, p []byte, _ int) bool {
		if t == typ {
			out = p
			return false
		}
		return true
	})
	return out
}

const mp4MaxSamples = 20 << 20

// parseMoov liest aus den Nutzdaten der moov-Box die Lage aller Bilder.
func parseMoov(moov []byte) (*mp4Layout, error) {
	l := &mp4Layout{minChunk: -1}
	var err error
	hasVideo := false
	mp4Boxes(moov, func(t string, trak []byte, _ int) bool {
		if t != "trak" {
			return true
		}
		mdia := mp4Child(trak, "mdia")
		hdlr := mp4Child(mdia, "hdlr")
		stbl := mp4Child(mp4Child(mdia, "minf"), "stbl")
		if len(hdlr) < 12 || stbl == nil {
			return true
		}
		video := string(hdlr[8:12]) == "vide"
		samples, e := mp4TrackSamples(stbl)
		hasVideo = hasVideo || video && len(samples) > 1 // ein einzelnes Bild ist das Titelbild
		if e != nil {
			err = e
			return false
		}
		for _, s := range samples {
			if l.minChunk < 0 || s.off < l.minChunk {
				l.minChunk = s.off
			}
			if s.off+s.size > l.maxEnd {
				l.maxEnd = s.off + s.size
			}
		}
		nl, hevc := 0, false
		if video {
			nl, hevc = mp4CodecNAL(mp4Child(stbl, "stsd"))
		}
		if codec := mp4AudioCodec(mp4Child(stbl, "stsd")); len(samples) > 0 && codec != "" && string(hdlr[8:12]) == "soun" && l.audio == nil {
			l.audio, l.alac = samples, codec == "alac"
		}
		if nl == 0 || (len(l.video) > 0 && (nl != l.nalLen || hevc != l.hevc)) {
			l.unchecked += len(samples)
			return true
		}
		l.nalLen, l.hevc = nl, hevc
		l.video = append(l.video, samples...)
		return true
	})
	if err != nil {
		return nil, err
	}
	list := l.video
	if len(list) > 0 {
		l.audio = nil
	} else if list = l.audio; len(list) == 0 || hasVideo {
		return nil, fmt.Errorf("weder prüfbares H.264/H.265-Video noch AAC/ALAC-Musik")
	}
	sort.Slice(list, func(i, j int) bool { return list[i].off < list[j].off })
	for i := 1; i < len(list); i++ {
		if list[i].off < list[i-1].off+list[i-1].size {
			return nil, fmt.Errorf("Bilder überlappen")
		}
	}
	return l, nil
}

// mp4AudioCodec: "aac", "alac" oder "" (anderes).
func mp4AudioCodec(stsd []byte) (codec string) {
	if len(stsd) < 8 {
		return ""
	}
	mp4Boxes(stsd[8:], func(t string, _ []byte, _ int) bool {
		codec = map[string]string{"mp4a": "aac", "alac": "alac"}[t]
		return false
	})
	return codec
}

// mp4CodecNAL liefert die Länge der NAL-Längenfelder (1, 2 oder 4) für avc1/hvc1.
func mp4CodecNAL(stsd []byte) (int, bool) {
	if len(stsd) < 8 {
		return 0, false
	}
	nl, hevc := 0, false
	mp4Boxes(stsd[8:], func(t string, e []byte, _ int) bool {
		if len(e) < 78 {
			return false
		}
		switch t {
		case "avc1", "avc3":
			if c := mp4Child(e[78:], "avcC"); len(c) >= 5 {
				nl = int(c[4]&3) + 1
			}
		case "hvc1", "hev1":
			if c := mp4Child(e[78:], "hvcC"); len(c) >= 22 {
				nl, hevc = int(c[21]&3)+1, true
			}
		}
		return false
	})
	if nl == 3 {
		nl = 0
	}
	return nl, hevc
}

func mp4TrackSamples(stbl []byte) ([]mp4Sample, error) {
	stsz := mp4Child(stbl, "stsz")
	stsc := mp4Child(stbl, "stsc")
	var chunks []int64
	if co := mp4Child(stbl, "stco"); len(co) >= 8 {
		n := num.Len(binary.BigEndian.Uint32(co[4:]))
		if n > mp4MaxSamples || 8+4*n > len(co) {
			return nil, fmt.Errorf("stco beschädigt")
		}
		for i := 0; i < n; i++ {
			chunks = append(chunks, int64(binary.BigEndian.Uint32(co[8+4*i:])))
		}
	} else if co := mp4Child(stbl, "co64"); len(co) >= 8 {
		n := num.Len(binary.BigEndian.Uint32(co[4:]))
		if n > mp4MaxSamples || 8+8*n > len(co) {
			return nil, fmt.Errorf("co64 beschädigt")
		}
		for i := 0; i < n; i++ {
			chunks = append(chunks, int64(binary.BigEndian.Uint64(co[8+8*i:])))
		}
	}
	if len(stsz) < 12 || len(stsc) < 8 || len(chunks) == 0 {
		return nil, nil
	}
	fixed := int64(binary.BigEndian.Uint32(stsz[4:]))
	count := num.Len(binary.BigEndian.Uint32(stsz[8:]))
	if count > mp4MaxSamples || (fixed == 0 && 12+4*count > len(stsz)) {
		return nil, fmt.Errorf("stsz beschädigt")
	}
	size := func(i int) int64 {
		if fixed != 0 {
			return fixed
		}
		return int64(binary.BigEndian.Uint32(stsz[12+4*i:]))
	}
	ne := num.Len(binary.BigEndian.Uint32(stsc[4:]))
	if ne <= 0 || ne > (len(stsc)-8)/12 {
		return nil, fmt.Errorf("stsc beschädigt")
	}
	var out []mp4Sample
	si := 0
	for e := 0; e < ne && si < count; e++ {
		first := num.Len(binary.BigEndian.Uint32(stsc[8+12*e:])) - 1
		spc := num.Len(binary.BigEndian.Uint32(stsc[12+12*e:]))
		last := len(chunks)
		if e+1 < ne {
			last = num.Len(binary.BigEndian.Uint32(stsc[8+12*(e+1):])) - 1
		}
		if first < 0 || last > len(chunks) || spc <= 0 || spc > mp4MaxSamples {
			return nil, fmt.Errorf("stsc beschädigt")
		}
		for c := first; c < last && si < count; c++ {
			off := chunks[c]
			for k := 0; k < spc && si < count; k++ {
				sz := size(si)
				out = append(out, mp4Sample{off, sz})
				off += sz
				si++
			}
		}
	}
	return out, nil
}

// nalHeaderOK prüft den NAL-Kopf (H.264: 1 Byte, H.265: 2 Byte).
func (l *mp4Layout) nalHeaderOK(h []byte) bool {
	if l.hevc {
		if len(h) < 2 || h[0]&0x80 != 0 {
			return false
		}
		t := h[0] >> 1 & 0x3f
		layer := (h[0]&1)<<5 | h[1]>>3
		return t <= 40 && !(t >= 10 && t <= 15) && !(t >= 22 && t <= 31) && layer == 0 && h[1]&7 != 0
	}
	if len(h) < 1 || h[0]&0x80 != 0 {
		return false
	}
	t, ref := h[0]&0x1f, h[0]>>5&3
	switch {
	case t == 0 || t >= 24 || (t >= 16 && t <= 18):
		return false
	case t == 5:
		return ref != 0
	case t == 6 || (t >= 9 && t <= 12):
		return ref == 0
	}
	return true
}

func (l *mp4Layout) hdrLen() int {
	if l.hevc {
		return 2
	}
	return 1
}

// walk prüft die NAL-Kette eines Bildes ab p. Liefert, ob es bis zum Bildende passt, das Ende
// des letzten bestätigten Kopfes, die Lage des fehlerhaften Kopfes (bei Fehler), die Zahl der
// bestätigten Köpfe und die Nutzdaten des letzten bestätigten NAL.
func (l *mp4Layout) walk(get func(off int64, n int) []byte, s mp4Sample, p int64) (ok bool, lastGood, failAt int64, heads int, payA, payB int64) {
	end := s.off + s.size
	need := l.nalLen + l.hdrLen()
	lastGood, payA, payB = -1, -1, -1
	for p < end {
		if p+int64(need) > end {
			return false, lastGood, p, heads, payA, payB
		}
		h := get(p, need)
		if len(h) < need {
			return false, lastGood, p, heads, payA, payB
		}
		var n int64
		for _, c := range h[:l.nalLen] {
			n = n<<8 | int64(c)
		}
		if n < int64(l.hdrLen()) || p+int64(l.nalLen)+n > end || !l.nalHeaderOK(h[l.nalLen:]) {
			return false, lastGood, p, heads, payA, payB
		}
		heads++
		lastGood = p + int64(need)
		payA, payB = lastGood, p+int64(l.nalLen)+n
		p = payB
	}
	return true, lastGood, -1, heads, payA, payB
}

// mp4Top liest die obersten Boxen ab disk0 am Stück: Lage von moov und mdat.
func mp4Top(r Reader, disk0, max int64) (moovOff, moovLen, mdatOff, mdatHdr, mdatLen, end int64) {
	moovOff, mdatOff = -1, -1
	valid := map[string]bool{"ftyp": true, "moov": true, "mdat": true, "free": true, "skip": true, "wide": true, "uuid": true, "pnot": true, "PICT": true, "pdin": true}
	pos := int64(0)
	for i := 0; i < 64 && pos < max; i++ {
		b := rd(r, disk0+pos, 16)
		if len(b) < 8 {
			break
		}
		sz, h := int64(binary.BigEndian.Uint32(b)), int64(8)
		typ := string(b[4:8])
		if !valid[typ] || (i == 0 && typ != "ftyp") {
			break
		}
		if sz == 1 && len(b) >= 16 {
			sz, h = int64(binary.BigEndian.Uint64(b[8:])), 16
		}
		if sz < h || sz > max-pos {
			break
		}
		switch typ {
		case "moov":
			if moovOff < 0 {
				moovOff, moovLen = pos, sz
			}
		case "mdat":
			if mdatOff < 0 {
				mdatOff, mdatHdr, mdatLen = pos, h, sz
			}
		}
		pos += sz
		end = pos
	}
	return
}

// mp4MaxMoov begrenzt die gelesene Größe eines Inhaltsverzeichnisses.
const mp4MaxMoov = 256 << 20

func readMoov(r Reader, disk int64) (*mp4Layout, int64, error) {
	h := rd(r, disk, 16)
	if len(h) < 16 || string(h[4:8]) != "moov" {
		return nil, 0, fmt.Errorf("kein moov")
	}
	sz, hl := int64(binary.BigEndian.Uint32(h)), int64(8)
	if sz == 1 {
		sz, hl = int64(binary.BigEndian.Uint64(h[8:])), 16
	}
	if sz <= hl || sz > mp4MaxMoov {
		return nil, 0, fmt.Errorf("moov-Größe unplausibel")
	}
	b := rd(r, disk+hl, int(sz-hl))
	if int64(len(b)) < sz-hl {
		return nil, 0, fmt.Errorf("moov abgeschnitten")
	}
	l, err := parseMoov(b)
	return l, sz, err
}

// isMoovAt erkennt den Beginn einer moov-Box (für die Suche nach dem Inhaltsverzeichnis).
func isMoovAt(b []byte) bool {
	if len(b) < 16 || string(b[4:8]) != "moov" {
		return false
	}
	sz := binary.BigEndian.Uint32(b)
	c := string(b[12:16])
	return (sz == 1 || sz >= 16) && (c == "mvhd" || c == "prfl" || c == "cmov" || c == "udta" || c == "meta" || c == "iods" || c == "trak")
}

// fragOpts begrenzt die Suche nach Bruchstücken.
type fragOpts struct {
	Window int64 // so weit vor und hinter dem bisherigen Ende suchen (Standard 1 GiB)
	// Clustergröße und Lage der Cluster (Position eines Clusterbeginns) laut Dateisystem;
	// 0 = unbekannt. Bruchstücke beginnen immer an Clustergrenzen – das entscheidet Grenzen,
	// die der Dateiinhalt allein offen lässt.
	Cluster, Heap int64
}

// p2 liefert die größte Zweierpotenz (höchstens 1 MiB), die x teilt.
func p2(x int64) int64 {
	if x == 0 {
		return 1 << 20
	}
	v := x & -x
	if v < 0 || v > 1<<20 {
		v = 1 << 20
	}
	return v
}

// pickBoundary wählt aus gleichwertigen Grenzen (gleiche Verschiebung d = Datenträger − Datei)
// die richtige: mit bekannter Clustergeometrie die einzige auf einem Clusterbeginn, sonst die
// am stärksten ausgerichtete. Liefert Grenze, unsichere Bytes, und ob die Geometrie entschied.
func pickBoundary(class []int64, d, disk0 int64, o fragOpts, src Reader, m *fragMap) (int64, int64, bool) {
	if len(class) == 1 {
		return class[0], 0, false
	}
	// Inhalt: Zwischen den Kandidaten stammen die Blöcke entweder noch aus dem alten Stück oder
	// schon aus dem neuen. Komprimierte Videodaten sind fast zufällig verteilt; liegt auf einer
	// Seite Leeres, Text oder anderes deutlich Strukturiertes, ist sie unwahrscheinlich.
	if src != nil && m != nil {
		var ok []int64
		for _, b := range class {
			fits := true
			for k := class[0]; k < class[len(class)-1] && fits; k += fragBlock {
				at := m.disk(k)
				if k >= b {
					at = k + d
				}
				fits = denseBlock(src, at)
			}
			if fits {
				ok = append(ok, b)
			}
		}
		// Nur die Wahl wird besser – bewiesen ist sie nicht (auch echte Daten können leer sein,
		// z. B. Stille in unkomprimiertem Ton): Die Bytes bleiben als unsicher gezählt.
		if len(ok) > 0 && len(ok) < len(class) {
			return ok[len(ok)-1], class[len(class)-1] - class[0], false
		}
	}
	span := class[len(class)-1] - class[0]
	if o.Cluster >= 2*fragBlock {
		var on []int64
		for _, b := range class {
			if b%o.Cluster == 0 && ((b+d-o.Heap)%o.Cluster+o.Cluster)%o.Cluster == 0 {
				on = append(on, b)
			}
		}
		if len(on) == 1 {
			return on[0], 0, true
		}
		if len(on) > 1 {
			return on[len(on)-1], on[len(on)-1] - on[0], false
		}
	}
	// Ohne Geometrie: Dateisysteme legen Cluster (4–1024 KiB) ausgerichtet ab; die Grenze ist
	// darum wahrscheinlich die am stärksten ausgerichtete – bewiesen ist das nicht.
	lim := p2(d - disk0)
	best, bestA := class[len(class)-1], int64(0)
	for _, b := range class {
		a := p2(b)
		if a > lim {
			a = lim
		}
		if a >= bestA {
			best, bestA = b, a
		}
	}
	return best, span, false
}

func (o fragOpts) window() int64 {
	if o.Window <= 0 {
		return 1 << 30
	}
	return o.Window
}

// fragResult ist eine gelungene Zusammensetzung.
type fragResult struct {
	m      *fragMap
	frags  int   // Zahl der Bruchstücke
	unsure int64 // Bytes, deren Herkunft die Struktur nicht entscheidet
	proof  string
	moov   int64 // Datenträgerposition des verwendeten Inhaltsverzeichnisses
}

func (r *fragResult) class() string {
	if r.unsure > 0 {
		return ClassHypothesis
	}
	return ClassReconstructed
}

// mp4Contiguous prüft das Video am Stück (ohne Zusammensetzen) an probes verteilten Bildern;
// probes <= 0: alle. ok=false bei fehlendem/unbrauchbarem Inhaltsverzeichnis.
func mp4Contiguous(src Reader, disk0, max int64, probes int) (intact, ok bool) {
	moovOff, _, mdatOff, mdatHdr, mdatLen, end := mp4Top(src, disk0, max)
	if moovOff < 0 || end <= 0 {
		return false, false
	}
	l, _, err := readMoov(src, disk0+moovOff)
	if err != nil || l.minChunk < 0 || l.maxEnd > end {
		return false, false
	}
	if mdatOff >= 0 && (l.minChunk < mdatOff+mdatHdr || l.maxEnd > mdatOff+mdatLen) {
		return false, false
	}
	if l.audio != nil {
		return l.audioIntact(&fragReader{src, newFragMap(disk0, end)}, probes), true
	}
	w := newWindow(&fragReader{src, newFragMap(disk0, end)}, end)
	step := 1
	if probes > 0 && len(l.video) > probes {
		step = len(l.video) / probes
	}
	for i := 0; i < len(l.video); i += step {
		if ok, _, _, _, _, _ := l.walk(w.at, l.video[i], l.video[i].off); !ok {
			return false, true
		}
	}
	if ok, _, _, _, _, _ := l.walk(w.at, l.video[len(l.video)-1], l.video[len(l.video)-1].off); !ok {
		return false, true
	}
	return true, true
}

// reassembleMP4 setzt das Video ab disk0 zusammen. moovs sind Fundstellen von moov-Boxen auf
// dem Datenträger (für Videos, deren Inhaltsverzeichnis hinter den Bilddaten liegt).
func reassembleMP4(src Reader, devSize, disk0 int64, moovs []int64, o fragOpts, stop func() bool) (*fragResult, bool) {
	// Grenze: die ganze Datenträgergröße – zerstückelt kann die Datei über das Ende hinausreichen
	// (Fortsetzung weiter vorne).
	moovOff, moovLen, mdatOff, mdatHdr, mdatLen, end := mp4Top(src, disk0, devSize)
	var cands []struct {
		l    *mp4Layout
		disk int64
		off  int64
		len  int64
	}
	if moovOff >= 0 {
		if l, _, err := readMoov(src, disk0+moovOff); err == nil {
			cands = append(cands, struct {
				l         *mp4Layout
				disk, off int64
				len       int64
			}{l, disk0 + moovOff, moovOff, moovLen})
		}
	} else if mdatOff >= 0 {
		// Inhaltsverzeichnis hinter den Bilddaten: es liegt in der Datei bei mdat-Ende, auf dem
		// Datenträger daher bei ≡ disk0 + mdat-Ende (mod fragBlock).
		want := mdatOff + mdatLen
		near := append([]int64(nil), moovs...)
		sort.Slice(near, func(i, j int) bool { return abs64(near[i]-disk0) < abs64(near[j]-disk0) })
		for _, p := range near {
			if p == disk0 || ((p-disk0-want)%fragBlock+fragBlock)%fragBlock != 0 {
				continue
			}
			l, sz, err := readMoov(src, p)
			if err != nil || l.minChunk != mdatOff+mdatHdr || l.maxEnd > want {
				continue
			}
			cands = append(cands, struct {
				l         *mp4Layout
				disk, off int64
				len       int64
			}{l, p, want, sz})
			if len(cands) >= 4 {
				break
			}
		}
	}
	for _, c := range cands {
		c.l.moovOff, c.l.moovLen = c.off, c.len
		c.l.mdatOff, c.l.mdatHdr, c.l.mdatLen = mdatOff, mdatHdr, mdatLen
		c.l.size = c.off + c.len
		if mdatOff >= 0 && mdatOff+mdatLen > c.l.size {
			c.l.size = mdatOff + mdatLen
		}
		if end > c.l.size && moovOff >= 0 {
			c.l.size = end
		}
		if c.l.maxEnd > c.l.size || (mdatOff >= 0 && c.l.minChunk < mdatOff+mdatHdr) {
			continue
		}
		pass := mp4Pass
		if c.l.audio != nil {
			pass = m4aPass
		}
		if r, ok := pass(src, devSize, disk0, c.l, c.disk, o, stop); ok {
			return r, true
		}
	}
	return nil, false
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

// mp4Pass prüft alle Bilder in Dateireihenfolge und setzt an jeder Bruchstückgrenze das
// passende Folgestück ein.
func mp4Pass(src Reader, devSize, disk0 int64, l *mp4Layout, moovDisk int64, o fragOpts, stop func() bool) (*fragResult, bool) {
	m := newFragMap(disk0, l.size)
	tail := moovDisk - l.moovOff // Verschiebung des Schlussstücks (moov hinter den Bilddaten)
	hasTail := moovDisk != disk0+l.moovOff
	res := &fragResult{moov: moovDisk}
	verified := l.mdatOff + l.mdatHdr
	if l.mdatOff < 0 {
		verified = l.minChunk
	}
	payA, payB := int64(-1), int64(-1)
	heads, geo := 0, 0
	w := newWindow(&fragReader{src, m}, l.size)
	lastI, lastFail := -1, int64(-1)
	for i := 0; i < len(l.video); {
		s := l.video[i]
		ok, lg, fail, h, pa, pb := l.walk(w.at, s, s.off)
		if ok {
			heads += h
			if lg > verified {
				verified, payA, payB = lg, pa, pb
			}
			i++
			continue
		}
		L, F := verified, fail+int64(l.nalLen+l.hdrLen())-1
		if lg > L {
			L, payA, payB = lg, pa, pb
		}
		var bs []int64
		for b := (L + fragBlock - 1) / fragBlock * fragBlock; b <= F; b += fragBlock {
			if b > 0 {
				bs = append(bs, b)
			}
		}
		bs = m.onDev(bs, devSize)
		if len(bs) == 0 || len(m.ext) > 4096 || (i == lastI && fail == lastFail) {
			return nil, false
		}
		lastI, lastFail = i, fail
		b, x, unsure, found := mp4Next(src, devSize, m, l, i, fail, bs, L, payA, payB, tail, hasTail, o, stop, &geo)
		if !found {
			return nil, false
		}
		res.unsure += unsure
		m.cut(b, x)
		w = newWindow(&fragReader{src, m}, l.size)
	}
	// Schlussstück mit dem Inhaltsverzeichnis an seinen Platz.
	if hasTail && m.disk(l.moovOff) != moovDisk {
		var bs []int64
		for b := (verified + fragBlock - 1) / fragBlock * fragBlock; b <= l.moovOff; b += fragBlock {
			bs = append(bs, b)
		}
		bs = m.onDev(bs, devSize)
		if len(bs) == 0 {
			return nil, false
		}
		// Unsicher sind die Bytes zwischen letztem geprüftem Kopf und der Grenze.
		b, unsure, g := pickBoundary(bs, tail, disk0, o, src, m)
		res.unsure += unsure
		if g {
			geo++
		}
		m.cut(b, b+tail)
	}
	// Abschlussprüfung aller Bilder mit der fertigen Zuordnung.
	w = newWindow(&fragReader{src, m}, l.size)
	for _, s := range l.video {
		if ok, _, _, _, _, _ := l.walk(w.at, s, s.off); !ok {
			return nil, false
		}
	}
	res.m, res.frags = m, len(m.ext)
	res.proof = fmt.Sprintf("%d Bruchstücke; alle %d Videobilder (%d NAL-Köpfe) passen genau zu Lage und Größe laut Inhaltsverzeichnis", res.frags, len(l.video), heads)
	if l.unchecked > 0 {
		res.proof += fmt.Sprintf("; %d Ton-/Datenblöcke ohne eigene Prüfung", l.unchecked)
	}
	if geo > 0 {
		res.proof += fmt.Sprintf("; %d Grenze(n) mitten in Bilddaten über die Clustergröße des Dateisystems (%d KiB) festgelegt", geo, o.Cluster>>10)
	}
	if res.unsure > 0 {
		res.proof += fmt.Sprintf("; Herkunft von %d Bytes an den Grenzen nicht eindeutig (Grenze an der wahrscheinlichsten Clustergrenze angenommen)", res.unsure)
	}
	return res, true
}

// mp4Next sucht das Folgestück für die Grenze bs (Kandidaten im Dateioffset). Geprüft wird ab
// dem fehlerhaften Kopf bei fail in Bild i. Liefert Grenze, Datenträgerposition, unsichere Bytes.
func mp4Next(src Reader, devSize int64, m *fragMap, l *mp4Layout, i int, fail int64, bs []int64, L, payA, payB, tail int64, hasTail bool, o fragOpts, stop func() bool, geoUsed *int) (int64, int64, int64, bool) {
	old := newWindow(&fragReader{src, m}, l.size)
	// score prüft die Fortsetzung ab Grenze b bei Datenträgerposition x: so viele Köpfe
	// passen, bis die Kette bricht; complete = mindestens drei weitere Bilder vollständig (oder
	// bis zum letzten Bild). reach ist die Stelle des Kopfes, an dem die Kette bricht – liegt er
	// hinter dem ersten Block des neuen Stücks, kann dort schon die nächste Grenze sein
	// (kurzes Bruchstück); davor ist der Kandidat sicher falsch.
	need := int64(l.nalLen + l.hdrLen())
	score := func(b, x int64, at func(off int64, n int) []byte) (heads int, complete bool, reach int64) {
		get := func(off int64, n int) []byte {
			if off >= b {
				return at(x+off-b, n)
			}
			if off+int64(n) <= b {
				return old.at(off, n)
			}
			out := append([]byte(nil), old.at(off, int(b-off))...)
			return append(out, at(x, n-int(b-off))...)
		}
		s := l.video[i]
		ok, _, f, h, _, _ := l.walk(get, s, fail)
		heads += h
		if !ok {
			return heads, false, f
		}
		done := 0
		for j := i + 1; j < len(l.video); j++ {
			ok, _, f, h, _, _ := l.walk(get, l.video[j], l.video[j].off)
			heads += h
			if !ok {
				return heads, false, f
			}
			if done++; done >= 3 {
				return heads, true, -1
			}
		}
		return heads, true, -1
	}
	pick := func(b, x int64) (int64, int64, int64, bool) {
		// Alle Grenzen vor dem fehlerhaften Kopf ergeben mit derselben Verschiebung dieselbe
		// Prüfung: Die Herkunft der Bytes dazwischen ist strukturell nicht entscheidbar.
		d := x - b
		var class []int64
		for _, c := range bs {
			if c <= fail {
				class = append(class, c)
			}
		}
		if len(class) <= 1 || b > fail {
			return b, x, 0, true
		}
		// Nutzdaten enthalten nie 00 00 00/01/02 (Emulationsschutz) und enden nie auf 00:
		// Kandidaten, bei denen das so zusammengesetzte Stück dagegen verstößt, scheiden aus.
		var keep []int64
		for _, c := range class {
			if payA < 0 || nalPayloadOK(old, src, c, c+d, payA, payB, fail) {
				keep = append(keep, c)
			}
		}
		if len(keep) == 0 {
			keep = class
		}
		c, unsure, geo := pickBoundary(keep, d, m.ext[0].Disk, o, src, m)
		if geo {
			*geoUsed++
		}
		return c, c + d, unsure, true
	}
	direct := func(off int64, n int) []byte { return rd(src, off, n) }
	// 1. Schlussstück (Lage durch das Inhaltsverzeichnis bekannt)
	if hasTail {
		for _, b := range bs {
			x := b + tail
			if x < 0 || x >= devSize {
				continue
			}
			if _, ok, _ := score(b, x, direct); ok {
				return pick(b, x)
			}
		}
	}
	// 2. Fenster hinter und vor dem bisherigen Bruchstück
	cur := m.disk(L)
	win := o.window()
	ref := m.ext[0].Disk
	var bestB, bestX, bestReach int64
	best := 0
	better := func(b, x, reach int64, h int) bool {
		if reach != bestReach {
			return reach > bestReach
		}
		if h != best {
			return h > best
		}
		return abs64(x-cur) < abs64(bestX-cur)
	}
	try := func(from, to int64) bool {
		return fragDisk(src, devSize, from, to, ref, stop, func(x int64, at func(off int64, n int) []byte) bool {
			for _, b := range bs {
				if m.used(x, b) {
					continue
				}
				h, ok, reach := score(b, x, at)
				if ok {
					bestB, bestX, best = b, x, 1<<30
					return true
				}
				// Teilerfolg: Kette läuft über den ersten Block des neuen Stücks hinaus.
				if h >= 1 && reach+need > b+fragBlock && better(b, x, reach, h) {
					bestB, bestX, best, bestReach = b, x, h, reach
				}
			}
			return false
		})
	}
	if try(cur, cur+win) || try(cur-win, cur) {
		return pick(bestB, bestX)
	}
	if best > 0 {
		return pick(bestB, bestX)
	}
	return 0, 0, 0, false
}

// nalPayloadOK prüft die Nutzdaten des NAL [payA, payB) im Bereich vor dem fehlerhaften Kopf,
// wenn ab Dateioffset b die Bytes von Datenträgerposition x kommen.
func nalPayloadOK(old *window, src Reader, b, x, payA, payB, fail int64) bool {
	a, e := payA, payB
	if e > fail {
		e = fail
	}
	if e-a < 3 {
		return true
	}
	if e-a > 4<<20 {
		a = e - 4<<20
	}
	var buf []byte
	if b > a {
		buf = append(buf, old.at(a, int(minI64(b, e)-a))...)
	}
	from := b
	if from < a {
		from = a
	}
	if from < e {
		buf = append(buf, rd(src, x+from-b, int(e-from))...)
	}
	for i := 0; i+2 < len(buf); i++ {
		if buf[i] == 0 && buf[i+1] == 0 && buf[i+2] <= 2 {
			return false
		}
	}
	if e == payB && len(buf) > 0 && buf[len(buf)-1] == 0 {
		return false
	}
	k := len(buf)
	if k > fragBlock {
		k = fragBlock
	}
	return !bytes.Equal(buf[len(buf)-k:], make([]byte, k))
}
