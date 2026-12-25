package carve

import (
	"bytes"
	"fmt"
	"image/jpeg"
)

// Teilrettung beschädigter JPEG-Fotos.
//
// Kameras setzen oft Neustartmarken (RST0…7) in die Bilddaten: Nach jeder Marke beginnt die
// Dekodierung neu, ein Schaden bleibt auf seinen Abschnitt beschränkt. Viele Programme brechen
// trotzdem beim ersten Fehler ab. ResyncJPEG prüft jeden Abschnitt einzeln (genaue Zahl der
// Bildblöcke bis zur nächsten Marke) und ersetzt nur die beschädigten durch neutrales Grau – alle
// anderen Bytes bleiben unverändert. Ohne Neustartmarken wird ab der ersten Fehlerstelle grau
// aufgefüllt, statt das Bild unlesbar zu lassen.

// ResyncResult beschreibt eine Teilrettung.
type ResyncResult struct {
	Sections, Bad int  // Abschnitte gesamt / grau ersetzt (ohne Marken: 1 / 0 oder 1)
	Restart       bool // Bild hat Neustartmarken
	GrayFrom      int  // ohne Marken: ab dieser MCU grau (-1 = keine)
	MCUs          int
}

// jcode liefert Code und Länge eines Symbols in einer Huffman-Tabelle.
func (h *jhuff) code(sym byte) (uint32, int, bool) {
	for l := 1; l <= 16; l++ {
		if h.maxcode[l] < 0 {
			continue
		}
		n := h.maxcode[l] - h.mincode[l] + 1
		for i := h.valptr[l]; i < h.valptr[l]+n; i++ {
			if h.vals[i] == sym {
				return uint32(h.mincode[l] + i - h.valptr[l]), l, true
			}
		}
	}
	return 0, 0, false
}

// jbw schreibt Huffman-Bits mit Bytestopfung (FF → FF 00).
type jbw struct {
	out []byte
	acc uint32
	n   int
}

func (w *jbw) put(code uint32, l int) {
	for i := l - 1; i >= 0; i-- {
		w.acc = w.acc<<1 | (code>>uint(i))&1
		if w.n++; w.n == 8 {
			b := byte(w.acc)
			w.out = append(w.out, b)
			if b == 0xFF {
				w.out = append(w.out, 0)
			}
			w.acc, w.n = 0, 0
		}
	}
}

// flush füllt das letzte Byte mit 1-Bits auf.
func (w *jbw) flush() {
	for w.n != 0 {
		w.put(1, 1)
	}
}

// encGray schreibt n MCUs, deren Gleichanteile auf 0 (mittleres Grau) gehen: Der erste Block jeder
// Komponente gleicht die Vorhersage aus, alle Blöcke enden sofort (EOB).
func encGray(w *jbw, l *jpegLayout, pred *[4]int32, n int) error {
	for m := 0; m < n; m++ {
		for ci, c := range l.comps {
			for b := 0; b < l.blocks[ci]; b++ {
				v := -pred[ci]
				s := 0
				for a := v; a != 0; a /= 2 {
					s++
				}
				dc, dl, ok := l.dc[c.dc].code(byte(s))
				if !ok { // Kategorie fehlt in der Tabelle: Farbe halten statt ausgleichen
					v, s = 0, 0
					if dc, dl, ok = l.dc[c.dc].code(0); !ok {
						return fmt.Errorf("Huffman-Tabelle ohne Nullwert")
					}
				}
				w.put(dc, dl)
				if s > 0 {
					bits := v
					if v < 0 {
						bits = v - 1
					}
					w.put(uint32(bits)&(1<<uint(s)-1), s)
				}
				pred[ci] += v
				eob, el, ok := l.ac[c.ac].code(0)
				if !ok {
					return fmt.Errorf("Huffman-Tabelle ohne Blockende")
				}
				w.put(eob, el)
			}
		}
	}
	return nil
}

// ResyncJPEG rettet aus einem beschädigten Baseline-JPEG so viel wie möglich. Liefert das neue Bild
// (immer vollständig dekodierbar) oder einen Fehler, wenn das Format nicht passt.
func ResyncJPEG(b []byte) ([]byte, *ResyncResult, error) {
	if i := bytes.Index(b, []byte{0xFF, 0xD8, 0xFF}); i > 0 {
		b = b[i:]
	}
	get := func(off int64, n int) []byte {
		if off < 0 || off >= int64(len(b)) {
			return nil
		}
		e := off + int64(n)
		if e > int64(len(b)) {
			e = int64(len(b))
		}
		return b[off:e]
	}
	l, err := parseJPEGHead(get)
	if err != nil {
		return nil, nil, err
	}
	res := &ResyncResult{Restart: l.ri > 0, GrayFrom: -1, MCUs: l.total}
	out := append([]byte(nil), b[:l.scan]...)
	if l.ri > 0 {
		out, err = resyncRST(b, get, l, out, res)
	} else {
		out, err = resyncPlain(b, get, l, out, res)
	}
	if err != nil {
		return nil, nil, err
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, nil, fmt.Errorf("Ergebnis nicht dekodierbar: %v", err)
	}
	if img.Bounds().Dx() != l.w || img.Bounds().Dy() != l.h {
		return nil, nil, fmt.Errorf("Ergebnis hat falsche Maße")
	}
	return out, res, nil
}

func resyncRST(b []byte, get func(int64, int) []byte, l *jpegLayout, out []byte, res *ResyncResult) ([]byte, error) {
	nInt := (l.total + l.ri - 1) / l.ri
	res.Sections = nInt
	// Abschnitte zwischen den Marken
	type seg struct {
		a, e int64
		num  int // Nummer der folgenden Marke, -1 = Ende
	}
	var segs []seg
	a, end := l.scan, int64(len(b))
scan:
	for i := l.scan; i+1 < int64(len(b)); i++ {
		if b[i] != 0xFF {
			continue
		}
		switch nx := b[i+1]; {
		case nx == 0x00 || nx == 0xFF:
		case nx >= 0xD0 && nx <= 0xD7:
			segs = append(segs, seg{a, i, int(nx - 0xD0)})
			a = i + 2
			i++
		default: // EOI oder fremde Marke: Bilddaten enden
			end = i
			break scan
		}
	}
	if end < a {
		end = a
	}
	segs = append(segs, seg{a, end, -1})
	cnt := func(k int) int {
		if k == nInt-1 {
			return l.total - k*l.ri
		}
		return l.ri
	}
	// Abschnitt k aus Bytes [a, e): genau cnt(k) MCUs und keine Byte mehr.
	good := func(k int, s seg) bool {
		d := &jdec{l: l, get: func(off int64, n int) []byte {
			if off >= s.e {
				return nil
			}
			if off+int64(n) > s.e {
				n = int(s.e - off)
			}
			return get(off, n)
		}, s: jstate{pos: s.a, mcu: k * l.ri}}
		for i := 0; i < cnt(k); i++ {
			if !d.mcu() {
				return false
			}
		}
		return !d.err && d.s.pos == s.e
	}
	body := make([][]byte, nInt)
	k := 0
	for _, s := range segs {
		if k >= nInt {
			break
		}
		span := 1
		if s.num >= 0 {
			span = (s.num-k%8+8)%8 + 1 // fehlende Marken: der Abschnitt deckt mehrere Intervalle
		}
		if span == 1 && good(k, s) {
			body[k] = b[s.a:s.e]
		}
		k += span
	}
	for k := 0; k < nInt; k++ {
		if body[k] == nil {
			res.Bad++
			w := &jbw{}
			var pred [4]int32
			if err := encGray(w, l, &pred, cnt(k)); err != nil {
				return nil, err
			}
			w.flush()
			body[k] = w.out
		}
		out = append(out, body[k]...)
		if k < nInt-1 {
			out = append(out, 0xFF, 0xD0+byte(k&7))
		}
	}
	return append(out, 0xFF, 0xD9), nil
}

func resyncPlain(b []byte, get func(int64, int) []byte, l *jpegLayout, out []byte, res *ResyncResult) ([]byte, error) {
	res.Sections = 1
	d := &jdec{l: l, get: get, s: jstate{pos: l.scan}}
	var last jstate
	if d.run(func(s jstate) bool { last = s; return true }) {
		return append(out, b[l.scan:d.s.pos]...), nil // unbeschädigt
	}
	// ab der Fehlerstelle grau: Bytes bis zum Anfang der fehlerhaften MCU, das angefangene Byte
	// bitgenau, dann graue MCUs bis zum Ende
	res.Bad, res.GrayFrom = 1, last.mcu
	st := last
	w := &jbw{}
	start := st.pos
	if st.nbits > 0 {
		pb := byte(st.acc)
		start = st.pos - 1
		if pb == 0xFF {
			start = st.pos - 2
		}
		out = append(out, b[l.scan:start]...)
		w.put(uint32(pb)>>uint(st.nbits), 8-st.nbits)
	} else {
		out = append(out, b[l.scan:start]...)
	}
	pred := st.pred
	if err := encGray(w, l, &pred, l.total-st.mcu); err != nil {
		return nil, err
	}
	w.flush()
	out = append(out, w.out...)
	return append(out, 0xFF, 0xD9), nil
}
