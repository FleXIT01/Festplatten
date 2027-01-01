package wipe

import (
	"bytes"
	"fmt"
	"math"
	"runtime"
	"sort"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
	"github.com/flexit01/festplatten/internal/ui"
)

// Zurücklesen und Vergleichen. Lesen, Sollinhalt erzeugen und Vergleichen laufen nebeneinander, damit das
// Laufwerk nie auf den Rechner wartet; ausgewertet wird in der Reihenfolge auf dem Laufwerk.

// checkpointEvery: So oft wird gemerkt, wo es nach einer Unterbrechung weitergeht.
var checkpointEvery = 10 * time.Second

// workers: Wie viele Fäden Daten erzeugen. Zufall kostet Rechenzeit (rund 2 GB/s je Kern), Muster fast keine.
func workers(o Options, gen generator) int {
	if _, ok := gen.(*patternGen); ok {
		return 1
	}
	n := (32 << 20) / o.ChunkSize // große Blöcke brauchen viel Speicher
	if c := runtime.NumCPU(); n > c {
		n = c
	}
	if n > 4 {
		n = 4
	}
	if n < 1 {
		n = 1
	}
	return mem.Fit(n, 1, 2*int64(o.ChunkSize))
}

type readJob struct {
	off  int64
	buf  []byte
	err  error
	same bool
	done chan struct{}
}

// readBack liest alle Blöcke, die next liefert, und vergleicht sie. stop wartet, bis nichts mehr liest.
func readBack(d disk.Device, o Options, gen generator, next func() (off, n int64, ok bool)) (jobs <-chan *readJob, free *mem.Pool, stop func()) {
	w := workers(o, gen)
	nbuf := w + 2
	bufs := mem.NewPool(o.ChunkSize, 1, nbuf)
	out, work := make(chan *readJob, nbuf), make(chan *readJob, nbuf)
	quit, ended := make(chan struct{}), make(chan struct{})
	for i := 0; i < w; i++ {
		go func() {
			want := make([]byte, o.ChunkSize)
			for j := range work {
				gen.fill(want[:len(j.buf)], j.off)
				j.same = j.err == nil && bytes.Equal(j.buf, want[:len(j.buf)])
				close(j.done)
			}
		}()
	}
	go func() {
		defer close(ended)
		defer close(out)
		defer close(work)
		for {
			off, n, ok := next()
			if !ok {
				return
			}
			var b []byte
			select {
			case b = <-bufs.C:
			case <-quit:
				return
			}
			j := &readJob{off: off, buf: b[:n], done: make(chan struct{})}
			_, j.err = d.ReadAt(j.buf, off)
			work <- j // nie voll: höchstens nbuf Blöcke unterwegs
			out <- j
		}
	}()
	return out, bufs, func() { close(quit); <-ended }
}

// verifyPass vergleicht den Durchgang ab from mit dem Sollinhalt. checkpoint bekommt die Stelle, bis zu der
// alles geprüft ist (nicht bei Stichproben).
func verifyPass(d disk.Device, o Options, gen generator, from int64, pr *PassResult, bad map[int64]bool, checkpoint func(int64)) error {
	chunk := int64(o.ChunkSize)
	offsets := sampleOffsets(o, chunk)
	pos, k := from, 0
	next := func() (off, n int64, ok bool) {
		if offsets != nil {
			if k >= len(offsets) {
				return 0, 0, false
			}
			off = offsets[k]
			k++
		} else {
			off = pos
			pos += chunk
		}
		if n = o.End - off; n > chunk {
			n = chunk
		}
		return off, n, n > 0
	}
	jobs, free, stop := readBack(d, o, gen, next)
	defer stop()
	done, last := from-o.Start, time.Now()
	for j := range jobs {
		<-j.done
		if o.stopped() {
			if offsets == nil {
				checkpoint(j.off)
			}
			return ErrAborted
		}
		if !j.same {
			if err := inspect(d, o, gen, j, pr, bad); err != nil {
				return err
			}
		}
		n := int64(len(j.buf))
		pr.VerifiedBytes += n
		done += n
		if o.Progress != nil {
			o.Progress.Set(done)
		}
		free.Put(j.buf)
		if offsets == nil && time.Since(last) > checkpointEvery {
			checkpoint(j.off + n)
			last = time.Now()
		}
	}
	return nil
}

// inspect sieht sich einen Block an, der nicht lesbar ist oder nicht stimmt, und zählt die betroffenen Sektoren.
func inspect(d disk.Device, o Options, gen generator, j *readJob, pr *PassResult, bad map[int64]bool) error {
	ss := int64(sectorSize(d))
	n := int64(len(j.buf))
	unread := map[int64]bool{}
	if j.err != nil {
		if gone(d, j.off, ss) {
			return ErrLost
		}
		broken, _, err := failing(d, j.off, n, math.MaxInt32, func(at, m int64) error {
			b := disk.AlignedBuf(int(m))
			_, err := d.ReadAt(b, at)
			if err == nil {
				copy(j.buf[at-j.off:], b)
			}
			return err
		})
		if err != nil {
			return err
		}
		for _, s := range broken {
			unread[s], bad[s] = true, true
			pr.VerifyFailures++
		}
	}
	want := make([]byte, n)
	gen.fill(want, j.off)
	for s := int64(0); s < n; s += ss {
		e := s + ss
		if e > n {
			e = n
		}
		if unread[j.off+s] || bytes.Equal(j.buf[s:e], want[s:e]) {
			continue
		}
		pr.VerifyFailures++
		if len(pr.VerifySamples) < 100 {
			pr.VerifySamples = append(pr.VerifySamples, j.off+s)
		}
	}
	if o.Progress != nil && pr.VerifyFailures > 0 {
		o.Progress.SetExtra(ui.Red(fmt.Sprintf(" Abweichungen: %d", pr.VerifyFailures)))
	}
	return nil
}

// sampleOffsets wählt die Prüfstellen der Stichproben-Verifikation; nil heißt: alles prüfen.
func sampleOffsets(o Options, chunk int64) []int64 {
	if o.Verify != VerifySample || o.SamplePct <= 0 || o.SamplePct >= 100 {
		return nil
	}
	var offsets []int64
	total := (o.End - o.Start + chunk - 1) / chunk
	want := int64(float64(total) * o.SamplePct / 100)
	if want < 1 {
		want = 1
	}
	// Stichproben mit kryptographischem Zufall: die Prüfstellen dürfen nicht
	// vorhersagbar sein, sonst könnte manipulierte Firmware gezielt nur sie löschen
	pick := map[int64]bool{0: true, total - 1: true}
	for int64(len(pick)) < want && int64(len(pick)) < total {
		pick[RandIndex(total)] = true
	}
	for k := range pick {
		offsets = append(offsets, o.Start+k*chunk)
	}
	sort.Slice(offsets, func(a, b int) bool { return offsets[a] < offsets[b] })
	if o.Progress != nil {
		o.Progress.Reset(fmt.Sprintf("Stichproben-Verifikation %.0f%%", o.SamplePct), int64(len(offsets))*chunk)
	}
	return offsets
}
