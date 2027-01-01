package disk

import (
	"io"
	"os"
	"sync"
)

// Unwritten sagt, wie viele Bytes beim Schreiben in eine Datei höchstens auf die Platte warten sollen; 0 heißt unbegrenzt.
// Das System nimmt Daten schneller an, als eine langsame Platte sie schreibt, und gibt diesen Speicher erst danach wieder
// her. Auf einem Rechner mit wenig Arbeitsspeicher bleibt sonst für andere Programme nichts übrig.
var Unwritten func() int64

// brake zählt mit, was seit dem letzten Warten geschrieben wurde.
type brake struct {
	mu   sync.Mutex
	open int64
}

// brake wartet, bis die Platte nachgekommen ist, wenn zu viel offen ist.
func (d *dev) brake(n int) error {
	if d.direct || !d.IsFile() {
		return nil
	}
	return d.waiting.wrote(d.f, n)
}

func (b *brake) wrote(f *os.File, n int) error {
	if Unwritten == nil {
		return nil
	}
	limit := Unwritten()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.open += int64(n); limit <= 0 || b.open < limit {
		return nil
	}
	b.open = 0
	return f.Sync()
}

type braked struct {
	f *os.File
	b brake
}

func (w *braked) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if err == nil {
		err = w.b.wrote(w.f, n)
	}
	return n, err
}

// Braked schreibt nach f und wartet wie ein mit Open geöffnetes Abbild, wenn bei wenig Arbeitsspeicher zu viel offen ist.
func Braked(f *os.File) io.Writer { return &braked{f: f} }
