package wipe

import (
	"bytes"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Abgesteckte Laufwerke: vom defekten Sektor unterscheiden und beim Fortsetzen das richtige erkennen.

// lostWait: So lange kann es dauern, bis das Betriebssystem ein abgestecktes Laufwerk abmeldet.
var lostWait = 2 * time.Second

// gone meldet nach einem Fehler bei off, ob das ganze Laufwerk weg ist. Lässt sich weder diese Stelle noch der
// Anfang oder das Ende lesen, bekommt es noch etwas Zeit – ein kurzer Aussetzer ist kein Abstecken.
func gone(d disk.Device, off, ss int64) bool {
	for end := time.Now().Add(lostWait); ; time.Sleep(100 * time.Millisecond) {
		if disk.Lost(d) {
			return true
		}
		for _, at := range []int64{off, 0, d.Size()/ss*ss - ss} {
			if _, err := d.ReadAt(disk.AlignedBuf(int(ss)), at); err == nil {
				return false
			}
		}
		if time.Now().After(end) {
			return true
		}
	}
}

// writeSectors schreibt einen Block nach einem Fehler sektorweise und liefert die defekten Sektoren, höchstens
// limit+1. Ist das Laufwerk weg, kommt ErrLost – dann gilt keiner davon als defekt.
func writeSectors(d disk.Device, j chunkJob, ss int64, limit int) (broken []int64, err error) {
	if gone(d, j.off, ss) {
		return nil, ErrLost
	}
	last := false // ging der letzte Versuch schief?
	for s := int64(0); s < int64(len(j.buf)) && len(broken) <= limit; s += ss {
		e := s + ss
		if e > int64(len(j.buf)) {
			e = int64(len(j.buf))
		}
		sec := disk.AlignedBuf(int(e - s))
		copy(sec, j.buf[s:e])
		_, err := d.WriteAt(sec, j.off+s)
		if last = err != nil; last {
			if disk.Lost(d) {
				return nil, ErrLost
			}
			broken = append(broken, j.off+s)
		}
	}
	if last && gone(d, j.off, ss) {
		return nil, ErrLost
	}
	return broken, nil
}

// stillWritten prüft vor dem Fortsetzen mit Stichproben, ob auf dem Laufwerk steht, was laut Stand schon
// geschrieben ist. Sonst ist es ein anderes (baugleicher Stick ohne eigene Seriennummer) oder wurde inzwischen
// benutzt – dann bliebe der vordere Teil ungelöscht.
func stillWritten(d disk.Device, o Options, st *state, keys [][]byte) bool {
	gens, err := makeGenerators(o.Method, keys, o.ChunkSize)
	if err != nil {
		return false
	}
	n := int64(64 << 10)
	if int64(o.ChunkSize) < n { // mehr liefern die Generatoren nicht auf einmal
		n = int64(o.ChunkSize)
	}
	buf, want := disk.AlignedBuf(int(n)), disk.AlignedBuf(int(n))
	checked := 0
	same := func(off, end int64, passes ...int) bool {
		b := buf
		if end-off < n {
			b = buf[:end-off]
		}
		for _, bs := range st.Result.BadSectors {
			if bs >= off && bs < off+int64(len(b)) {
				return true
			}
		}
		if _, err := d.ReadAt(b, off); err != nil {
			return true // nicht lesbar: sagt nichts aus
		}
		checked++
		for _, p := range passes {
			if p < len(gens) {
				gens[p].fill(want[:len(b)], off)
				if bytes.Equal(b, want[:len(b)]) {
					return true
				}
			}
		}
		return false
	}
	area := func(from, to int64, passes ...int) bool {
		blocks := (to - from + n - 1) / n
		if blocks <= 0 {
			return true
		}
		if !same(from, to, passes...) || !same(from+(blocks-1)*n, to, passes...) {
			return false
		}
		for i := 0; i < 14; i++ {
			if !same(from+RandIndex(blocks)*n, to, passes...) {
				return false
			}
		}
		return true
	}
	if st.Pass == 0 && st.Offset == o.Start {
		return true // noch nichts geschrieben
	}
	if !area(o.Start, st.Offset, st.Pass) {
		return false
	}
	// Dahinter steht der vorige Durchgang – oder schon der jetzige: Der Stand wird nur alle paar Sekunden gemerkt.
	if st.Pass > 0 && !area(st.Offset, o.End, st.Pass-1, st.Pass) {
		return false
	}
	return checked > 0
}
