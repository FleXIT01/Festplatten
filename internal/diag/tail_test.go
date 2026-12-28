package diag

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// tailDev liest dort nicht, wo bad es sagt, und kann ab einem Zeitpunkt hängen oder ganz ausfallen.
type tailDev struct {
	*testutil.MemDisk
	bad   func(off int64) bool
	reads atomic.Int32
	gone  int32         // ab diesem Zugriff scheitert alles (0: nie)
	hang  chan struct{} // unlesbare Stellen hängen, bis der Kanal zu ist
}

func (d *tailDev) ReadAt(b []byte, off int64) (int, error) {
	n := d.reads.Add(1)
	if d.gone > 0 && n >= d.gone {
		return 0, errors.New("weg")
	}
	if d.bad(off) {
		if d.hang != nil {
			<-d.hang
		}
		return 0, errors.New("Lesefehler")
	}
	return d.MemDisk.ReadAt(b, off)
}

func TestTailUnreadable(t *testing.T) {
	ui.Quiet = true
	const size = int64(64 << 20)
	never := func() bool { return false }
	sample := func(d *tailDev) *SampleResult { return Sample(d, 100, time.Minute, ui.NewCount("x", 100), never) }
	newDev := func(bad func(int64) bool) *tailDev { return &tailDev{MemDisk: testutil.NewMemDisk(size), bad: bad} }
	from := func(limit int64) func(int64) bool { return func(o int64) bool { return o >= limit } }

	for name, c := range map[string]struct {
		bad  func(int64) bool
		want bool
	}{
		"gefälscht ab der Hälfte":     {from(size / 2), true},
		"gefälscht ganz hinten":       {from(size * 8 / 10), true},
		"gesund":                      {from(size), false},
		"nur das letzte Stück":        {from(size * 95 / 100), false}, // zu wenig für einen Verdacht
		"defekter Bereich mittendrin": {func(o int64) bool { return o > size/3 && o < size/2 }, false},
		"nichts lesbar":               {from(0), false},
	} {
		d := newDev(c.bad)
		s := sample(d)
		d.reads.Store(0)
		if got, pending := TailUnreadable(d, s, time.Minute, never); got != c.want || pending {
			t.Errorf("%s: %v (hängt: %v), Stichprobe %+v", name, got, pending, s)
		}
		if n := d.reads.Load(); n > 20 {
			t.Errorf("%s: %d zusätzliche Zugriffe", name, n)
		}
	}

	// Defekt, bei dem die Stichprobe nach fünf Fehlern aufhört, dahinter aber wieder etwas kommt
	d := newDev(func(o int64) bool { return o > size/3 && o < size*9/10 })
	if got, _ := TailUnreadable(d, sample(d), time.Minute, never); got {
		t.Error("lesbares Ende, trotzdem Verdacht")
	}

	// Abgesteckt: Ab dem Nachlesen scheitert alles, auch was vorher ging
	d = newDev(from(size / 2))
	s := sample(d)
	d.gone = d.reads.Load() + 1
	if got, _ := TailUnreadable(d, s, time.Minute, never); got {
		t.Error("Laufwerk weg, trotzdem Verdacht")
	}
}

// Hängt ein Zugriff, geht „Anhalten“ trotzdem, und die Zeitgrenze gilt.
func TestTailUnreadableHangs(t *testing.T) {
	ui.Quiet = true
	const size = int64(64 << 20)
	d := &tailDev{MemDisk: testutil.NewMemDisk(size), bad: func(o int64) bool { return o >= size/2 }}
	s := Sample(d, 100, time.Minute, ui.NewCount("x", 100), func() bool { return false })
	d.hang = make(chan struct{})
	defer close(d.hang)

	var stop atomic.Bool
	time.AfterFunc(200*time.Millisecond, func() { stop.Store(true) })
	start := time.Now()
	got, pending := TailUnreadable(d, s, time.Minute, stop.Load)
	if got || !pending || time.Since(start) > 3*time.Second {
		t.Errorf("Anhalten: %v %v nach %v", got, pending, time.Since(start))
	}
	// Schon das Ende hängt: Ohne Antwort gibt es keinen Verdacht
	start = time.Now()
	got, pending = TailUnreadable(d, s, 200*time.Millisecond, func() bool { return false })
	if got || !pending || time.Since(start) > 3*time.Second {
		t.Errorf("Zeitgrenze: %v %v nach %v", got, pending, time.Since(start))
	}
}
