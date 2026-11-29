package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Progress zeigt Fortschritt mit Rate und Restzeit an. Threadsicher.
type Progress struct {
	done    int64 // zuerst: atomarer Zugriff braucht 8-Byte-Ausrichtung (32-Bit-Systeme)
	Label   string
	total   int64
	start   time.Time
	last    time.Time
	mu      sync.Mutex
	extra   atomic.Value // string
	stopped bool
	silent  bool
	// Callback für GUI/Fernsteuerung (optional)
	OnUpdate func(done, total int64, rate float64, eta time.Duration, extra string)
}

// NewProgress erstellt einen Fortschrittsbalken.
func NewProgress(label string, total int64) *Progress {
	p := &Progress{Label: TE(label), total: total, start: time.Now()}
	p.extra.Store("")
	return p
}

// Reset setzt Zähler (z. B. für neuen Durchgang) zurück.
func (p *Progress) Reset(label string, total int64) {
	p.mu.Lock()
	p.Label = TE(label)
	p.total = total
	atomic.StoreInt64(&p.done, 0)
	p.start = time.Now()
	p.last = time.Time{}
	p.stopped = false
	p.mu.Unlock()
}

// SetExtra setzt einen Zusatztext (z. B. Fehlerzähler).
func (p *Progress) SetExtra(s string) { p.extra.Store(TE(s)) }

// Add erhöht den Fortschritt.
func (p *Progress) Add(n int64) { p.Set(atomic.AddInt64(&p.done, n)) }

// Set setzt den absoluten Fortschritt.
func (p *Progress) Set(v int64) {
	atomic.StoreInt64(&p.done, v)
	now := time.Now()
	p.mu.Lock()
	if now.Sub(p.last) < 250*time.Millisecond && v < p.total {
		p.mu.Unlock()
		return
	}
	p.last = now
	p.mu.Unlock()
	p.render(false)
}

// Done gibt den aktuellen Stand zurück.
func (p *Progress) Done() int64 { return atomic.LoadInt64(&p.done) }

// Rate in Bytes/s.
func (p *Progress) Rate() float64 {
	el := time.Since(p.start).Seconds()
	if el <= 0 {
		return 0
	}
	return float64(p.Done()) / el
}

func (p *Progress) render(final bool) {
	done := p.Done()
	rate := p.Rate()
	var eta time.Duration
	if rate > 0 && p.total > done {
		eta = time.Duration(float64(p.total-done)/rate) * time.Second
	}
	extra, _ := p.extra.Load().(string)
	if p.OnUpdate != nil {
		p.OnUpdate(done, p.total, rate, eta, extra)
	}
	if JSONProgress && !p.silent {
		emitJSON([]progressJSON{{Label: p.Label, Done: done, Total: p.total, Rate: rate, ETA: int64(eta.Seconds()), Extra: extra, Final: final}})
		return
	}
	if Quiet || p.silent {
		return
	}
	pct := 0.0
	if p.total > 0 {
		pct = float64(done) * 100 / float64(p.total)
	}
	const w = 28
	fill := int(pct / 100 * w)
	if fill > w {
		fill = w
	}
	bar := strings.Repeat("█", fill) + strings.Repeat("░", w-fill)
	line := fmt.Sprintf("\r%s %s %5.1f%%  %s / %s  %s/s  ETA %s %s",
		p.Label, Cyan(bar), pct, SI(done), SI(p.total), SI(int64(rate)), Duration(eta), extra)
	outMu.Lock()
	fmt.Fprint(os.Stdout, line+"\x1b[K")
	if final {
		fmt.Fprintln(os.Stdout)
	}
	outMu.Unlock()
}

// Finish schließt die Anzeige ab.
func (p *Progress) Finish() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	p.mu.Unlock()
	p.render(true)
}

// Snapshot liefert den aktuellen Zustand für Sammelanzeigen.
func (p *Progress) Snapshot() (label string, done, total int64, rate float64, eta time.Duration, extra string) {
	p.mu.Lock()
	label, total = p.Label, p.total
	p.mu.Unlock()
	done = p.Done()
	rate = p.Rate()
	if rate > 0 && total > done {
		eta = time.Duration(float64(total-done)/rate) * time.Second
	}
	extra, _ = p.extra.Load().(string)
	return
}

// JSONProgress: Fortschritt als maschinenlesbare Zeilen ausgeben (für die GUI),
// aktiviert über die Umgebungsvariable FPT_PROGRESS=json.
var JSONProgress = os.Getenv("FPT_PROGRESS") == "json"

// ProgressPrefix leitet eine Fortschrittszeile ein (Record Separator).
const ProgressPrefix = "\x1eFPT-PROGRESS "

type progressJSON struct {
	Name  string  `json:"name,omitempty"`
	Label string  `json:"label"`
	Done  int64   `json:"done"`
	Total int64   `json:"total"`
	Rate  float64 `json:"rate"`
	ETA   int64   `json:"eta"`
	Extra string  `json:"extra,omitempty"`
	Final bool    `json:"final,omitempty"`
}

func emitJSON(items []progressJSON) {
	b, _ := json.Marshal(items)
	outMu.Lock()
	fmt.Fprintf(os.Stdout, "%s%s\n", ProgressPrefix, b)
	outMu.Unlock()
}

// EmitProgress meldet einen einfachen Fortschritt (JSON-Modus) – für Schritte ohne Balken.
func EmitProgress(label string, done, total int64) {
	if JSONProgress {
		emitJSON([]progressJSON{{Label: label, Done: done, Total: total}})
	}
}

// Multi zeigt mehrere Fortschritte gleichzeitig (paralleles Löschen).
type Multi struct {
	names []string
	items []*Progress
	stop  chan struct{}
	done  chan struct{}
}

// NewMulti startet eine Sammelanzeige; die einzelnen Fortschritte werden stumm geschaltet.
func NewMulti(names []string, items []*Progress) *Multi {
	m := &Multi{names: names, items: items, stop: make(chan struct{}), done: make(chan struct{})}
	for _, p := range items {
		p.silent = true
	}
	go m.loop()
	return m
}

func (m *Multi) draw(first bool) {
	if JSONProgress {
		var items []progressJSON
		for i, p := range m.items {
			label, done, total, rate, eta, extra := p.Snapshot()
			items = append(items, progressJSON{Name: m.names[i], Label: label, Done: done, Total: total, Rate: rate, ETA: int64(eta.Seconds()), Extra: extra})
		}
		emitJSON(items)
		return
	}
	outMu.Lock()
	defer outMu.Unlock()
	if !first {
		fmt.Fprintf(os.Stdout, "\x1b[%dA", len(m.items))
	}
	for i, p := range m.items {
		label, done, total, rate, eta, extra := p.Snapshot()
		pct := 0.0
		if total > 0 {
			pct = float64(done) * 100 / float64(total)
		}
		fmt.Fprintf(os.Stdout, "\r%-14s %-28s %5.1f%%  %8s/s  ETA %-9s %s\x1b[K\n", m.names[i], label, pct, SI(int64(rate)), Duration(eta), extra)
	}
}

func (m *Multi) loop() {
	defer close(m.done)
	m.draw(true)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.stop:
			m.draw(false)
			return
		case <-t.C:
			m.draw(false)
		}
	}
}

// Stop beendet die Sammelanzeige.
func (m *Multi) Stop() {
	close(m.stop)
	<-m.done
}
