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

// physicalSize: physische Sektorgröße, wenn sie ein brauchbares Vielfaches der logischen ist.
func physicalSize(d disk.Device, ss int64) int64 {
	if ps := int64(d.PhysicalSectorSize()); ps > ss && ps <= 64<<10 && ps%ss == 0 {
		return ps
	}
	return ss
}

// failing versucht [off, off+n) stückweise und liefert die logischen Sektoren, die scheitern, höchstens etwa limit+1.
// last: Auch der letzte Versuch schlug fehl.
//
// Versucht werden ganze physische Sektoren: Eine Platte mit 4096-Byte-Sektoren müsste für 512 Byte den Rest des
// defekten Sektors zuerst lesen und scheitert daran. Den ganzen Sektor kann sie dagegen ersetzen. Erst wenn das nicht
// geht, kommen die logischen einzeln dran – bis sich die Angabe des Laufwerks dreimal bestätigt hat.
func failing(d disk.Device, off, n int64, limit int, try func(at, n int64) error) (broken []int64, last bool, err error) {
	ss := int64(sectorSize(d))
	ps := physicalSize(d, ss)
	whole := 0 // so viele physische Sektoren waren ganz defekt
	for at, end := off, off+n; at < end && len(broken) <= limit; {
		m := ps - at%ps
		if m > end-at {
			m = end - at
		}
		last = try(at, m) != nil
		if last && disk.Lost(d) {
			return nil, true, ErrLost
		}
		if last {
			failed := 0
			for s := at; s < at+m; s += ss {
				k := ss
				if k > at+m-s {
					k = at + m - s
				}
				if m > ss && whole < 3 && try(s, k) == nil {
					last = false
					continue
				}
				if last = true; disk.Lost(d) {
					return nil, true, ErrLost
				}
				broken = append(broken, s)
				failed++
			}
			if int64(failed)*ss >= m {
				whole++
			} else {
				ps = ss // nur ein Teil defekt: Die Angabe des Laufwerks stimmt nicht
			}
		}
		at += m
	}
	return broken, last, nil
}

// writeSectors schreibt einen Block nach einem Fehler stückweise und liefert die defekten Sektoren.
// Ist das Laufwerk weg, kommt ErrLost – dann gilt keiner davon als defekt.
func writeSectors(d disk.Device, j chunkJob, ss int64, limit int) ([]int64, error) {
	if gone(d, j.off, ss) {
		return nil, ErrLost
	}
	broken, last, err := failing(d, j.off, int64(len(j.buf)), limit, func(at, n int64) error {
		sec := disk.AlignedBuf(int(n))
		copy(sec, j.buf[at-j.off:])
		_, err := d.WriteAt(sec, at)
		return err
	})
	if err == nil && last && gone(d, j.off, ss) {
		err = ErrLost
	}
	if err != nil {
		return nil, err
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
