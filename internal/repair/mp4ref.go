package repair

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/flexit01/festplatten/internal/num"
)

// RebuildInfo beschreibt eine Rekonstruktion mit Referenzaufnahme.
type RebuildInfo struct {
	Codec        string  // avc1, hvc1 …
	Frames       int     // gefundene Videobilder
	Keyframes    int     // davon Schlüsselbilder
	Seconds      float64 // Spieldauer
	Reordered    bool    // B-Frames: Darstellungsreihenfolge aus dem Bitstrom berechnet
	AudioSamples int     // PCM-Ton übernommen (0 = kein Ton)
	AudioNote    string  // warum der Ton fehlt
	Skipped      int64   // übersprungene Bytes (Ton, der nicht übernommen wurde, oder Fremddaten)
	Dropped      bool    // unvollständiges letztes Bild am Abbruch verworfen
}

// findMdat sucht die Mediendaten einer Aufnahme ohne Index und ihren Dateikopf (nil: fehlt oder unlesbar).
func findMdat(r io.ReaderAt, size int64) (mdat *topAtom, ftyp []byte, err error) {
	atoms := topLevel(r, size)
	for i := range atoms {
		a := atoms[i]
		switch a.typ {
		case "moov":
			return nil, nil, fmt.Errorf("die Aufnahme hat einen Index (moov) – keine Rekonstruktion nötig, „fpt repair“ ohne --ref verwenden")
		case "ftyp":
			if a.size < 1<<16 {
				ftyp = make([]byte, a.size)
				if _, err := r.ReadAt(ftyp, a.off); err != nil {
					ftyp = nil // dann den Kopf der Referenz nehmen
				}
			}
		case "mdat":
			if mdat == nil || a.size > mdat.size {
				mdat = &atoms[i]
			}
		}
	}
	if mdat == nil {
		return nil, nil, fmt.Errorf("keine Mediendaten (mdat) gefunden – Anfang der Datei fehlt oder kein MP4/MOV")
	}
	return mdat, ftyp, nil
}

// RebuildMP4 baut den Index (moov) einer Aufnahme ohne moov – typisch, wenn die Kamera oder das
// Handy beim Filmen ausging – aus einer heilen Referenzaufnahme desselben Geräts mit denselben
// Einstellungen neu auf (wie „untrunc“). Aus der Referenz stammen Codec-Einstellungen (SPS/PPS),
// Zeitbasis und Bildrate; Bildgrenzen, Schlüsselbilder und – bei B-Frames – die Darstellungsreihenfolge
// liest fpt aus dem H.264-/HEVC-Bitstrom selbst. Ton wird übernommen, wenn er unkomprimiert (PCM) ist;
// komprimierter Ton (AAC) lässt sich ohne Decoder nicht in Einzelbilder zerlegen und entfällt.
func RebuildMP4(brokenPath, refPath, outPath string) (*RebuildInfo, error) {
	ref, err := loadReference(refPath)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(brokenPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	mdat, ftyp, err := findMdat(f, st.Size())
	if err != nil {
		return nil, err
	}
	if ftyp == nil {
		ftyp = ref.ftyp
	}
	start, end := mdat.off+mdat.hdr, mdat.off+mdat.size
	w := &walker{src: newWindow(f, st.Size()), ref: ref, end: end}
	w.walk(start)
	if len(w.samples) == 0 {
		return nil, fmt.Errorf("keine %s-Videobilder in den Mediendaten gefunden – passt die Referenz zur Aufnahme (gleiches Gerät, gleiche Einstellungen)?", ref.codec)
	}
	info := &RebuildInfo{Codec: ref.codec, Frames: len(w.samples), Dropped: w.dropped}
	var videoBytes int64
	for _, s := range w.samples {
		if s.key {
			info.Keyframes++
		}
		videoBytes += s.size
	}
	info.Seconds = float64(len(w.samples)) * float64(ref.video.delta) / float64(ref.video.timescale)
	// Ton
	var audio []chunk
	if ra := ref.audio; ra != nil && ra.sampleSize > 0 {
		for _, g := range w.gaps {
			n := (g.end - g.off) / int64(ra.sampleSize)
			if n > 0 {
				audio = append(audio, chunk{g.off, int(n)})
				info.AudioSamples += int(n)
			}
		}
	} else if ref.audio != nil {
		info.AudioNote = "Ton ist komprimiert (" + ref.audio.codec + ") und lässt sich ohne Decoder nicht zuordnen – das Video ist ohne Ton"
	}
	for _, g := range w.gaps {
		info.Skipped += g.end - g.off
	}
	// Plausibilität: Mit einer unpassenden Referenz (anderer Codec, andere Einstellungen) findet die
	// Suche höchstens Zufallstreffer – kein Schlüsselbild, kaum Abdeckung. Dann lieber ablehnen.
	// Tonblöcke zwischen den Bildern zählen mit, aber höchstens in der Größe, die Ton haben kann.
	allow := int64(256 << 10)
	for _, c := range ref.audioChunks {
		if 2*c > allow {
			allow = 2 * c
		}
	}
	covered := videoBytes
	for _, g := range w.gaps {
		covered += min64(g.end-g.off, allow)
	}
	if info.Keyframes == 0 || covered*2 < end-start {
		return nil, fmt.Errorf("die Aufnahme passt nicht zur Referenz: nur %d %% der Daten als %s-Bilder erkennbar, %d Schlüsselbilder – Referenz vom selben Gerät mit denselben Einstellungen (Auflösung, Bildrate, Codec) verwenden",
			videoBytes*100/max64(end-start, 1), ref.codec, info.Keyframes)
	}
	if info.AudioSamples > 0 {
		info.Skipped = 0
	}
	// Ausgabe: ftyp, moov, mdat (64-Bit-Kopf), Nutzdaten ab dem ersten benutzten Byte
	first, last := w.samples[0].off, int64(0)
	for _, s := range w.samples {
		if e := s.off + s.size; e > last {
			last = e
		}
	}
	for _, c := range audio {
		if c.off < first {
			first = c.off
		}
		if e := c.off + int64(c.n)*int64(ref.audio.sampleSize); e > last {
			last = e
		}
	}
	ctts, delay := w.compositionOffsets()
	info.Reordered = ctts != nil
	build := func(base int64) []byte {
		return ref.buildMoov(w.samples, ctts, delay, audio, base-first).bytes()
	}
	moovLen := int64(len(build(0)))
	payloadStart := int64(len(ftyp)) + moovLen + 16
	moov := build(payloadStart)
	hdr := make([]byte, 16)
	binary.BigEndian.PutUint32(hdr, 1)
	copy(hdr[4:], "mdat")
	binary.BigEndian.PutUint64(hdr[8:], uint64(16+last-first))
	if err := writeParts(outPath, bytes.NewReader(ftyp), bytes.NewReader(moov), bytes.NewReader(hdr), io.NewSectionReader(f, first, last-first)); err != nil {
		return nil, err
	}
	return info, nil
}

// writeParts schreibt die Teile hintereinander nach path. Bei einem Fehler bleibt keine halbe Datei liegen.
func writeParts(path string, parts ...io.Reader) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.MultiReader(parts...))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// ---------- Referenz ----------

type refTrack struct {
	trak       *box
	codec      string
	timescale  uint32
	delta      uint32 // häufigste Bilddauer
	sampleSize uint32 // feste Samplegröße (Ton: PCM), sonst 0
}

type reference struct {
	ftyp         []byte
	moov         *box
	video, audio *refTrack
	codec        string
	hevc         bool
	nalLen       int
	h264         *h264SPS
	h265         *hevcParams
	audioChunks  []int64 // häufige Tonblock-Größen in Byte (Vorwissen beim Überspringen)
}

func loadReference(path string) (*reference, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	ref := &reference{}
	for _, a := range topLevel(f, st.Size()) {
		if a.truncated || a.size > 256<<20 {
			continue
		}
		switch a.typ {
		case "ftyp", "moov":
			b := make([]byte, a.size)
			if _, err := f.ReadAt(b, a.off); err != nil {
				return nil, err
			}
			if a.typ == "ftyp" {
				ref.ftyp = b
				continue
			}
			boxes, err := parseBoxes(b, 0)
			if err != nil || len(boxes) != 1 {
				return nil, fmt.Errorf("Referenz: Index (moov) beschädigt: %v", err)
			}
			ref.moov = boxes[0]
		}
	}
	if ref.moov == nil {
		return nil, fmt.Errorf("die Referenzaufnahme hat selbst keinen Index (moov) – bitte eine heile Aufnahme desselben Geräts nehmen")
	}
	if ref.ftyp == nil {
		ref.ftyp = leaf("ftyp", []byte("isom\x00\x00\x02\x00isomiso2avc1mp41")).bytes()
	}
	for _, t := range ref.moov.kids {
		if t.typ != "trak" {
			continue
		}
		hdlr := t.path("mdia", "hdlr")
		stsd := t.path("mdia", "minf", "stbl", "stsd")
		mdhd := t.path("mdia", "mdhd")
		if hdlr == nil || stsd == nil || mdhd == nil || len(hdlr.data) < 12 || len(stsd.data) < 16 {
			continue
		}
		rt := &refTrack{trak: t, codec: string(stsd.data[12:16])}
		if mdhd.data[0] == 1 {
			rt.timescale = be32(mdhd.data, 20)
		} else {
			rt.timescale = be32(mdhd.data, 12)
		}
		rt.delta = commonDelta(t.path("mdia", "minf", "stbl", "stts"))
		if stsz := t.path("mdia", "minf", "stbl", "stsz"); stsz != nil {
			rt.sampleSize = be32(stsz.data, 4)
		}
		switch string(hdlr.data[8:12]) {
		case "vide":
			if ref.video == nil && (rt.codec == "avc1" || rt.codec == "avc3" || rt.codec == "hvc1" || rt.codec == "hev1") {
				ref.video = rt
			}
		case "soun":
			if ref.audio == nil {
				ref.audio = rt
				ref.audioChunks = chunkSizes(t.path("mdia", "minf", "stbl"), rt.sampleSize)
			}
		}
	}
	v := ref.video
	if v == nil {
		return nil, fmt.Errorf("die Referenz enthält kein H.264- oder HEVC-Video – andere Codecs werden nicht rekonstruiert")
	}
	if v.timescale == 0 || v.delta == 0 {
		return nil, fmt.Errorf("Referenz: Zeitbasis oder Bildrate nicht lesbar")
	}
	ref.codec = v.codec
	ref.hevc = v.codec == "hvc1" || v.codec == "hev1"
	if err := ref.parseCodecConfig(); err != nil {
		return nil, err
	}
	return ref, nil
}

// parseCodecConfig liest avcC/hvcC aus dem Sample-Eintrag der Referenz.
func (ref *reference) parseCodecConfig() error {
	stsd := ref.video.trak.path("mdia", "minf", "stbl", "stsd").data
	entry := stsd[8:]
	esize := num.Len(be32(entry, 0))
	if esize < 86 || esize > len(entry) {
		return fmt.Errorf("Referenz: Video-Beschreibung beschädigt")
	}
	kids, err := parseBoxes(entry[86:esize], 1)
	if err != nil {
		return fmt.Errorf("Referenz: Video-Beschreibung beschädigt: %v", err)
	}
	for _, k := range kids {
		c := k.data
		switch {
		case k.typ == "avcC" && !ref.hevc && len(c) >= 7:
			ref.nalLen = int(c[4]&3) + 1
			p := 6
			for i := 0; i < int(c[5]&0x1f) && p+2 <= len(c); i++ {
				n := int(binary.BigEndian.Uint16(c[p:]))
				if p+2+n > len(c) {
					break
				}
				if ref.h264 == nil {
					ref.h264 = parseH264SPS(c[p+2 : p+2+n])
				}
				p += 2 + n
			}
		case k.typ == "hvcC" && ref.hevc && len(c) >= 23:
			ref.nalLen = int(c[21]&3) + 1
			hp := &hevcParams{}
			p := 23
			for a := 0; a < int(c[22]) && p+3 <= len(c); a++ {
				typ := c[p] & 0x3f
				num := int(binary.BigEndian.Uint16(c[p+1:]))
				p += 3
				for i := 0; i < num && p+2 <= len(c); i++ {
					n := int(binary.BigEndian.Uint16(c[p:]))
					if p+2+n > len(c) {
						break
					}
					switch typ {
					case 33:
						hp.parseSPS(c[p+2 : p+2+n])
					case 34:
						hp.parsePPS(c[p+2 : p+2+n])
					}
					p += 2 + n
				}
			}
			ref.h265 = hp
		}
	}
	if ref.nalLen != 4 && ref.nalLen != 2 && ref.nalLen != 1 {
		return fmt.Errorf("Referenz: keine Codec-Konfiguration (avcC/hvcC) gefunden")
	}
	return nil
}

func commonDelta(stts *box) uint32 {
	if stts == nil {
		return 0
	}
	n := num.Len(be32(stts.data, 4))
	count := map[uint32]uint64{}
	var best uint32
	for i := 0; i < n && 8+8*i+8 <= len(stts.data); i++ {
		c, d := be32(stts.data, 8+8*i), be32(stts.data, 12+8*i)
		count[d] += uint64(c)
		if count[d] > count[best] {
			best = d
		}
	}
	return best
}

// chunkSizes: typische Größen der Tonblöcke in der Referenz (feste Samplegröße × Samples je Block).
func chunkSizes(stbl *box, size uint32) []int64 {
	if stbl == nil || size == 0 {
		return nil
	}
	stsc := stbl.child("stsc")
	if stsc == nil {
		return nil
	}
	seen := map[int64]bool{}
	var out []int64
	for i := 0; i < num.Len(be32(stsc.data, 4)) && 8+12*i+12 <= len(stsc.data); i++ {
		b := int64(be32(stsc.data, 12+12*i)) * int64(size)
		if b > 0 && !seen[b] && len(out) < 4 {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

// ---------- neuer Index ----------

type chunk struct {
	off int64
	n   int
}

func (ref *reference) buildMoov(samples []vsample, ctts []uint32, delay uint32, audio []chunk, shift int64) *box {
	v := ref.video
	vdur := uint64(len(samples)) * uint64(v.delta)
	mvhd := clone(ref.moov.child("mvhd"))
	mts := uint64(be32(mvhd.data, 12))
	if mvhd.data[0] == 1 {
		mts = uint64(be32(mvhd.data, 20))
	}
	if mts == 0 {
		mts = 1000
	}
	movieDur := vdur * mts / uint64(v.timescale)
	setTimes(mvhd, 4, movieDur)
	moov := &box{typ: "moov", kids: []*box{mvhd}}

	// Video
	var stts []byte
	stts = binary.BigEndian.AppendUint32(stts, 1)
	stts = binary.BigEndian.AppendUint32(stts, uint32(len(samples)))
	stts = binary.BigEndian.AppendUint32(stts, v.delta)
	var stss []byte
	keys := 0
	for i, s := range samples {
		if s.key {
			stss = binary.BigEndian.AppendUint32(stss, uint32(i+1))
			keys++
		}
	}
	sizes := make([]uint32, len(samples))
	var runs []chunk // zusammenhängende Bilder = ein Block
	for i, s := range samples {
		sizes[i] = uint32(s.size)
		if i > 0 && samples[i-1].off+samples[i-1].size == s.off {
			runs[len(runs)-1].n++
		} else {
			runs = append(runs, chunk{s.off, 1})
		}
	}
	stbl := []*box{clone(v.trak.path("mdia", "minf", "stbl", "stsd")), fullBox("stts", stts)}
	if ctts != nil {
		var b []byte
		var cnt uint32
		for i, c := range ctts {
			cnt++
			if i == len(ctts)-1 || ctts[i+1] != c {
				b = binary.BigEndian.AppendUint32(b, cnt)
				b = binary.BigEndian.AppendUint32(b, c)
				cnt = 0
			}
		}
		stbl = append(stbl, fullBox("ctts", append(binary.BigEndian.AppendUint32(nil, uint32(len(b)/8)), b...)))
	}
	if keys < len(samples) {
		stbl = append(stbl, fullBox("stss", append(binary.BigEndian.AppendUint32(nil, uint32(keys)), stss...)))
	}
	stbl = append(stbl, stscBox(runs), stszBox(0, sizes), co64Box(runs, shift))
	var elst []uint64
	if ctts != nil {
		elst = []uint64{movieDur, uint64(delay)}
	}
	moov.kids = append(moov.kids, rebuildTrak(v.trak, vdur, stbl, elst))

	// Ton (PCM)
	if a := ref.audio; a != nil && len(audio) > 0 {
		total := 0
		for _, c := range audio {
			total += c.n
		}
		d := a.delta
		if d == 0 {
			d = 1
		}
		var tt []byte
		tt = binary.BigEndian.AppendUint32(tt, 1)
		tt = binary.BigEndian.AppendUint32(tt, uint32(total))
		tt = binary.BigEndian.AppendUint32(tt, d)
		abl := []*box{clone(a.trak.path("mdia", "minf", "stbl", "stsd")), fullBox("stts", tt),
			stscBox(audio), stszBox(a.sampleSize, nil, uint32(total)), co64Box(audio, shift)}
		moov.kids = append(moov.kids, rebuildTrak(a.trak, uint64(total)*uint64(d), abl, nil))
	}
	return moov
}

// rebuildTrak übernimmt tkhd, mdhd, hdlr, vmhd/smhd und dinf der Referenz; Zeiten werden genullt
// (der Aufnahmezeitpunkt ist unbekannt – die Referenz hat einen anderen).
func rebuildTrak(t *box, mediaDur uint64, stbl []*box, elst []uint64) *box {
	tkhd := clone(t.child("tkhd"))
	mdia := t.child("mdia")
	mdhd := clone(mdia.child("mdhd"))
	setTimes(mdhd, 4, mediaDur)
	minf := &box{typ: "minf"}
	for _, k := range mdia.child("minf").kids {
		if k.typ != "stbl" {
			minf.kids = append(minf.kids, clone(k))
		}
	}
	minf.kids = append(minf.kids, &box{typ: "stbl", kids: stbl})
	newMdia := &box{typ: "mdia", kids: []*box{mdhd}}
	for _, k := range mdia.kids {
		if k.typ == "hdlr" {
			newMdia.kids = append(newMdia.kids, clone(k))
		}
	}
	newMdia.kids = append(newMdia.kids, minf)
	trak := &box{typ: "trak", kids: []*box{tkhd}}
	if elst != nil {
		var e []byte
		e = binary.BigEndian.AppendUint32(e, 1)
		e = binary.BigEndian.AppendUint32(e, uint32(elst[0]))
		e = binary.BigEndian.AppendUint32(e, uint32(elst[1]))
		e = binary.BigEndian.AppendUint32(e, 0x00010000)
		trak.kids = append(trak.kids, &box{typ: "edts", kids: []*box{fullBox("elst", e)}})
	}
	trak.kids = append(trak.kids, newMdia)
	return trak
}

// setTimes nullt Erstellungs-/Änderungszeit und setzt die Dauer (mvhd, mdhd: Dauer nach der Zeitbasis;
// tkhd wird über die Filmdauer in mvhd nicht benötigt – Spieler rechnen aus mdhd/elst).
func setTimes(x *box, _ int, dur uint64) {
	d := x.data
	if d[0] == 1 && len(d) >= 32 {
		for i := 4; i < 20; i++ {
			d[i] = 0
		}
		binary.BigEndian.PutUint64(d[24:], dur)
	} else if len(d) >= 20 {
		for i := 4; i < 12; i++ {
			d[i] = 0
		}
		binary.BigEndian.PutUint32(d[16:], uint32(dur))
	}
}

func clone(x *box) *box {
	if x == nil {
		return nil
	}
	c := &box{typ: x.typ, data: append([]byte(nil), x.data...)}
	for _, k := range x.kids {
		c.kids = append(c.kids, clone(k))
	}
	return c
}

func stscBox(chunks []chunk) *box {
	var b []byte
	n := 0
	for i, c := range chunks {
		if i == 0 || chunks[i-1].n != c.n {
			b = binary.BigEndian.AppendUint32(b, uint32(i+1))
			b = binary.BigEndian.AppendUint32(b, uint32(c.n))
			b = binary.BigEndian.AppendUint32(b, 1)
			n++
		}
	}
	return fullBox("stsc", append(binary.BigEndian.AppendUint32(nil, uint32(n)), b...))
}

func stszBox(fixed uint32, sizes []uint32, count ...uint32) *box {
	b := binary.BigEndian.AppendUint32(nil, fixed)
	if fixed != 0 {
		return fullBox("stsz", binary.BigEndian.AppendUint32(b, count[0]))
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(sizes)))
	for _, s := range sizes {
		b = binary.BigEndian.AppendUint32(b, s)
	}
	return fullBox("stsz", b)
}

func co64Box(chunks []chunk, shift int64) *box {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(chunks)))
	for _, c := range chunks {
		b = binary.BigEndian.AppendUint64(b, uint64(c.off+shift))
	}
	return fullBox("co64", b)
}

// ---------- Bitstrom durchlaufen ----------

type vsample struct {
	off, size int64
	key       bool
	reset     bool // IDR: Bildreihenfolge beginnt neu
	poc       int64
	hasPOC    bool
}

type gap struct{ off, end int64 }

type walker struct {
	src     *window
	ref     *reference
	end     int64
	samples []vsample
	gaps    []gap
	dropped bool
	maxNAL  int64
	poc     pocState
}

type nalInfo struct {
	size    int64 // inkl. Längenfeld
	typ     int
	vcl     bool
	first   bool // erstes Slice eines Bildes
	auStart bool // Nicht-VCL-Einheit, die ein neues Bild beginnt (AUD, SPS, PPS, SEI …)
	key     bool
	refIdc  int
	tid     int
	payload []byte
}

// nal prüft, ob an p eine plausible NAL-Einheit beginnt.
func (w *walker) nal(p int64, strict bool) (nalInfo, bool) {
	ls := int64(w.ref.nalLen)
	h := w.src.at(p, int(ls)+3)
	if len(h) < int(ls)+3 {
		return nalInfo{}, false
	}
	var n int64
	for i := int64(0); i < ls; i++ {
		n = n<<8 | int64(h[i])
	}
	min := int64(2)
	if w.ref.hevc {
		min = 3
	}
	if n < min || p+ls+n > w.end {
		return nalInfo{}, false
	}
	if strict {
		lim := w.maxNAL*8 + 8<<20
		if n > lim {
			return nalInfo{}, false
		}
	}
	x := nalInfo{size: ls + n}
	b0, b1 := h[ls], h[ls+1]
	if b0&0x80 != 0 {
		return x, false
	}
	if w.ref.hevc {
		t := int(b0>>1) & 0x3f
		if b0&1 != 0 || b1>>3 != 0 || b1&7 == 0 {
			return x, false
		}
		switch {
		case t <= 9 || (t >= 16 && t <= 21):
			x.vcl, x.first, x.key = true, h[ls+2]&0x80 != 0, t >= 16
		case t >= 32 && t <= 40:
			x.auStart = t <= 35 || t == 39
		default:
			return x, false
		}
		x.typ, x.tid = t, int(b1&7)-1
	} else {
		t, ref := int(b0&0x1f), int(b0>>5)&3
		switch {
		case t >= 1 && t <= 5:
			x.vcl, x.first, x.key = true, b1&0x80 != 0, t == 5
			if t == 5 && ref == 0 {
				return x, false
			}
		case t == 6 || t == 9 || (t >= 10 && t <= 12):
			if ref != 0 {
				return x, false
			}
			x.auStart = t == 6 || t == 9
		case t == 7 || t == 8:
			if ref == 0 {
				return x, false
			}
			x.auStart = true
		case t >= 13 && t <= 21:
			x.auStart = t >= 14 && t <= 18
		default:
			return x, false
		}
		x.typ, x.refIdc = t, ref
	}
	if x.vcl && x.first {
		x.payload = w.src.at(p+ls, int(min64(n, 64)))
	}
	return x, true
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// plausibleStart: beim Suchen nach dem nächsten Bild hinter Ton- oder Fremddaten – nur ein
// Bildanfang mit gültigem Slice-Kopf (oder AUD/SPS/SEI) zählt, um Zufallstreffer zu vermeiden.
func (w *walker) plausibleStart(p int64) bool {
	x, ok := w.nal(p, true)
	if !ok || !(x.auStart || (x.vcl && x.first)) {
		return false
	}
	if x.vcl {
		_, ok := w.sliceHeader(x)
		return ok
	}
	next := p + x.size
	if next == w.end {
		return true
	}
	y, ok := w.nal(next, true)
	return ok && (y.vcl || y.auStart)
}

func (w *walker) findNext(p int64) int64 {
	for _, c := range w.ref.audioChunks {
		if q := p + c; q < w.end && w.plausibleStart(q) {
			return q
		}
	}
	for q := p + 1; q+int64(w.ref.nalLen)+3 <= w.end; q++ {
		if w.src.zeroRun(q) { // genullte Bereiche (defekte Sektoren, TRIM) schnell überspringen
			continue
		}
		if w.plausibleStart(q) {
			return q
		}
	}
	return -1
}

func (w *walker) walk(p int64) {
	var cur *vsample
	curVCL := false
	finish := func() {
		if cur != nil && curVCL {
			w.samples = append(w.samples, *cur)
			if cur.size > w.maxNAL {
				w.maxNAL = cur.size
			}
		}
		cur, curVCL = nil, false
	}
	for p < w.end {
		x, ok := w.nal(p, len(w.samples) > 0)
		if ok && x.vcl && x.first {
			if _, hok := w.sliceHeader(x); !hok {
				ok = false
			}
		}
		if !ok {
			finish()
			q := w.findNext(p)
			if q < 0 {
				// Rest ohne weiteres Bild: abgeschnittenes letztes Bild oder Ton/Fremddaten am Ende
				if w.end-p > 0 {
					w.gaps = append(w.gaps, gap{p, w.end})
				}
				return
			}
			w.gaps = append(w.gaps, gap{p, q})
			p = q
			continue
		}
		newAU := cur == nil || (curVCL && (x.auStart || (x.vcl && x.first)))
		if newAU {
			finish()
			cur = &vsample{off: p}
		}
		if x.vcl {
			if x.first {
				cur.key = cur.key || x.key
				if poc, reset, ok := w.pocOf(x); ok {
					cur.poc, cur.reset, cur.hasPOC = poc, reset, true
				}
			}
			curVCL = true
		}
		cur.size = p + x.size - cur.off
		p += x.size
	}
	finish()
}

// compositionOffsets: bei B-Frames weicht die Darstellungs- von der Decodierreihenfolge ab.
// Aus den Bildnummern (POC) je Abschnitt zwischen IDR-Bildern ergibt sich der Versatz je Bild.
func (w *walker) compositionOffsets() ([]uint32, uint32) {
	n := len(w.samples)
	for _, s := range w.samples {
		if !s.hasPOC {
			return nil, 0
		}
	}
	pres := make([]int, n)
	for a := 0; a < n; {
		b := a + 1
		for b < n && !w.samples[b].reset {
			b++
		}
		idx := make([]int, b-a)
		for i := range idx {
			idx[i] = a + i
		}
		sort.SliceStable(idx, func(i, j int) bool { return w.samples[idx[i]].poc < w.samples[idx[j]].poc })
		for rank, i := range idx {
			pres[i] = a + rank
		}
		a = b
	}
	maxDelay, reordered := 0, false
	for i := range pres {
		if pres[i] != i {
			reordered = true
		}
		if d := i - pres[i]; d > maxDelay {
			maxDelay = d
		}
	}
	if !reordered {
		return nil, 0
	}
	out := make([]uint32, n)
	delta := w.ref.video.delta
	for i := range pres {
		out[i] = uint32(pres[i]-i+maxDelay) * delta
	}
	return out, uint32(maxDelay) * delta
}

// ---------- Lesefenster ----------

type window struct {
	r    io.ReaderAt
	size int64
	off  int64
	buf  []byte
}

func newWindow(r io.ReaderAt, size int64) *window { return &window{r: r, size: size, off: -1} }

const windowSize = 4 << 20

func (w *window) at(p int64, n int) []byte {
	if p < 0 || p >= w.size {
		return nil
	}
	if w.off < 0 || p < w.off || p+int64(n) > w.off+int64(len(w.buf)) {
		if w.buf == nil {
			w.buf = make([]byte, windowSize)
		}
		m, _ := w.r.ReadAt(w.buf[:cap(w.buf)], p)
		w.buf, w.off = w.buf[:m], p
	}
	i := int(p - w.off)
	e := i + n
	if e > len(w.buf) {
		e = len(w.buf)
	}
	return w.buf[i:e]
}

// zeroRun meldet acht Nullbytes ab p – dort kann kein Bild beginnen (Länge 0).
func (w *window) zeroRun(p int64) bool {
	b := w.at(p, 8)
	if len(b) < 8 {
		return false
	}
	return binary.LittleEndian.Uint64(b) == 0
}

// NeedsIndex meldet MP4/MOV-Dateien mit Mediendaten, aber ohne Index (moov).
func NeedsIndex(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	hasMdat := false
	for _, a := range topLevel(f, st.Size()) {
		switch a.typ {
		case "moov":
			return false
		case "mdat":
			hasMdat = true
		}
	}
	return hasMdat
}
