package fsx

import (
	"errors"
	"fmt"
	"io"
)

// GapError: Die Datei ist in voller Länge geschrieben, ein Teil des Inhalts fehlt aber. Dort stehen Nullen.
type GapError struct{ Missing int64 }

func (e *GapError) Error() string {
	return fmt.Sprintf("%d Bytes nicht lesbar – dort stehen Nullen", e.Missing)
}

// salvageBlock: So klein liest readGaps nach einem Fehler weiter. Mehr als das geht um einen defekten Sektor nicht verloren.
const salvageBlock = 4096

// readGaps füllt p ab off. Nach einem Lesefehler versucht es den Rest in kleinen Stücken; was auch dann nicht geht, wird
// zu Nullen. lost erfährt davon (Bereich in p, darf nil sein). Liefert die Zahl der fehlenden Bytes.
func readGaps(r ReaderAt, p []byte, off int64, lost func(from, to int)) (missing int64) {
	gap := func(from, to int) {
		for i := range p[from:to] {
			p[from+i] = 0
		}
		missing += int64(to - from)
		if lost != nil {
			lost(from, to)
		}
	}
	if off < 0 {
		gap(0, len(p))
		return missing
	}
	n, err := r.ReadAt(p, off)
	if n >= len(p) {
		return 0
	}
	if err == nil || errors.Is(err, io.EOF) { // hinter dem Ende hilft auch kein zweiter Versuch
		gap(n, len(p))
		return missing
	}
	for n < len(p) {
		to := n + salvageBlock - int((off+int64(n))%salvageBlock)
		if to > len(p) {
			to = len(p)
		}
		k := 0
		if n > 0 || to < len(p) { // sonst wäre es genau derselbe Versuch noch einmal
			k, _ = r.ReadAt(p[n:to], off+int64(n))
		}
		if n+k < to {
			gap(n+k, to)
		}
		n = to
	}
	return missing
}

// content schreibt den Inhalt einer Datei der Reihe nach, höchstens size Bytes, und merkt sich, was fehlt.
type content struct {
	w         io.Writer
	size, pos int64
	valid     int64 // dahinter steht laut Dateisystem noch nichts: Nullen statt der alten Daten im Cluster
	missing   int64
	buf       []byte
}

func newContent(w io.Writer, size int64) *content {
	return &content{w: w, size: size, valid: size}
}

func (c *content) full() bool { return c.pos >= c.size }

// clip begrenzt n auf den Rest der Datei.
func (c *content) clip(n int64) int64 { return minI64(n, c.size-c.pos) }

// emit schreibt fertige Daten.
func (c *content) emit(b []byte) error {
	b = b[:c.clip(int64(len(b)))]
	if len(b) == 0 {
		return nil
	}
	n, err := c.w.Write(b)
	c.pos += int64(n)
	return err
}

var zeroBlock [64 << 10]byte

// zero schreibt n Nullen, etwa für eine Lücke.
func (c *content) zero(n int64) error {
	for n = c.clip(n); n > 0; {
		k := minI64(n, int64(len(zeroBlock)))
		if err := c.emit(zeroBlock[:k]); err != nil {
			return err
		}
		n -= k
	}
	return nil
}

// lose schreibt Nullen für n Bytes, die da sein müssten.
func (c *content) lose(n int64) error {
	n = c.clip(n)
	c.missing += n
	return c.zero(n)
}

// copy schreibt n Bytes ab off der Quelle.
func (c *content) copy(r ReaderAt, off, n int64) error {
	n = c.clip(n)
	data := minI64(n, c.valid-c.pos)
	for rest := data; rest > 0; {
		if c.buf == nil {
			c.buf = make([]byte, minI64(1<<20, c.size))
		}
		b := c.buf[:minI64(rest, int64(len(c.buf)))]
		c.missing += readGaps(r, b, off, nil)
		if err := c.emit(b); err != nil {
			return err
		}
		off += int64(len(b))
		rest -= int64(len(b))
	}
	if data < 0 {
		data = 0
	}
	return c.zero(n - data)
}

// finish füllt den Rest auf und meldet, wenn etwas fehlt. holes: Am Ende darf eine Lücke sein; sonst fehlen dort Daten.
func (c *content) finish(holes bool) error {
	rest := c.size - c.pos
	if !holes && c.valid > c.pos {
		if err := c.lose(c.valid - c.pos); err != nil {
			return err
		}
		rest = c.size - c.pos
	}
	if err := c.zero(rest); err != nil {
		return err
	}
	return gapErr(c.missing)
}

func gapErr(missing int64) error {
	if missing == 0 {
		return nil
	}
	return &GapError{missing}
}
