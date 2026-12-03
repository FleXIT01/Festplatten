// Package rescue rettet Daten von beschädigten Laufwerken (Imaging mit
// Fehlerumgehung, mehrphasig) mit GNU-ddrescue-kompatibler Mapdatei.
package rescue

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Status-Zeichen (kompatibel zu GNU ddrescue).
const (
	NonTried   = '?'
	NonTrimmed = '*'
	NonScraped = '/'
	BadSector  = '-'
	Finished   = '+'
)

// Region ist ein zusammenhängender Bereich mit Status.
type Region struct {
	Pos    int64
	Size   int64
	Status byte
}

// End liefert das Ende (exklusiv).
func (r Region) End() int64 { return r.Pos + r.Size }

// Map ist die Bereichskarte eines Rettungsvorgangs.
type Map struct {
	Regions    []Region
	CurrentPos int64
	CurStatus  byte
	CurPass    int
	Size       int64
	Binding    string // Zuordnung zu Quelle und Ziel (Kommentarzeile, ddrescue ignoriert sie)
}

const bindingPrefix = "# fpt-zuordnung: "

// NewMap erzeugt eine Karte mit einem unversuchten Bereich.
func NewMap(size int64) *Map {
	return &Map{Regions: []Region{{0, size, NonTried}}, CurStatus: NonTried, CurPass: 1, Size: size}
}

// Set setzt den Status eines Bereichs (teilt/verschmilzt Regionen).
// Betroffene Regionen werden per binärer Suche gefunden (kein Umsortieren).
func (m *Map) Set(pos, size int64, st byte) {
	if size <= 0 {
		return
	}
	end := pos + size
	rs := m.Regions
	i := sort.Search(len(rs), func(k int) bool { return rs[k].End() > pos })
	j := sort.Search(len(rs), func(k int) bool { return rs[k].Pos >= end })
	mid := make([]Region, 0, 3)
	if i < len(rs) && i < j && rs[i].Pos < pos {
		mid = append(mid, Region{rs[i].Pos, pos - rs[i].Pos, rs[i].Status})
	}
	mid = append(mid, Region{pos, size, st})
	if j > 0 && j-1 >= i && rs[j-1].End() > end {
		r := rs[j-1]
		mid = append(mid, Region{end, r.End() - end, r.Status})
	}
	// mit Nachbarn verschmelzen
	lo, hi := i, j
	if lo > 0 && rs[lo-1].End() == mid[0].Pos && rs[lo-1].Status == mid[0].Status {
		lo--
		mid[0] = Region{rs[lo].Pos, rs[lo].Size + mid[0].Size, mid[0].Status}
	}
	if hi < len(rs) && mid[len(mid)-1].End() == rs[hi].Pos && mid[len(mid)-1].Status == rs[hi].Status {
		mid[len(mid)-1].Size += rs[hi].Size
		hi++
	}
	merged := mid[:1]
	for _, r := range mid[1:] {
		if last := &merged[len(merged)-1]; last.Status == r.Status && last.End() == r.Pos {
			last.Size += r.Size
			continue
		}
		merged = append(merged, r)
	}
	out := make([]Region, 0, len(rs)-(hi-lo)+len(merged))
	out = append(out, rs[:lo]...)
	out = append(out, merged...)
	out = append(out, rs[hi:]...)
	m.Regions = out
}

// Find liefert Kopien aller Regionen mit Status st.
func (m *Map) Find(st byte) []Region {
	var out []Region
	for _, r := range m.Regions {
		if r.Status == st {
			out = append(out, r)
		}
	}
	return out
}

// StatusAt liefert den Status an einer Position.
func (m *Map) StatusAt(pos int64) byte {
	for _, r := range m.Regions {
		if pos >= r.Pos && pos < r.End() {
			return r.Status
		}
	}
	return NonTried
}

// Totals summiert Bytes je Status.
func (m *Map) Totals() map[byte]int64 {
	t := map[byte]int64{}
	for _, r := range m.Regions {
		t[r.Status] += r.Size
	}
	return t
}

// Errors zählt zusammenhängende Fehlerbereiche.
func (m *Map) Errors() int {
	n := 0
	for _, r := range m.Regions {
		if r.Status == BadSector || r.Status == NonTrimmed || r.Status == NonScraped {
			n++
		}
	}
	return n
}

// Save schreibt die Mapdatei atomar.
func (m *Map) Save(path, cmdline string) error {
	if path == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString("# Mapfile. Created by fpt (Festplatten-Toolkit), GNU-ddrescue-kompatibel\n")
	if cmdline != "" {
		b.WriteString("# Command line: " + cmdline + "\n")
	}
	b.WriteString("# Current time: " + time.Now().Format("2006-01-02 15:04:05") + "\n")
	if m.Binding != "" {
		b.WriteString(bindingPrefix + m.Binding + "\n")
	}
	b.WriteString("# current_pos  current_status  current_pass\n")
	b.WriteString(fmt.Sprintf("0x%08X     %c               %d\n", m.CurrentPos, m.CurStatus, m.CurPass))
	b.WriteString("#      pos        size  status\n")
	for _, r := range m.Regions {
		b.WriteString(fmt.Sprintf("0x%08X  0x%08X  %c\n", r.Pos, r.Size, r.Status))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadMap liest eine (GNU-ddrescue-)Mapdatei.
func LoadMap(path string, size int64) (*Map, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := &Map{Size: size, CurStatus: NonTried, CurPass: 1}
	sc := bufio.NewScanner(f)
	headerDone := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line+" ", bindingPrefix) {
			m.Binding = strings.TrimSpace(strings.TrimPrefix(line, strings.TrimSpace(bindingPrefix)))
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		if !headerDone {
			headerDone = true
			if len(fs) >= 2 {
				m.CurrentPos, _ = strconv.ParseInt(fs[0], 0, 64)
				m.CurStatus = fs[1][0]
				if len(fs) >= 3 {
					m.CurPass, _ = strconv.Atoi(fs[2])
				}
				continue
			}
		}
		if len(fs) < 3 {
			return nil, fmt.Errorf("Mapdatei fehlerhaft: %q", line)
		}
		p, e1 := strconv.ParseInt(fs[0], 0, 64)
		s, e2 := strconv.ParseInt(fs[1], 0, 64)
		if e1 != nil || e2 != nil {
			return nil, fmt.Errorf("Mapdatei fehlerhaft: %q", line)
		}
		m.Regions = append(m.Regions, Region{p, s, fs[2][0]})
	}
	if len(m.Regions) == 0 {
		return NewMap(size), nil
	}
	if last := m.Regions[len(m.Regions)-1]; last.End() < size {
		m.Regions = append(m.Regions, Region{last.End(), size - last.End(), NonTried})
	}
	return m, sc.Err()
}
