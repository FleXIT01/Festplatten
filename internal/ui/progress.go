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
	done    atomic.Int64 // atomic.Int64 ist auch auf 32-Bit richtig ausgerichtet
	Label   string
	total   int64
	start   time.Time
	last    time.Time
	mu      sync.Mutex
	extra   atomic.Value // string
	stopped bool
	silent  bool
	count   bool         // zählt Dinge oder Prozent statt Bytes
	percent bool         // total ist 10000 = 100 %
	hist    []progSample // für die Restzeit: Stand der jüngeren Vergangenheit
	base    int64        // beim Fortsetzen schon erledigt (zählt nicht zur Rate)
	// Callback für GUI/Fernsteuerung (optional)
	OnUpdate func(done, total int64, rate float64, eta time.Duration, extra string)
}

// clock: Uhr (in Tests ersetzbar).
var clock = time.Now

type progSample struct {
	t    time.Time
	done int64
}

// NewProgress erstellt einen Fortschrittsbalken.
func NewProgress(label string, total int64) *Progress {
	p := &Progress{Label: TE(label), total: total, start: clock()}
	p.extra.Store("")
	return p
}

// NewCount ist ein Balken für Dinge, die keine Bytes sind: Dateien, Kombinationen oder Prozent (total 100).
func NewCount(label string, total int64) *Progress {
	p := NewProgress(label, total)
	p.count = true
	return p
}

// percentTotal: Schritte eines Prozentbalkens – Hundertstel, damit die Restzeit auch bei Stunden stimmt.
const percentTotal = 10000

// NewPercent ist ein Balken, der nur Prozent kennt (Set 0…10000 = 0…100 %).
func NewPercent(label string) *Progress {
	p := NewCount(label, percentTotal)
	p.percent = true
	return p
}

// SetOf meldet den Stand und passt die Gesamtzahl an, falls sie sich geändert hat (neuer Abschnitt).
func (p *Progress) SetOf(label string, done, total int64) {
	p.mu.Lock()
	fresh := p.total != total || done < p.done.Load()
	p.mu.Unlock()
	if fresh {
		p.Reset(label, total)
	}
	p.Set(done)
}

// Reset setzt Zähler (z. B. für neuen Durchgang) zurück.
func (p *Progress) Reset(label string, total int64) {
	p.mu.Lock()
	p.Label = TE(label)
	p.total = total
	p.done.Store(0)
	p.start = clock()
	p.last = time.Time{}
	p.hist = nil
	p.base = 0
	p.stopped = false
	p.mu.Unlock()
}

// Resume setzt einen fortgesetzten Lauf auf v: die Anzeige beginnt dort, Rate und Restzeit
// zählen nur, was ab jetzt geschafft wird.
func (p *Progress) Resume(v int64) {
	p.mu.Lock()
	p.base = v
	p.start = clock()
	p.hist = nil
	p.mu.Unlock()
	p.done.Store(v)
}

// SetExtra setzt einen Zusatztext (z. B. Fehlerzähler).
func (p *Progress) SetExtra(s string) { p.extra.Store(TE(s)) }

// Add erhöht den Fortschritt.
func (p *Progress) Add(n int64) { p.Set(p.done.Add(n)) }

// Set setzt den absoluten Fortschritt.
func (p *Progress) Set(v int64) {
	p.done.Store(v)
	now := clock()
	p.mu.Lock()
	if now.Sub(p.last) < 250*time.Millisecond && (p.total <= 0 || v < p.total) {
		p.mu.Unlock()
		return
	}
	p.last = now
	p.record(now, v)
	p.mu.Unlock()
	p.render(false)
}

// Done gibt den aktuellen Stand zurück.
func (p *Progress) Done() int64 { return p.done.Load() }

// Rate in Bytes/s.
func (p *Progress) Rate() float64 {
	p.mu.Lock() // Reset kann parallel laufen (Sammelanzeige mehrerer Laufwerke)
	start, base := p.start, p.base
	p.mu.Unlock()
	el := clock().Sub(start).Seconds()
	if el <= 0 {
		return 0
	}
	return float64(p.Done()-base) / el
}

func (p *Progress) render(final bool) {
	label, done, total, rate, eta, extra := p.Snapshot()
	if p.OnUpdate != nil {
		p.OnUpdate(done, total, rate, eta, extra)
	}
	if JSONProgress && !p.silent {
		if p.percent { // nach außen: Anzahl von 100
			done, total, rate = done/100, total/100, rate/100
		}
		emitJSON([]progressJSON{{Label: label, Done: done, Total: total, Rate: rate, ETA: int64(eta.Seconds()), Extra: extra, Count: p.count, Final: final}})
		return
	}
	if Quiet || p.silent {
		return
	}
	pct := 0.0
	if total > 0 {
		pct = float64(done) * 100 / float64(total)
	}
	const w = 28
	fill := int(pct / 100 * w)
	if fill > w {
		fill = w
	}
	bar := strings.Repeat("█", fill) + strings.Repeat("░", w-fill)
	line := fmt.Sprintf("\r%s %s %5.1f%%  %s / %s  %s/s  ETA %s %s",
		label, Cyan(bar), pct, SI(done), SI(total), SI(int64(rate)), Duration(eta), extra)
	switch {
	case p.count && (total == 100 || p.percent):
		line = fmt.Sprintf("\r%s %s %5.1f%%  ETA %s %s", label, Cyan(bar), pct, Duration(eta), extra)
	case p.count && total > 0:
		line = fmt.Sprintf("\r%s %s %5.1f%%  %d / %d  ETA %s %s", label, Cyan(bar), pct, done, total, Duration(eta), extra)
	case p.count:
		line = fmt.Sprintf("\r%s  %d %s", label, done, extra)
	case total <= 0: // Gesamtmenge unbekannt (z. B. gepacktes Archiv): nur Menge und Tempo, kein Balken
		line = fmt.Sprintf("\r%s  %s  %s/s %s", label, SI(done), SI(int64(rate)), extra)
	}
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

// recentWindow: Zeitraum für Rate und Restzeit – das jüngste Viertel der Laufzeit, mind. 5 s.
// Der Durchschnitt seit Beginn hinkt hinterher: Am Anfang einer Platte liegen die meisten Dateien
// (langsam), dahinter oft nur Leere (schnell); Festplatten lesen außen doppelt so schnell wie innen.
func recentWindow(elapsed time.Duration) time.Duration {
	w := elapsed / 4
	if w < 5*time.Second {
		w = 5 * time.Second
	}
	return w
}

// record merkt sich den Stand (mu gehalten) und verwirft, was nie mehr gebraucht wird.
func (p *Progress) record(now time.Time, v int64) {
	if n := len(p.hist); n > 0 && now.Sub(p.hist[n-1].t) < time.Second {
		return // ein Stand je Sekunde genügt
	}
	p.hist = append(p.hist, progSample{now, v})
	from := now.Add(-recentWindow(now.Sub(p.start)))
	k := 0
	for k+1 < len(p.hist) && !p.hist[k+1].t.After(from) {
		k++
	}
	if k > 0 {
		p.hist = append(p.hist[:0], p.hist[k:]...)
	}
}

// recentRate: Bytes/s im jüngsten Zeitraum (0: noch zu wenig Verlauf).
func (p *Progress) recentRate(now time.Time, done int64) float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	from := now.Add(-recentWindow(now.Sub(p.start)))
	if !p.start.Before(from) {
		return 0 // noch kürzer als das Fenster: Durchschnitt ist dasselbe
	}
	for _, s := range p.hist {
		if !s.t.Before(from) {
			if dt := now.Sub(s.t).Seconds(); dt >= 1 && done >= s.done {
				return float64(done-s.done) / dt
			}
			break
		}
	}
	return 0
}

// Snapshot liefert den aktuellen Zustand für Sammelanzeigen. Rate und Restzeit beziehen sich
// während des Laufs auf die jüngere Vergangenheit, am Ende auf den Durchschnitt.
func (p *Progress) Snapshot() (label string, done, total int64, rate float64, eta time.Duration, extra string) {
	p.mu.Lock()
	label, total = p.Label, p.total
	p.mu.Unlock()
	done = p.Done()
	if total > 0 && done > total { // gelesen wird in ganzen Blöcken, die über das Ende reichen können
		done = total
	}
	rate = p.Rate()
	if total > done {
		if r := p.recentRate(clock(), done); r > 0 {
			rate = r
		}
	}
	if rate > 0 && total > done {
		eta = time.Duration(float64(total-done) / rate * float64(time.Second)).Round(time.Second)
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
	Count bool    `json:"count,omitempty"` // Anzahl oder Prozent statt Bytes
	Final bool    `json:"final,omitempty"`
}

func emitJSON(items []progressJSON) {
	b, _ := json.Marshal(items)
	outMu.Lock()
	fmt.Fprintf(os.Stdout, "%s%s\n", ProgressPrefix, b)
	outMu.Unlock()
}

// EmitProgress meldet eine Anzahl als Fortschritt (JSON-Modus) – für Schritte ohne Balken.
func EmitProgress(label string, done, total int64) {
	if JSONProgress {
		emitJSON([]progressJSON{{Label: label, Done: done, Total: total, Count: true}})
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
			items = append(items, progressJSON{Name: m.names[i], Label: label, Done: done, Total: total, Rate: rate, ETA: int64(eta.Seconds()), Extra: extra, Count: p.count})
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
