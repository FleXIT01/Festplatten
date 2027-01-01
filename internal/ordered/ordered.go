// Package ordered verteilt Arbeit auf mehrere Kerne und liefert die Ergebnisse in der ursprünglichen
// Reihenfolge – für alles, was blockweise gerechnet (komprimiert, entpackt, geprüft) und dann der Reihe nach
// geschrieben wird.
package ordered

import (
	"hash"
	"runtime"
	"sync"

	"github.com/flexit01/festplatten/internal/mem"
)

const (
	maxWorkers = 16       // mehr bringt neben dem Lesen und Hashen nichts
	perWorker  = 18 << 20 // zwei Blöcke zu 4 MiB unterwegs, je vorher und nachher, und was das Packen braucht
)

// Workers ist die übliche Zahl gleichzeitiger Arbeiter auf diesem Rechner: einer je Kern, bei wenig Speicher weniger.
func Workers() int {
	n := runtime.NumCPU()
	if n > maxWorkers {
		n = maxWorkers
	}
	return mem.Fit(n, 1, perWorker)
}

// Run lässt produce Aufträge erzeugen, rechnet sie mit n Arbeitern gleichzeitig und gibt die Ergebnisse in der
// Reihenfolge der Aufträge an consume. Höchstens etwa 2n Aufträge sind gleichzeitig unterwegs; wird der Speicher knapp, nur
// noch einer.
//
// newWorker wird je Arbeiter einmal aufgerufen; so kann jeder eigene Puffer behalten. consume läuft in der
// aufrufenden Goroutine. Liefert consume einen Fehler, gibt emit false zurück, und produce soll enden. Run kehrt
// erst zurück, wenn alles beendet ist: Danach greift niemand mehr auf Quelle oder Puffer zu. Bei einem Fehler
// von produce werden die Ergebnisse davor noch verarbeitet.
func Run[J, R any](n int, produce func(emit func(J) bool) error, newWorker func() func(J) R, consume func(R) error) error {
	if n < 1 {
		n = 1
	}
	type task struct {
		job J
		out chan R
	}
	tasks := make(chan task)
	order := make(chan chan R, n)
	quit := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work := newWorker()
			for t := range tasks {
				t.out <- work(t.job)
			}
		}()
	}
	var prodErr error
	var inFlight flight
	go func() {
		defer close(order) // zuletzt: danach ist prodErr gültig
		defer close(tasks)
		prodErr = produce(func(j J) bool {
			if mem.Low() {
				inFlight.drain()
			}
			inFlight.add(1)
			t := task{j, make(chan R, 1)}
			select {
			case order <- t.out:
			case <-quit:
				inFlight.add(-1)
				return false
			}
			select {
			case tasks <- t:
				return true
			case <-quit:
				return false
			}
		})
	}()
	var err error
	for out := range order {
		if err == nil { // sonst nur noch leeren, bis produce fertig ist
			if err = consume(<-out); err != nil {
				close(quit)
			}
		}
		inFlight.add(-1)
	}
	wg.Wait()
	if err != nil {
		return err
	}
	return prodErr
}

// flight zählt, was unterwegs ist.
type flight struct {
	mu   sync.Mutex
	n    int
	idle *sync.Cond
}

func (f *flight) add(d int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.n += d; f.n == 0 && f.idle != nil {
		f.idle.Broadcast()
	}
}

// drain wartet, bis nichts mehr unterwegs ist.
func (f *flight) drain() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.idle == nil {
		f.idle = sync.NewCond(&f.mu)
	}
	for f.n > 0 {
		f.idle.Wait()
	}
}

// Hashes berechnet mehrere Prüfsummen über denselben Datenstrom gleichzeitig, jede auf einem eigenen Kern.
type Hashes struct {
	ch []chan hashJob
	wg sync.WaitGroup
}

type hashJob struct {
	b    []byte
	done *sync.WaitGroup
}

// NewHashes startet die Berechnung; Close muss immer aufgerufen werden.
func NewHashes(hs ...hash.Hash) *Hashes {
	x := &Hashes{}
	for _, h := range hs {
		h, c := h, make(chan hashJob, 2)
		x.ch = append(x.ch, c)
		x.wg.Add(1)
		go func() {
			defer x.wg.Done()
			for j := range c {
				h.Write(j.b)
				j.done.Done()
			}
		}()
	}
	return x
}

// Write reiht b ein. b darf erst wieder verändert werden, wenn Wait der Rückgabe zurückgekehrt ist.
func (x *Hashes) Write(b []byte) *sync.WaitGroup {
	var done sync.WaitGroup
	done.Add(len(x.ch))
	for _, c := range x.ch {
		c <- hashJob{b, &done}
	}
	return &done
}

// Close wartet auf alles Eingereihte; danach liefert Sum der übergebenen Hashes das Ergebnis.
func (x *Hashes) Close() {
	for _, c := range x.ch {
		close(c)
	}
	x.ch = nil
	x.wg.Wait()
}
