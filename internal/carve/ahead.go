package carve

import (
	"strconv"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// Vorauslesen: Während ein Block ausgewertet wird, kommen die nächsten schon vom Laufwerk und werden auf den übrigen
// Kernen nach Signaturen durchsucht. Ausgewertet wird weiterhin streng der Reihe nach. Gelesen wird immer nur an einer
// Stelle zugleich, und was die Auswertung aus einem vorausgelesenen Block braucht, holt sie sich von dort – auf
// Festplatten gibt es dadurch keine zusätzlichen Kopfbewegungen.

// chunkBufs: so viele Blöcke sind höchstens gleichzeitig im Speicher (der ausgewertete mitgezählt).
const chunkBufs = 2 + 2*(strconv.IntSize/64)

// scanned ist das Ergebnis der Suche in einem Block.
type scanned struct {
	cs           []cand
	moovs, eocds []int64
	zero         int64
}

type scanChunk struct {
	base int64
	b    []byte
	read chan struct{} // geschlossen: ok steht fest
	ok   bool
	done chan struct{} // geschlossen: res steht fest (nur bei ok)
	res  scanned
}

type readAhead struct {
	src  disk.Device
	size int64
	end  int64
	scan func(base int64, b []byte, lim int64) scanned
	bufs [][]byte

	mu    sync.Mutex
	more  *sync.Cond   // neuer Eintrag in list oder Leser beendet
	list  []*scanChunk // der ausgewertete Block und die vorausgelesenen, nach Position
	skip  int64        // bis hier braucht niemand mehr etwas
	alive bool         // der Leser läuft
	free  chan []byte
	quit  chan struct{}
	wg    sync.WaitGroup
}

func newReadAhead(src disk.Device, end int64, scan func(int64, []byte, int64) scanned) *readAhead {
	a := &readAhead{src: src, size: src.Size(), end: end, scan: scan}
	a.more = sync.NewCond(&a.mu)
	return a
}

// span: so viel wird ab base gelesen, und Funde bis lim gehören zu diesem Block.
func (a *readAhead) span(base int64) (n, lim int64) {
	n = min64(chunkSize+chunkOverlap, a.size-base)
	return n, min64(chunkSize, n)
}

// buffer liefert einen Block Speicher für jemanden, der selbst liest (nur bei angehaltenem Leser).
func (a *readAhead) buffer() []byte {
	if len(a.bufs) == 0 {
		a.bufs = append(a.bufs, disk.AlignedBuf(chunkSize+chunkOverlap))
	}
	return a.bufs[0]
}

func (a *readAhead) start(base int64) {
	for len(a.bufs) < chunkBufs {
		a.bufs = append(a.bufs, disk.AlignedBuf(chunkSize+chunkOverlap))
	}
	a.free, a.quit = make(chan []byte, chunkBufs), make(chan struct{})
	for _, b := range a.bufs {
		a.free <- b
	}
	a.alive = true
	a.wg.Add(1)
	go a.reader(base)
}

// stop beendet den Leser. Danach greift niemand mehr auf das Laufwerk oder die Puffer zu.
func (a *readAhead) stop() {
	if a.quit == nil {
		return
	}
	close(a.quit)
	a.wg.Wait()
	a.quit = nil
	a.mu.Lock()
	a.list = nil
	a.mu.Unlock()
}

func (a *readAhead) reader(base int64) {
	defer a.wg.Done()
	defer func() {
		a.mu.Lock()
		a.alive = false
		a.more.Broadcast()
		a.mu.Unlock()
	}()
	for ; base < a.end; base += chunkSize {
		var buf []byte
		select {
		case buf = <-a.free:
		case <-a.quit:
			return
		}
		select {
		case <-a.quit:
			return
		default:
		}
		n, lim := a.span(base)
		c := &scanChunk{base: base, b: buf[:n], read: make(chan struct{}), done: make(chan struct{})}
		a.mu.Lock()
		if base+lim <= a.skip { // gehört ganz zu einem Fund
			a.mu.Unlock()
			a.free <- buf
			continue
		}
		a.list = append(a.list, c)
		a.more.Broadcast()
		a.mu.Unlock()
		c.ok = disk.ReadFull(a.src, c.b, base) == nil
		close(c.read)
		if !c.ok {
			return // Lesefehler behandelt die Auswertung selbst, sobald sie dort ist
		}
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			c.res = a.scan(c.base, c.b, lim)
			close(c.done)
		}()
	}
}

// next liefert den Block ab base; alles davor wird frei. ok ist false, wenn er sich nicht ganz lesen ließ –
// dann ist der Leser beendet.
func (a *readAhead) next(base int64) *scanChunk {
	a.mu.Lock()
	for {
		for len(a.list) > 0 && a.list[0].base < base {
			old := a.list[0]
			a.list = a.list[1:]
			a.mu.Unlock()
			<-old.read
			if old.ok {
				<-old.done
			}
			a.free <- old.b[:cap(old.b)]
			a.mu.Lock()
		}
		if len(a.list) > 0 || !a.alive {
			break
		}
		a.more.Wait()
	}
	if len(a.list) == 0 { // noch nicht gestartet oder nach einem Lesefehler beendet
		a.mu.Unlock()
		a.stop()
		a.start(base)
		return a.next(base)
	}
	c := a.list[0]
	a.mu.Unlock()
	<-c.read
	if c.ok {
		<-c.done
	}
	return c
}

// skipTo: Blöcke, die ganz vor end liegen, muss niemand mehr lesen.
func (a *readAhead) skipTo(end int64) {
	a.mu.Lock()
	a.skip = end
	a.mu.Unlock()
}

// at liefert die Daten ab pos aus einem Block, der schon gelesen ist oder gerade gelesen wird (sonst nil).
func (a *readAhead) at(pos int64) []byte {
	a.mu.Lock()
	var c *scanChunk
	for _, x := range a.list {
		if pos >= x.base && pos < x.base+int64(len(x.b)) {
			c = x
			break
		}
	}
	a.mu.Unlock()
	if c == nil {
		return nil
	}
	if <-c.read; !c.ok {
		return nil
	}
	return c.b[pos-c.base:]
}

// lockedDev lässt immer nur einen Leser zugleich an das Laufwerk.
type lockedDev struct {
	disk.Device
	mu sync.Mutex
}

func (l *lockedDev) ReadAt(p []byte, off int64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Device.ReadAt(p, off)
}
