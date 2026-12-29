package carve

import (
	"fmt"
	"math/bits"
)

// Zerstückelte M4A-Musik (AAC, ALAC) zusammensetzen.
//
// Das Inhaltsverzeichnis nennt Lage und Größe jedes Tonblocks. Ein Block beginnt mit der Art seines ersten Elements und
// endet mit der Marke „Ende“ (drei Einsen) und höchstens sieben Nullen. Das ist je Block ein schwacher Beleg, über
// viele Blöcke genau an den Stellen aus dem Verzeichnis aber ein sicherer: In einem Cluster liegen meist mehr als zehn.

const (
	audioSure = 16 // so viele Blöcke müssen hinter einer Bruchstelle passen
	audioBack = 6  // so viele Blöcke kann eine Bruchstelle unbemerkt davor liegen
)

type m4aWalker struct {
	s    []mp4Sample
	alac bool
	i    int
	tail int64 // Verschiebung des Schlussstücks mit dem Inhaltsverzeichnis, 0 = keines
}

func (w m4aWalker) proven() bool { return true }

// good prüft den Block i.
func (w m4aWalker) good(r Reader, i int) bool {
	s := w.s[i]
	if s.size < 2 {
		return true
	}
	n := int(min64(s.size, 4))
	h, e := rd(r, s.off, n), rd(r, s.off+s.size-2, 2)
	if len(h) < n || len(e) < 2 {
		return false
	}
	return audioBlock(h, e, w.alac)
}

// audioBlock: Passen Anfang (bis 4 Byte) und die letzten 2 Byte zu einem Tonblock?
func audioBlock(h, e []byte, alac bool) bool {
	id := h[0] >> 5
	if alac {
		if id > 1 || h[0]&1 != 0 || h[1] != 0 || len(h) > 2 && h[2]&0xE0 != 0 {
			return false // zwölf unbenutzte Bits sind immer null
		}
	} else if id == 2 || id == 5 || id == 7 {
		return false
	} else if id == 1 && h[0]&1 != 0 && h[1]&0x80 != 0 {
		return false // gemeinsames Fenster: Das nächste Bit ist reserviert und null
	}
	v := uint16(e[0])<<8 | uint16(e[1])
	z := bits.TrailingZeros16(v)
	return z < 8 && v>>uint(z)&7 == 7
}

func (w m4aWalker) step(r Reader, pos int64) (int64, stepResult) {
	if !w.good(r, w.i) {
		return 0, stepBroken
	}
	if w.i == len(w.s)-1 {
		return w.s[w.i].size, stepDone
	}
	return w.s[w.i+1].off - pos, stepOK
}

func (w m4aWalker) take(Reader, int64) songWalker { w.i++; return w }

func (w m4aWalker) resume(s *songSolver, m *fragMap, _, _ int64) (out [][2]int64) {
	from := w.i - audioBack
	if from < 0 {
		from = 0
	}
	borders := s.borders(w.s[from].off+1, w.s[w.i].off+w.s[w.i].size-1)
	fits := func(b, x int64) bool {
		if x < 0 || x >= s.size || s.taken(m, x, b) {
			return false
		}
		n := m.clone()
		n.cut(b, x)
		r := &fragReader{s.src, n}
		first := from
		for first < len(w.s) && w.s[first].off+w.s[first].size <= b {
			first++
		}
		k := first
		for ; k < len(w.s) && k < first+audioSure; k++ {
			if !w.good(r, k) {
				return false
			}
		}
		return k > w.i
	}
	// only: Passt zu derselben Fortsetzung mehr als eine Grenze (Blöcke größer als ein Cluster), ist nicht zu
	// entscheiden, welche Daten dazwischen stimmen – dann lieber nichts behaupten.
	only := func(b, x int64) bool {
		for _, c := range borders {
			if c != b && fits(c, x-b+c) {
				return false
			}
		}
		return true
	}
	if w.tail != 0 { // Lage des Schlussstücks ist bekannt
		for _, b := range borders {
			if fits(b, b+w.tail) {
				if !only(b, b+w.tail) {
					return nil
				}
				return [][2]int64{{b, b + w.tail}}
			}
		}
	}
	left := len(w.s) - w.i
	s.scan(m.disk(w.s[w.i].off), 0, func(base int64, _ []byte, n int64) bool {
		for x := base; x < base+n; x += s.cluster {
			for _, b := range borders {
				if fits(b, x) && only(b, x) {
					out = append(out, [2]int64{b, x})
				}
			}
		}
		return len(out) == 0 || left < audioSure
	})
	if left < audioSure && len(out) != 1 {
		return nil // so knapp vor dem Ende zählt nur eine eindeutige Stelle
	}
	return out
}

// audioIntact prüft Tonblöcke am Stück; probes <= 0: alle.
func (l *mp4Layout) audioIntact(r Reader, probes int) bool {
	w := m4aWalker{s: l.audio, alac: l.alac}
	step := 1
	if probes > 0 && len(l.audio) > probes*4 {
		step = len(l.audio) / (probes * 4)
	}
	for i := 0; i < len(l.audio); i += step {
		if !w.good(r, i) {
			return false
		}
	}
	return w.good(r, len(l.audio)-1)
}

// m4aPass setzt reine Musik zusammen; l und moovDisk wie bei mp4Pass.
func m4aPass(src Reader, devSize, disk0 int64, l *mp4Layout, moovDisk int64, o fragOpts, stop func() bool) (*fragResult, bool) {
	s := &songSolver{src: src, size: devSize, off: disk0, cluster: fragBlock, window: songWindow, tries: songTries, stop: stop}
	if o.Window > 0 {
		s.window = o.Window
	}
	if o.Cluster > 0 {
		s.cluster = o.Cluster
	}
	w := m4aWalker{s: l.audio, alac: l.alac}
	for i := 0; i < 8 && i < len(l.audio) && l.audio[i].off+l.audio[i].size <= fragBlock; i++ {
		if !w.good(&fragReader{src, newFragMap(disk0, l.size)}, i) {
			return nil, false // anderes Verfahren: hier lässt sich nichts belegen
		}
	}
	hasTail := moovDisk != disk0+l.moovOff
	if hasTail {
		w.tail = moovDisk - l.moovOff
	}
	first := l.audio[0].off
	m, _, _ := s.solve(newFragMap(disk0, l.size), w, first, first)
	if m == nil {
		return nil, false
	}
	if hasTail && m.disk(l.moovOff) != moovDisk {
		if m = l.placeTail(s, m, w, moovDisk); m == nil {
			return nil, false
		}
	}
	r := &fragReader{src, m}
	if !l.audioIntact(r, 0) {
		return nil, false
	}
	return &fragResult{m: m, frags: len(m.ext), moov: moovDisk,
		proof: fmt.Sprintf("%d Bruchstücke; alle %d Tonblöcke passen zu Lage und Größe laut Inhaltsverzeichnis", len(m.ext), len(l.audio))}, true
}

// placeTail setzt das Schlussstück mit dem Inhaltsverzeichnis ein; seine Grenze liegt am oder kurz vor dem Musikende.
func (l *mp4Layout) placeTail(s *songSolver, m *fragMap, w m4aWalker, moovDisk int64) *fragMap {
	last := len(l.audio) - 1
	from := last - audioBack
	if from < 0 {
		from = 0
	}
	bs := s.borders(l.audio[from].off+1, l.moovOff)
	end := l.audio[last].off + l.audio[last].size
	var best *fragMap
	for i := len(bs) - 1; i >= 0; i-- {
		if best != nil && bs[i] >= end {
			continue // hinter dem Ton ist jede Grenze gleich gut
		}
		n := m.clone()
		n.cut(bs[i], moovDisk-l.moovOff+bs[i])
		r, ok := &fragReader{s.src, n}, true
		for k := from; k <= last && ok; k++ {
			ok = w.good(r, k)
		}
		if ok && best != nil {
			return nil // zwei Grenzen passen: nicht zu entscheiden
		}
		if ok {
			best = n
		}
	}
	return best
}
