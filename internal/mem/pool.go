package mem

import (
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Pool hält gleich große, ausgerichtete Puffer. Wird der Speicher knapp, schrumpft er bis auf min, sonst wächst er bis max.
type Pool struct {
	C chan []byte // freie Puffer: hier nehmen, mit Put zurückgeben

	size, min, max int
	mu             sync.Mutex
	all            [][]byte
}

// NewPool legt so viele Puffer an, wie in den freien Speicher passen.
func NewPool(size, min, max int) *Pool {
	p := &Pool{C: make(chan []byte, max), size: size, min: min, max: max}
	for n := Fit(max, min, int64(size)); len(p.all) < n; {
		take(int64(size))
		p.add()
	}
	return p
}

func (p *Pool) add() {
	b := disk.AlignedBuf(p.size)
	p.all = append(p.all, b)
	p.C <- b
}

// Put gibt einen Puffer zurück, auch einen gekürzten. Blockiert nie.
func (p *Pool) Put(b []byte) {
	b = b[:cap(b)]
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.all) > p.min && Low() {
		for i, x := range p.all {
			if &x[0] == &b[0] {
				p.all = append(p.all[:i], p.all[i+1:]...)
				break
			}
		}
		return
	}
	p.C <- b
	if len(p.all) < p.max && take(4*int64(p.size)) { // nur wachsen, wenn reichlich da ist
		p.add()
	}
}

// Reset holt alle Puffer zurück. Niemand darf dann noch einen benutzen.
func (p *Pool) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.C) > 0 {
		<-p.C
	}
	for _, b := range p.all {
		p.C <- b
	}
}

// First ist ein Puffer für jemanden, der allein ist (nach Reset).
func (p *Pool) First() []byte { return p.all[0] }

// Len ist die Zahl der Puffer.
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.all)
}
