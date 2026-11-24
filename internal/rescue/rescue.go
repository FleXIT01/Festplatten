package rescue

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Options steuern den Rettungsvorgang.
type Options struct {
	MapFile    string
	Cmdline    string
	BlockSize  int           // Lesegröße Phase 1 (Standard 64 KiB)
	Retries    int           // Wiederholungen für defekte Sektoren
	Reverse    bool          // Phase 1 rückwärts
	NoScrape   bool          // Scrape-Phase überspringen (schnell)
	NoTrim     bool          // Trim-Phase überspringen
	SlowRead   time.Duration // langsamer Lesevorgang → Bereich zunächst überspringen
	FillBad    bool          // unlesbare Sektoren im Ziel mit Markierung füllen
	MaxSkip    int64         // maximale Sprungweite
	Start, End int64
	Stop       *int32
	Progress   *ui.Progress
	Log        func(string, ...interface{})
}

// Stats fasst das Ergebnis zusammen.
type Stats struct {
	Rescued   int64         `json:"rescued_bytes"`
	Bad       int64         `json:"bad_bytes"`
	Pending   int64         `json:"pending_bytes"`
	ErrAreas  int           `json:"error_areas"`
	ReadErrs  int64         `json:"read_errors"`
	Elapsed   time.Duration `json:"elapsed_ns"`
	Completed bool          `json:"completed"`
}

type engine struct {
	src, dst disk.Device
	o        Options
	m        *Map
	ss       int64
	buf      []byte
	readErrs int64
	lastSave time.Time
	marker   []byte
}

func (e *engine) logf(f string, a ...interface{}) {
	if e.o.Log != nil {
		e.o.Log(f, a...)
	}
}

func (e *engine) stopped() bool { return e.o.Stop != nil && atomic.LoadInt32(e.o.Stop) != 0 }

func (e *engine) save(force bool) {
	if force || time.Since(e.lastSave) > 20*time.Second {
		if err := e.m.Save(e.o.MapFile, e.o.Cmdline); err != nil {
			e.logf("Mapdatei speichern: %v", err)
		}
		e.lastSave = time.Now()
	}
}

func (e *engine) progress() {
	if e.o.Progress == nil {
		return
	}
	t := e.m.Totals()
	e.o.Progress.Set(t[Finished] + t[BadSector])
	e.o.Progress.SetExtra(fmt.Sprintf(" | gerettet %s, defekt %s, Fehlerbereiche %d", ui.SI(t[Finished]), ui.SI(t[BadSector]), e.m.Errors()))
}

// read liest einen Bereich; liefert Fehler und Dauer.
func (e *engine) read(pos int64, n int) ([]byte, time.Duration, error) {
	b := e.buf[:n]
	t0 := time.Now()
	err := disk.ReadFull(e.src, b, pos)
	return b, time.Since(t0), err
}

func (e *engine) write(pos int64, b []byte) error {
	_, err := e.dst.WriteAt(b, pos)
	return err
}

func (e *engine) markBad(pos, size int64) {
	if !e.o.FillBad || size <= 0 {
		return
	}
	b := disk.AlignedBuf(int(size))
	for i := range b {
		b[i] = e.marker[i%len(e.marker)]
	}
	_ = e.write(pos, b)
}

// Run rettet src nach dst.
func Run(src, dst disk.Device, o Options) (*Stats, error) {
	if o.BlockSize <= 0 {
		o.BlockSize = 64 << 10
	}
	ss := int64(src.SectorSize())
	if ss <= 0 {
		ss = 512
	}
	o.BlockSize = int((int64(o.BlockSize) + ss - 1) / ss * ss)
	if o.End <= 0 || o.End > src.Size() {
		o.End = src.Size()
	}
	if o.MaxSkip <= 0 {
		o.MaxSkip = src.Size() / 100
		if o.MaxSkip < 1<<20 {
			o.MaxSkip = 1 << 20
		}
	}
	if dst.IsFile() && dst.Size() < o.End {
		if err := disk.Grow(dst, src.Size()); err != nil {
			return nil, err
		}
	}
	if !dst.IsFile() && dst.Size() < o.End {
		return nil, fmt.Errorf("Ziel (%s) ist kleiner als die Quelle (%s)", ui.SI(dst.Size()), ui.SI(o.End))
	}
	e := &engine{src: src, dst: dst, o: o, ss: ss, buf: disk.AlignedBuf(o.BlockSize), marker: []byte("FPT-BADSECTOR!!\n")}
	var m *Map
	if o.MapFile != "" {
		if lm, err := LoadMap(o.MapFile, src.Size()); err == nil {
			m = lm
			t := m.Totals()
			e.logf("Mapdatei geladen – Fortsetzung: %s bereits gerettet, %s offen", ui.SI(t[Finished]), ui.SI(t[NonTried]+t[NonTrimmed]+t[NonScraped]))
		}
	}
	if m == nil {
		m = NewMap(src.Size())
		if o.Start > 0 {
			m.Set(0, o.Start, Finished)
		}
		if o.End < src.Size() {
			m.Set(o.End, src.Size()-o.End, Finished)
		}
	}
	e.m = m
	t0 := time.Now()
	if o.Progress != nil {
		o.Progress.Reset("Rettung", src.Size())
	}
	phases := []struct {
		name string
		fn   func() error
	}{
		{"Phase 1: Kopieren (schnell, Fehler überspringen)", func() error { return e.copyPass(o.Reverse, true) }},
		{"Phase 2: Kopieren übersprungener Bereiche", func() error { return e.copyPass(!o.Reverse, false) }},
	}
	if !o.NoTrim {
		phases = append(phases, struct {
			name string
			fn   func() error
		}{"Phase 3: Trimmen der Fehlerränder", e.trimPass})
	}
	if !o.NoScrape {
		phases = append(phases, struct {
			name string
			fn   func() error
		}{"Phase 4: Scrapen (sektorweise)", e.scrapePass})
	}
	for i := 0; i < o.Retries; i++ {
		rev := i%2 == 0
		phases = append(phases, struct {
			name string
			fn   func() error
		}{fmt.Sprintf("Phase 5: Wiederholung %d/%d", i+1, o.Retries), func() error { return e.retryPass(rev) }})
	}
	var runErr error
	for pi, ph := range phases {
		e.m.CurPass = pi + 1
		e.logf("%s", ph.name)
		if err := ph.fn(); err != nil {
			runErr = err
			break
		}
		e.save(true)
	}
	e.m.CurStatus = Finished
	e.save(true)
	_ = dst.Sync()
	if o.Progress != nil {
		e.progress()
		o.Progress.Finish()
	}
	t := e.m.Totals()
	st := &Stats{Rescued: t[Finished], Bad: t[BadSector], Pending: t[NonTried] + t[NonTrimmed] + t[NonScraped],
		ErrAreas: e.m.Errors(), ReadErrs: e.readErrs, Elapsed: time.Since(t0)}
	st.Completed = runErr == nil && st.Pending == 0
	return st, runErr
}

// copyPass liest alle '?'-Bereiche blockweise; bei Fehlern wird übersprungen.
func (e *engine) copyPass(reverse, skip bool) error {
	e.m.CurStatus = NonTried
	regions := e.m.Find(NonTried)
	if reverse {
		for i, j := 0, len(regions)-1; i < j; i, j = i+1, j-1 {
			regions[i], regions[j] = regions[j], regions[i]
		}
	}
	bs := int64(e.o.BlockSize)
	for _, r := range regions {
		skipSize := bs
		pos := r.Pos
		end := r.End()
		if reverse {
			pos = end
		}
		for {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			var cur, n int64
			if !reverse {
				if pos >= end {
					break
				}
				n = bs
				if end-pos < n {
					n = end - pos
				}
				cur = pos
			} else {
				if pos <= r.Pos {
					break
				}
				n = bs
				if pos-r.Pos < n {
					n = pos - r.Pos
				}
				cur = pos - n
			}
			if e.m.StatusAt(cur) != NonTried {
				if !reverse {
					pos += n
				} else {
					pos -= n
				}
				continue
			}
			e.m.CurrentPos = cur
			data, dur, err := e.read(cur, int(n))
			if err == nil {
				if werr := e.write(cur, data); werr != nil {
					return fmt.Errorf("Schreibfehler am Ziel bei %d: %v", cur, werr)
				}
				e.m.Set(cur, n, Finished)
				skipSize = bs
				if skip && e.o.SlowRead > 0 && dur > e.o.SlowRead {
					// langsamer Bereich: vorerst überspringen
					jump := skipSize * 16
					if !reverse {
						pos = cur + n + jump
					} else {
						pos = cur - jump
					}
					e.progress()
					continue
				}
			} else {
				e.readErrs++
				e.m.Set(cur, n, NonTrimmed)
				if skip {
					skipSize *= 2
					if skipSize > e.o.MaxSkip {
						skipSize = e.o.MaxSkip
					}
					if !reverse {
						pos = cur + n + skipSize
					} else {
						pos = cur - skipSize
					}
					e.progress()
					e.save(false)
					continue
				}
			}
			if !reverse {
				pos = cur + n
			} else {
				pos = cur
			}
			e.progress()
			e.save(false)
		}
	}
	return nil
}

func (e *engine) readSector(pos int64) bool {
	data, _, err := e.read(pos, int(e.ss))
	if err != nil {
		e.readErrs++
		return false
	}
	if werr := e.write(pos, data); werr != nil {
		return false
	}
	return true
}

// trimPass liest Fehlerbereiche von beiden Rändern sektorweise ein.
func (e *engine) trimPass() error {
	e.m.CurStatus = NonTrimmed
	for _, r := range e.m.Find(NonTrimmed) {
		lo, hi := r.Pos, r.End()
		for lo < hi {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			e.m.CurrentPos = lo
			if e.readSector(lo) {
				e.m.Set(lo, e.ss, Finished)
				lo += e.ss
				continue
			}
			e.m.Set(lo, e.ss, BadSector)
			e.markBad(lo, e.ss)
			lo += e.ss
			break
		}
		for hi > lo {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			s := hi - e.ss
			e.m.CurrentPos = s
			if e.readSector(s) {
				e.m.Set(s, e.ss, Finished)
				hi = s
				continue
			}
			e.m.Set(s, e.ss, BadSector)
			e.markBad(s, e.ss)
			hi = s
			break
		}
		if hi > lo {
			e.m.Set(lo, hi-lo, NonScraped)
		}
		e.progress()
		e.save(false)
	}
	return nil
}

// scrapePass liest verbliebene Bereiche Sektor für Sektor.
func (e *engine) scrapePass() error {
	e.m.CurStatus = NonScraped
	for _, r := range e.m.Find(NonScraped) {
		for p := r.Pos; p < r.End(); p += e.ss {
			if e.stopped() {
				return fmt.Errorf("abgebrochen")
			}
			e.m.CurrentPos = p
			if e.readSector(p) {
				e.m.Set(p, e.ss, Finished)
			} else {
				e.m.Set(p, e.ss, BadSector)
				e.markBad(p, e.ss)
			}
			e.progress()
			e.save(false)
		}
	}
	return nil
}

// retryPass versucht defekte Sektoren erneut.
func (e *engine) retryPass(reverse bool) error {
	e.m.CurStatus = BadSector
	regs := e.m.Find(BadSector)
	var secs []int64
	for _, r := range regs {
		for p := r.Pos; p < r.End(); p += e.ss {
			secs = append(secs, p)
		}
	}
	if reverse {
		for i, j := 0, len(secs)-1; i < j; i, j = i+1, j-1 {
			secs[i], secs[j] = secs[j], secs[i]
		}
	}
	for _, p := range secs {
		if e.stopped() {
			return fmt.Errorf("abgebrochen")
		}
		e.m.CurrentPos = p
		if e.readSector(p) {
			e.m.Set(p, e.ss, Finished)
		}
		e.progress()
		e.save(false)
	}
	return nil
}
