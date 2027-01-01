package backup

import (
	"bytes"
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
	"github.com/flexit01/festplatten/internal/mem"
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
	Stop     func() bool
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
	j := &job{r: r, src: src, o: o, unused: normalize(o.Unused), blocks: snap.Blocks, cs: cs, size: size, sec: int64(src.SectorSize())}
	if j.sec <= 0 {
		j.sec = 512
	}
	var wg sync.WaitGroup
	for i := 0; i < workers(o.Workers); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j.work()
		}()
	}
	wg.Wait()
	if j.err != nil {
		return nil, j.err
	}
	j.st.Seconds = time.Since(start).Seconds()
	snap.Stats = j.st
	if err := r.SaveSnapshot(snap); err != nil {
		return nil, err
	}
	return snap, nil
}

// workers: so viele wie Kerne, aber mindestens 2 und höchstens 8, damit das Laufwerk nicht springt.
func workers(want int) int {
	if want > 0 {
		return want
	}
	w := runtime.NumCPU()
	if w > 8 {
		w = 8
	}
	if w < 2 {
		w = 2
	}
	return mem.Fit(w, 1, perWorker)
}

// perWorker: ein Block, gepackt und verschlüsselt, dazu der Packer.
const perWorker = 12 << 20

// job ist eine laufende Sicherung. Mehrere Arbeiter holen sich reihum den nächsten Block.
type job struct {
	r             *Repo
	src           disk.Device
	o             Options
	unused        [][2]int64
	blocks        []string // Kennung je Block, jeder Arbeiter schreibt nur seinen eigenen
	cs, size, sec int64
	next, done    atomic.Int64

	mu  sync.Mutex
	st  Stats
	err error // erster Fehler, beendet alle Arbeiter
}

func (j *job) fail(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.err == nil {
		j.err = err
	}
}

func (j *job) failed() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err != nil
}

func (j *job) work() {
	buf := make([]byte, j.cs)
	for {
		idx := j.next.Add(1) - 1
		if idx >= int64(len(j.blocks)) || j.failed() {
			return
		}
		if j.o.Stop != nil && j.o.Stop() {
			j.fail(ErrStopped)
			return
		}
		off, ln := idx*j.cs, j.cs
		if off+ln > j.size {
			ln = j.size - off
		}
		if err := j.block(idx, off, buf[:ln]); err != nil {
			j.fail(err)
			return
		}
		report(j.o.Progress, &j.done, ln, j.size)
	}
}

// block sichert einen Block. Freie und leere Blöcke brauchen keinen Platz, schon vorhandene werden nur vermerkt.
func (j *job) block(idx, off int64, b []byte) error {
	ln := int64(len(b))
	if covers(j.unused, off, ln) {
		j.blocks[idx] = FreeID
		j.count(func(st *Stats) { st.SkipBytes += ln })
		return nil
	}
	if err := readFull(j.src, b, off, j.o.ReadRetries, j.sec); err != nil {
		return fmt.Errorf("Lesefehler bei %d: %v", off, err)
	}
	// teilweise freie Blöcke: freie Teile als Nullen speichern (bessere Deduplizierung)
	zeroUnused(j.unused, b, off)
	if allZero(b) {
		j.blocks[idx] = ZeroID
		j.count(func(st *Stats) { st.ZeroBytes += ln; st.ReadBytes += ln })
		return nil
	}
	id := j.r.ChunkID(b)
	isNew, stored, err := j.r.Put(id, b)
	if err != nil {
		return fmt.Errorf("Schreiben in den Sicherungsordner: %v", err)
	}
	j.blocks[idx] = id
	j.count(func(st *Stats) {
		st.ReadBytes += ln
		if isNew {
			st.NewChunks++
			st.NewBytes += int64(stored)
		} else {
			st.ReusedBytes += ln
		}
	})
	return nil
}

func (j *job) count(f func(*Stats)) {
	j.mu.Lock()
	f(&j.st)
	j.mu.Unlock()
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
	// „erstes Byte null und jedes gleich seinem Vorgänger“ – der Vergleich läuft viel schneller als eine Schleife
	return len(b) == 0 || b[0] == 0 && bytes.Equal(b[1:], b[:len(b)-1])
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
