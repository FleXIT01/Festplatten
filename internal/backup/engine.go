package backup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Options eines Sicherungslaufs.
type Options struct {
	Source     string
	SourceInfo string
	Note       string
	// Unused: freie Bereiche [Start, Länge] – werden nicht gelesen (nur belegte Bereiche sichern).
	Unused   [][2]int64
	Workers  int
	Progress func(done, total int64)
	Stop     <-chan struct{}
	// ReadRetries je Block bei Lesefehlern (Standard 3).
	ReadRetries int
}

// ErrStopped: Lauf abgebrochen (der Ordner bleibt gültig; nächster Lauf verwendet Blöcke wieder).
var ErrStopped = errors.New("abgebrochen")

// Run sichert src als neuen Stand. Erst nach dem letzten Block wird der Stand geschrieben.
func (r *Repo) Run(src disk.Device, o Options) (*Snapshot, error) {
	unlock, err := r.Lock("Sicherung " + o.Source)
	if err != nil {
		return nil, err
	}
	defer unlock()
	start := time.Now()
	r.cleanTemp()
	if _, err := r.LoadIndex(); err != nil {
		return nil, err
	}
	cs := int64(r.Cfg.ChunkSize)
	size := src.Size()
	n := int((size + cs - 1) / cs)
	snap := &Snapshot{Time: nowUTC(), Source: o.Source, SourceInfo: o.SourceInfo, Note: o.Note, Size: size,
		SectorSize: src.SectorSize(), ChunkSize: int(cs), UsedOnly: len(o.Unused) > 0, Blocks: make([]string, n)}
	snap.Host, _ = os.Hostname()
	if o.ReadRetries <= 0 {
		o.ReadRetries = 3
	}
	w := o.Workers
	if w <= 0 {
		w = runtime.NumCPU()
		if w > 8 {
			w = 8
		}
		if w < 2 {
			w = 2
		}
	}
	unused := normalize(o.Unused)
	var (
		next     int64 = -1
		done     atomic.Int64
		st       Stats
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	stopped := func() bool {
		if o.Stop == nil {
			return false
		}
		select {
		case <-o.Stop:
			return true
		default:
			return false
		}
	}
	fail := func(e error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = e
		}
		mu.Unlock()
	}
	failed := func() bool { mu.Lock(); defer mu.Unlock(); return firstErr != nil }
	sec := int64(src.SectorSize())
	if sec <= 0 {
		sec = 512
	}
	for i := 0; i < w; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, cs)
			for {
				idx := atomic.AddInt64(&next, 1)
				if idx >= int64(n) || failed() {
					return
				}
				if stopped() {
					fail(ErrStopped)
					return
				}
				off := idx * cs
				ln := cs
				if off+ln > size {
					ln = size - off
				}
				if covers(unused, off, ln) {
					snap.Blocks[idx] = FreeID
					mu.Lock()
					st.SkipBytes += ln
					mu.Unlock()
					report(o.Progress, &done, ln, size)
					continue
				}
				b := buf[:ln]
				if err := readFull(src, b, off, o.ReadRetries, sec); err != nil {
					fail(fmt.Errorf("Lesefehler bei %d: %v", off, err))
					return
				}
				// teilweise freie Blöcke: freie Teile als Nullen speichern (bessere Deduplizierung)
				zeroUnused(unused, b, off)
				if allZero(b) {
					snap.Blocks[idx] = ZeroID
					mu.Lock()
					st.ZeroBytes += ln
					st.ReadBytes += ln
					mu.Unlock()
					report(o.Progress, &done, ln, size)
					continue
				}
				id := r.ChunkID(b)
				isNew, stored, err := r.Put(id, b)
				if err != nil {
					fail(fmt.Errorf("Schreiben in den Sicherungsordner: %v", err))
					return
				}
				snap.Blocks[idx] = id
				mu.Lock()
				st.ReadBytes += ln
				if isNew {
					st.NewChunks++
					st.NewBytes += int64(stored)
				} else {
					st.ReusedBytes += ln
				}
				mu.Unlock()
				report(o.Progress, &done, ln, size)
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	st.Seconds = time.Since(start).Seconds()
	snap.Stats = st
	if err := r.SaveSnapshot(snap); err != nil {
		return nil, err
	}
	return snap, nil
}

func report(p func(int64, int64), done *atomic.Int64, n, total int64) {
	v := done.Add(n)
	if p != nil {
		p(v, total)
	}
}

// readFull liest mit Wiederholungen; bei bleibendem Fehler wird abgebrochen (eine Sicherung mit
// Lücken wäre irreführend – für defekte Laufwerke ist „fpt rescue“ da).
func readFull(d disk.Device, b []byte, off int64, tries int, sec int64) error {
	var err error
	for t := 0; t < tries; t++ {
		var n int
		n, err = d.ReadAt(b, off)
		if n == len(b) {
			return nil
		}
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		time.Sleep(time.Duration(t+1) * 200 * time.Millisecond)
	}
	return fmt.Errorf("%v (für defekte Laufwerke zuerst „fpt rescue“ verwenden)", err)
}

func allZero(b []byte) bool {
	for len(b) >= 8 {
		if b[0]|b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// normalize sortiert und verschmilzt Bereiche [Start, Länge].
func normalize(in [][2]int64) [][2]int64 {
	if len(in) == 0 {
		return nil
	}
	a := append([][2]int64(nil), in...)
	sort.Slice(a, func(i, j int) bool { return a[i][0] < a[j][0] })
	out := [][2]int64{a[0]}
	for _, x := range a[1:] {
		l := &out[len(out)-1]
		if x[0] <= l[0]+l[1] {
			if e := x[0] + x[1]; e > l[0]+l[1] {
				l[1] = e - l[0]
			}
		} else {
			out = append(out, x)
		}
	}
	return out
}

// covers: liegt [off, off+n) vollständig in einem freien Bereich?
func covers(u [][2]int64, off, n int64) bool {
	i := sort.Search(len(u), func(i int) bool { return u[i][0]+u[i][1] > off })
	return i < len(u) && u[i][0] <= off && u[i][0]+u[i][1] >= off+n
}

// zeroUnused setzt freie Teilbereiche im Puffer auf Null.
func zeroUnused(u [][2]int64, b []byte, off int64) {
	end := off + int64(len(b))
	i := sort.Search(len(u), func(i int) bool { return u[i][0]+u[i][1] > off })
	for ; i < len(u) && u[i][0] < end; i++ {
		s, e := u[i][0], u[i][0]+u[i][1]
		if s < off {
			s = off
		}
		if e > end {
			e = end
		}
		for j := s - off; j < e-off; j++ {
			b[j] = 0
		}
	}
}
