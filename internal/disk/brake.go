package disk

import "sync"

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
	if Unwritten == nil || d.direct || !d.IsFile() {
		return nil
	}
	limit := Unwritten()
	d.waiting.mu.Lock()
	defer d.waiting.mu.Unlock()
	if d.waiting.open += int64(n); limit <= 0 || d.waiting.open < limit {
		return nil
	}
	d.waiting.open = 0
	return d.f.Sync()
}
