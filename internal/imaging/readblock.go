package imaging

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// blockReader liest große Blöcke und kommt mit defekten Stellen zurecht.
type blockReader struct {
	src    disk.Device
	skip   bool       // Unlesbares mit Nullen füllen statt abbrechen
	unused [][2]int64 // freie Bereiche: dort ist ein Defekt egal
	stop   *int32
	bad    *badList // darf nil sein
}

// readError nennt die erste unlesbare Stelle.
type readError struct {
	off int64
	err error
}

func (e *readError) Error() string { return e.err.Error() }
func (e *readError) Unwrap() error { return e.err }

// Einkreisen einer defekten Stelle: Ein Laufwerk braucht für jeden Fehlversuch oft Sekunden, für lesbare Stücke
// fast nichts. Wenige Stufen halten beides klein (8 MiB: rund 100 statt 16384 Zugriffe).
var splitSteps = []int{256 << 10, 4 << 10}

// read liest einen Block. Fehler werden wiederholt (USB-Aussetzer); bleibt es dabei, kreist split die Stelle ein.
func (r *blockReader) read(b []byte, off int64) error {
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			if stopped(r.stop) {
				return ErrStopped
			}
			time.Sleep(time.Duration(try) * retryDelay)
		}
		if err = disk.ReadFull(r.src, b, off); err == nil || deviceGone(err) {
			return err
		}
		if disk.Lost(r.src) {
			return errLost
		}
	}
	return r.split(b, off, 0, err)
}

func (r *blockReader) split(b []byte, off int64, level int, cause error) error {
	ss := r.src.SectorSize()
	step := ss
	if level < len(splitSteps) && splitSteps[level] > ss {
		step = splitSteps[level]
	}
	for s := 0; s < len(b); s += step {
		e := s + step
		if e > len(b) {
			e = len(b)
		}
		part, at := b[s:e], off+int64(s)
		if stopped(r.stop) {
			return ErrStopped
		}
		if covered(r.unused, at, int64(len(part))) {
			clearBytes(part)
			continue
		}
		err := disk.ReadFull(r.src, part, at)
		switch {
		case err == nil:
			continue
		case deviceGone(err):
			return err
		case disk.Lost(r.src):
			return errLost
		}
		if len(part) > ss {
			if err := r.split(part, at, level+1, err); err != nil {
				return err
			}
			continue
		}
		if !r.skip {
			return &readError{at, err}
		}
		clearBytes(part)
		r.bad.add(at, int64(len(part)))
	}
	return nil
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// readErrorAt: „Lesefehler bei …“ mit der genauen Stelle, sonst mit dem Anfang des Blocks.
func readErrorAt(err error, block int64) (int64, error) {
	if e, ok := err.(*readError); ok {
		return e.off, e.err
	}
	return block, err
}

// blockError macht aus dem Fehler eines Blocks die Meldung für den Benutzer.
func blockError(err error, block int64) error {
	switch {
	case err == ErrStopped:
		return err
	case deviceGone(err):
		return lostErr(block, err)
	}
	at, err := readErrorAt(err, block)
	return fmt.Errorf("Lesefehler bei %d: %v", at, err)
}

// badList sammelt die unlesbaren Bereiche; mehrere Leser tragen gleichzeitig ein.
type badList struct {
	mu   sync.Mutex
	rs   [][2]int64
	note func() // einmal, beim ersten Fund
}

func (l *badList) add(off, n int64) {
	if l == nil {
		return
	}
	l.mu.Lock()
	first := len(l.rs) == 0
	if k := len(l.rs) - 1; k >= 0 && l.rs[k][0]+l.rs[k][1] == off {
		l.rs[k][1] += n
	} else {
		l.rs = append(l.rs, [2]int64{off, n})
	}
	note := l.note
	l.mu.Unlock()
	if first && note != nil {
		note()
	}
}

// ranges liefert die Bereiche vor limit, sortiert und zusammengefasst.
func (l *badList) ranges(limit int64) [][2]int64 {
	l.mu.Lock()
	rs := append([][2]int64(nil), l.rs...)
	l.mu.Unlock()
	sort.Slice(rs, func(i, j int) bool { return rs[i][0] < rs[j][0] })
	var out [][2]int64
	for _, r := range rs {
		if r[0] >= limit {
			break
		}
		if k := len(out) - 1; k >= 0 && r[0] <= out[k][0]+out[k][1] {
			if e := r[0] + r[1] - out[k][0]; e > out[k][1] {
				out[k][1] = e
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func rangeBytes(rs [][2]int64) (n int64) {
	for _, r := range rs {
		n += r[1]
	}
	return n
}

func lostErr(off int64, err error) error {
	return fmt.Errorf("Quelle nicht mehr erreichbar bei %d: %v (abgesteckt? USB-Kabel/Strom prüfen)", off, err)
}
