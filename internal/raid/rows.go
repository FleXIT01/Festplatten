package raid

import (
	"bytes"
	"fmt"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
)

// rowTable hält für eine Chunkgröße fest, was sich ohne Kenntnis der Reihenfolge über die Zeilen sagen lässt. Alle
// Reihenfolgen teilen sich das Ergebnis, gelesen wird nur einmal.
type rowTable struct {
	once sync.Once
	rows []rowInfo
}

type rowInfo struct {
	row  int64
	zero []bool // je Mitglied (in der Reihenfolge der Eingabe): Chunk leer
	full int    // vorhandene Mitglieder mit Inhalt
	skip bool   // keine Aussage: etwas ist unlesbar oder mit einem einzigen Byte gefüllt (etwa 0xFF)
	q    int    // einziges Mitglied, ohne das die XOR-Summe aller übrigen 0 ist (RAID 6: Q); -1 unbekannt
}

const rowSamples = 400

func (t *rowTable) load(devs []disk.Device, chunk, off int64) {
	size := int64(-1)
	for _, d := range devs {
		if d != nil && (size < 0 || d.Size()-off < size) {
			size = d.Size() - off
		}
	}
	if chunk <= 0 || size < chunk {
		return
	}
	probe := chunk
	if probe > 4096 {
		probe = 4096
	}
	n := size / chunk
	step := n/rowSamples + 1
	cnt := (n + step - 1) / step
	head, tail := make([][][]byte, len(devs)), make([][][]byte, len(devs))
	var wg sync.WaitGroup
	for i, d := range devs {
		if d == nil {
			continue
		}
		head[i], tail[i] = make([][]byte, cnt), make([][]byte, cnt)
		wg.Add(1)
		go func(i int, d disk.Device) { // jede Platte für sich, der Reihe nach
			defer wg.Done()
			for k := int64(0); k < cnt; k++ {
				at := off + k*step*chunk
				head[i][k], tail[i][k] = keep(readAt(d, at, int(probe))), keep(readAt(d, at+chunk-probe, int(probe)))
			}
		}(i, d)
	}
	wg.Wait()
	for k := int64(0); k < cnt; k++ {
		ri := rowInfo{row: k * step, zero: make([]bool, len(devs)), q: -1}
		h, t2 := make([][]byte, len(devs)), make([][]byte, len(devs))
		for i, d := range devs {
			if d != nil {
				h[i], t2[i] = head[i][k], tail[i][k]
				ri.zero[i] = isZeroes(h[i]) && isZeroes(t2[i])
				ri.skip = ri.skip || h[i] == nil || t2[i] == nil || isFill(h[i]) || isFill(t2[i])
				if !ri.zero[i] {
					ri.full++
				}
			}
		}
		if ri.q = oddOneOut(h); ri.q < 0 {
			ri.q = oddOneOut(t2)
		}
		t.rows = append(t.rows, ri)
	}
}

var zeroes = make([]byte, 4096)

// keep spart Speicher: Leere Stücke teilen sich denselben Puffer.
func keep(b []byte) []byte {
	if b != nil && bytes.Equal(b, zeroes[:len(b)]) {
		return zeroes[:len(b)]
	}
	return b
}

func isZeroes(b []byte) bool { return b != nil && bytes.Equal(b, zeroes[:len(b)]) }

func isFill(b []byte) bool {
	return len(b) > 1 && b[0] != 0 && bytes.Equal(b[1:], b[:len(b)-1])
}

// oddOneOut findet das Mitglied, ohne das die XOR-Summe der übrigen 0 ist. -1: keines, mehrere oder zu wenig Inhalt.
func oddOneOut(bs [][]byte) int {
	x := make([]byte, 4096)
	used := 0
	for _, b := range bs {
		if b == nil {
			return -1
		}
		if !isZeroes(b) {
			used++
		}
		xorInto(x, b)
	}
	if used < 3 {
		return -1
	}
	found := -1
	for i, b := range bs {
		if bytes.Equal(x[:len(b)], b) {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	return found
}

func xorInto(x, b []byte) {
	for i := range b {
		x[i] ^= b[i]
	}
}

// parityEvidence prüft unabhängig vom Dateisystem, ob die Parität zur angenommenen Lage passt: In Zeilen, in denen
// manche Chunks leer sind, darf der Paritäts-Chunk nicht leer sein. Bei RAID 6 verrät sich die Q-Platte selbst.
func parityEvidence(c *Config, rows []rowInfo, perm []int) (int, string) {
	if c.Level != 5 && c.Level != 6 && c.Level != 4 {
		return 0, ""
	}
	n := len(perm)
	good, bad, present := 0, 0, 0
	for _, m := range c.Members {
		if m != nil {
			present++
		}
	}
	for _, ri := range rows {
		pd, qd, _ := c.geometry(n, ri.row, 0)
		if c.Level == 6 && ri.q >= 0 {
			if perm[qd] == ri.q {
				good++
			} else {
				bad++
			}
			continue
		}
		if ri.skip || ri.full == 0 || ri.full == present || c.Members[pd] == nil {
			continue
		}
		if ri.zero[perm[pd]] {
			bad++
		} else {
			good++
		}
	}
	if good+bad < 3 {
		return 0, ""
	}
	return (good - 4*bad) * 20 / (good + bad), fmt.Sprintf("Paritätsrotation: %d passende, %d widersprechende Zeilen", good, bad)
}

// qEvidence rechnet Q (RAID 6) für einige Zeilen nach. Das stimmt nur, wenn auch die Reihenfolge der Daten stimmt.
func qEvidence(c *Config, rows []rowInfo) (good, bad int) {
	n := len(c.Members)
	if c.Level != 6 {
		return 0, 0
	}
	for _, m := range c.Members {
		if m == nil {
			return 0, 0
		}
	}
	for _, ri := range rows {
		if good+bad >= 32 {
			break
		}
		if ri.q < 0 { // zu wenig Inhalt für eine Aussage
			continue
		}
		pd, qd, _ := c.geometry(n, ri.row, 0)
		x := make([]byte, 512)
		ok := true
		for i, m := range c.Members {
			b := readAt(m, c.DataOffset[i]+ri.row*c.Chunk, len(x))
			if b == nil {
				ok = false
				break
			}
			switch i {
			case pd:
			case qd:
				xorInto(x, b)
			default:
				mulXor(x, b, gfPow(c.slot(n, pd, qd, i)))
			}
		}
		if !ok {
			continue
		}
		if isZeroes(x) {
			good++
		} else {
			bad++
		}
	}
	return good, bad
}
