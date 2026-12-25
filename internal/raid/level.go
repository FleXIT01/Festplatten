package raid

import (
	"bytes"
	"fmt"
	"math/bits"

	"github.com/flexit01/festplatten/internal/disk"
)

// levelStats zählt an vielen Stellen, wie sich die Mitglieder zueinander verhalten.
type levelStats struct {
	n       int // Mitglieder
	missing int
	filled  int     // Stellen mit Inhalt
	same    int     // alle gleich
	xor0    int     // XOR aller Mitglieder = 0 (RAID 5)
	six     int     // XOR ohne genau ein Mitglied = 0 (RAID 6)
	six3    int     // Stellen, an denen das zu erkennen wäre
	eq      [][]int // Paar i,j gleich (nur Stellen mit Inhalt)
	pair    [][]int // Stellen mit Inhalt bei i oder j
}

// sampleOffsets verteilt Prüfstellen über das Laufwerk, erst grob, dann immer feiner. Jede zweite liegt vorne, wo
// fast immer Daten sind.
func sampleOffsets(size int64) []int64 {
	var out []int64
	seen := map[int64]bool{}
	add := func(o int64) {
		if o = o / 4096 * 4096; o >= 0 && o+4096 <= size && !seen[o] {
			seen[o] = true
			out = append(out, o)
		}
	}
	front := size / 16
	for k := uint32(1); k <= 1024; k++ {
		f := int64(bits.Reverse32(k) >> 12) // 0 … 2^20: 1/2, 1/4, 3/4, 1/8 …
		add(size >> 20 * f)
		add(front * f >> 20)
	}
	return out
}

func measureLevel(devs []disk.Device) levelStats {
	s := levelStats{n: len(devs), eq: make([][]int, len(devs)), pair: make([][]int, len(devs))}
	size := int64(-1)
	for i, d := range devs {
		s.eq[i], s.pair[i] = make([]int, len(devs)), make([]int, len(devs))
		if d == nil {
			s.missing++
		} else if size < 0 || d.Size() < size {
			size = d.Size()
		}
	}
	if s.n-s.missing < 2 {
		return s
	}
	for k, off := range sampleOffsets(size) {
		if k >= 128 && s.filled >= 128 {
			break
		}
		bs := make([][]byte, len(devs))
		ok, used := true, 0
		for i, d := range devs {
			if d == nil {
				continue
			}
			if bs[i] = keep(readAt(d, off, 4096)); bs[i] == nil {
				ok = false
				break
			}
			if !isZeroes(bs[i]) {
				used++
			}
		}
		if ok && used > 0 {
			s.add(bs, used)
		}
	}
	return s
}

func (s *levelStats) add(bs [][]byte, used int) {
	s.filled++
	same := true
	var first []byte
	x := make([]byte, 4096)
	for i, a := range bs {
		if a == nil {
			continue
		}
		if first == nil {
			first = a
		}
		same = same && bytes.Equal(a, first)
		xorInto(x, a)
		for j := i + 1; j < len(bs); j++ {
			if b := bs[j]; b != nil && !(isZeroes(a) && isZeroes(b)) {
				s.pair[i][j]++
				if bytes.Equal(a, b) {
					s.eq[i][j]++
				}
			}
		}
	}
	if same {
		s.same++
	} else if isZeroes(x) {
		s.xor0++
	}
	if s.missing == 0 && used >= 3 && !same {
		s.six3++
		if !isZeroes(x) && oddOneOut(bs) >= 0 {
			s.six++
		}
	}
}

// paired: Jedes Mitglied hat genau einen festen Partner mit gleichem Inhalt (RAID 10).
func (s *levelStats) paired() bool {
	if s.missing > 0 || s.n < 4 || s.n%2 != 0 {
		return false
	}
	partner := make([]int, s.n)
	for i := 0; i < s.n; i++ {
		for j := i + 1; j < s.n; j++ {
			if s.pair[i][j] >= 4 && s.eq[i][j]*10 >= s.pair[i][j]*9 {
				partner[i]++
				partner[j]++
			}
		}
	}
	for _, p := range partner {
		if p != 1 {
			return false
		}
	}
	return true
}

// levels leitet die möglichen RAID-Arten ab und begründet sie.
func (s *levelStats) levels() ([]int, string) {
	if s.n-s.missing < 2 {
		return s.open(), "zu wenige Mitglieder für eine Ebenen-Erkennung"
	}
	if s.filled == 0 {
		return s.open(), "Mitglieder enthalten an den Prüfstellen nur Nullen"
	}
	switch {
	case s.same*10 >= s.filled*9:
		return []int{1}, fmt.Sprintf("%d/%d Stichproben identisch → Spiegelung (RAID 1)", s.same, s.filled)
	case s.paired():
		return []int{10}, "Je zwei Mitglieder sind gleich → gespiegelte Paare (RAID 10)"
	case s.missing == 0 && s.xor0*10 >= s.filled*7:
		return []int{5}, fmt.Sprintf("%d/%d Stichproben XOR = 0 → Parität (RAID 5/4)", s.xor0, s.filled)
	case s.six3 >= 4 && s.six*10 >= s.six3*7:
		return []int{6}, fmt.Sprintf("%d/%d Stichproben mit doppelter Parität → RAID 6", s.six, s.six3)
	}
	var lv []int
	for _, l := range s.open() {
		// Vollständig und mit genug Inhalt, aber die Parität geht nirgends auf: dann ist es das nicht
		if s.missing == 0 && (l == 5 && s.filled >= 8 && s.xor0*10 < s.filled || l == 6 && s.six3 >= 8 && s.six*10 < s.six3 || l == 10 && s.n%2 == 0 && s.filled >= 8 && s.n > 2) {
			continue
		}
		lv = append(lv, l)
	}
	return lv, fmt.Sprintf("weder Spiegel noch einfache Parität (%d/%d gleich, %d XOR-0)", s.same, s.filled, s.xor0)
}

func (s *levelStats) open() []int {
	if s.n < 4 {
		return []int{0, 5, -1}
	}
	return []int{0, 5, 6, 10, -1}
}
