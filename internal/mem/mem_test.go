package mem

import (
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake stellt einen Rechner nach, dessen freier Speicher sich während des Tests ändert.
func fake(t *testing.T, total, free, swap int64) *atomic.Int64 {
	t.Helper()
	var avail atomic.Int64
	avail.Store(free)
	oldProbe, oldRefresh, oldTight := probe, refresh, OnTight
	mu.Lock()
	probe, refresh, at = func() (state, bool) { return state{total, avail.Load(), swap}, true }, 0, time.Time{}
	mu.Unlock()
	OnTight = nil
	t.Cleanup(func() {
		mu.Lock()
		probe, refresh, at = oldProbe, oldRefresh, time.Time{}
		mu.Unlock()
		OnTight = oldTight
	})
	return &avail
}

func TestMeasure(t *testing.T) {
	s, ok := measure()
	if !ok || s.total < 64*mib || s.avail <= 0 || s.avail > s.total {
		t.Fatalf("ok=%v insgesamt %d MB, frei %d MB", ok, s.total/mib, s.avail/mib)
	}
	t.Logf("insgesamt %d MB, frei %d MB, Auslagern %d MB", s.total/mib, s.avail/mib, s.swap/mib)
	t.Setenv("FPT_MEM", "200")
	if s, _ = measure(); s.total != 200*mib || s.avail > 200*mib {
		t.Errorf("FPT_MEM: %+v", s)
	}
}

func TestFit(t *testing.T) {
	avail := fake(t, 1024*mib, 800*mib, 0)
	for _, c := range []struct {
		free      int64
		want, min int
		each      int64
		n         int
	}{{800, 8, 1, 18, 8}, {200, 8, 1, 18, 3}, {600, 20, 1, 18, 16}, {20, 8, 1, 18, 1}, {0, 8, 2, 18, 2}, {800, 1, 1, 9000, 1}} {
		avail.Store(c.free * mib)
		if n := Fit(c.want, c.min, c.each*mib); n != c.n {
			t.Errorf("%+v: %d", c, n)
		}
	}
}

// TestPool: Wird es während der Arbeit eng, gibt der Pool Puffer her, und danach holt er sie sich wieder.
func TestPool(t *testing.T) {
	avail := fake(t, 1024*mib, 800*mib, 0)
	p := NewPool(mib, 2, 6)
	turn := func() {
		for i := 0; i < 20; i++ {
			p.Put((<-p.C)[:10])
		}
	}
	if turn(); p.Len() != 6 {
		t.Fatal("am Anfang", p.Len())
	}
	avail.Store(10 * mib)
	if turn(); p.Len() != 2 || len(p.C) != 2 {
		t.Fatal("knapp", p.Len(), len(p.C))
	}
	avail.Store(800 * mib)
	if turn(); p.Len() != 6 || len(p.C) != 6 {
		t.Fatal("wieder frei", p.Len(), len(p.C))
	}
	<-p.C
	if p.Reset(); len(p.C) != 6 || len(p.First()) != mib {
		t.Fatal("Reset", len(p.C))
	}
}

// TestBig: Zwei große Brocken, die nicht nebeneinander passen, kommen nacheinander dran; was nie geht, ist ein Fehler.
func TestBig(t *testing.T) {
	avail := fake(t, 1024*mib, 300*mib, 0)
	var wg sync.WaitGroup
	var held, most atomic.Int64
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			done, err := Big(200 * mib)
			if err != nil {
				t.Error(err)
				return
			}
			avail.Add(-200 * mib)
			if h := held.Add(1); h > most.Load() {
				most.Store(h)
			}
			time.Sleep(5 * time.Millisecond)
			held.Add(-1)
			avail.Add(200 * mib)
			done()
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d zugleich", most.Load())
	}
	if _, err := Big(400 * mib); err == nil {
		t.Error("400 MB bei 300 MB frei: kein Fehler")
	}
	if done, err := Big(290 * mib); err != nil {
		t.Error("allein muss es sich ausgehen:", err)
	} else {
		done()
	}
}

func TestKDF(t *testing.T) {
	avail := fake(t, 1024*mib, 2000*mib, 0)
	for _, c := range []struct {
		free       int64
		mem, times uint32
	}{{2000, 256, 4}, {400, 200, 6}, {50, 64, 16}} {
		avail.Store(c.free * mib)
		if m, n := KDF(256<<10, 4); m != c.mem<<10 || n != c.times {
			t.Errorf("%d MB frei: %d MiB, %d Durchläufe", c.free, m>>10, n)
		}
	}
}

func TestTune(t *testing.T) {
	old := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(old)
	avail := fake(t, 1024*mib, 500*mib, 0)
	tune(nil)
	wide := debug.SetMemoryLimit(-1)
	avail.Store(0)
	tune(nil)
	if tight := debug.SetMemoryLimit(-1); wide == math.MaxInt64 || tight >= wide || tight < 48*mib {
		t.Errorf("weit %d, eng %d", wide, tight)
	}
}
