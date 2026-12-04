// Package rescue rettet Daten von beschädigten Laufwerken (Imaging mit
// Fehlerumgehung, mehrphasig) mit GNU-ddrescue-kompatibler Mapdatei.
package rescue

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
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

// ValidateLayout prüft, dass die Karte den gesamten Bytebereich genau einmal abdeckt.
func (m *Map) ValidateLayout() error {
	var pos int64
	for _, r := range m.Regions {
		if r.Pos != pos || r.Size <= 0 || r.Size > m.Size-pos || !strings.ContainsRune("+?-*/", rune(r.Status)) {
			return fmt.Errorf("Mapdatei enthält ungültige Bereiche")
		}
		pos += r.Size
	}
	if m.Size <= 0 || pos != m.Size {
		return fmt.Errorf("Mapdatei enthält ungültige Bereiche")
	}
	return nil
}

// Map ist die Bereichskarte eines Rettungsvorgangs.
type Map struct {
	Regions    []Region
	CurrentPos int64
	CurStatus  byte
	CurPass    int
	Size       int64
	Binding    string // Zuordnung zu Quelle und Ziel (Kommentarzeile, ddrescue ignoriert sie)
	// Witnesses sind Zeugenstellen: Sektoren mit echtem Inhalt (nicht nur Nullbytes), die fpt ins Ziel
	// geschrieben hat, mit Prüfsumme. Beim Fortsetzen wird nur das Ziel an diesen Stellen gelesen – so
	// fällt ein gekürztes, genulltes oder ausgetauschtes Ziel auch bei überwiegend leeren Daten auf,
	// ohne die (womöglich sterbende) Quelle zusätzlich zu belasten. Kommentarzeile, ddrescue ignoriert sie.
	Witnesses []Witness
	wmask     uint64 // belegte Zeugen-Abschnitte
}

// Witness ist eine Zeugenstelle im Ziel.
type Witness struct {
	Pos int64
	Len int
	Sum string // SHA-256 (gekürzt) des geschriebenen Inhalts
}

const (
	bindingPrefix = "# fpt-zuordnung: "
	witnessPrefix = "# fpt-zeugen: "
	witnessSlots  = 32 // je ein Zeuge in 32 gleich großen Abschnitten des Laufwerks
)

func witnessSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

func (m *Map) witnessSlot(p int64) int {
	if m.Size <= 0 {
		return 0
	}
	s := int(p * witnessSlots / m.Size)
	if s >= witnessSlots {
		s = witnessSlots - 1
	}
	return s
}

// NoteWitness merkt sich aus gerade dauerhaft geschriebenen Daten je Abschnitt den ersten Sektor mit
// echtem Inhalt. Kostet fast nichts: Ist ein Abschnitt belegt, wird er übersprungen.
func (m *Map) NoteWitness(pos int64, data []byte, ss int) {
	if m.Size <= 0 || ss <= 0 || len(m.Witnesses) >= witnessSlots {
		return
	}
	for off := 0; off+ss <= len(data); {
		p := pos + int64(off)
		slot := m.witnessSlot(p)
		if m.wmask&(1<<uint(slot)) != 0 {
			if slot+1 >= witnessSlots {
				return
			}
			next := (int64(slot+1)*m.Size + witnessSlots - 1) / witnessSlots // erster Byte des nächsten Abschnitts
			skip := (next - pos + int64(ss) - 1) / int64(ss) * int64(ss)
			if skip <= int64(off) {
				skip = int64(off + ss)
			}
			if skip >= int64(len(data)) {
				return
			}
			off = int(skip)
			continue
		}
		if sec := data[off : off+ss]; !allZero(sec) {
			m.Witnesses = append(m.Witnesses, Witness{Pos: p, Len: ss, Sum: witnessSum(sec)})
			m.wmask |= 1 << uint(slot)
		}
		off += ss
	}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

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
	if len(m.Witnesses) > 0 {
		b.WriteString(witnessPrefix)
		for i, w := range m.Witnesses {
			if i > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "0x%X:%d:%s", w.Pos, w.Len, w.Sum)
		}
		b.WriteString("\n")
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
		if strings.HasPrefix(line+" ", witnessPrefix) {
			m.parseWitnesses(strings.TrimPrefix(line, strings.TrimSpace(witnessPrefix)))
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

// parseWitnesses liest die Zeugenzeile; unlesbare Einträge werden übergangen (die Map bleibt nutzbar).
func (m *Map) parseWitnesses(line string) {
	for _, f := range strings.Fields(line) {
		parts := strings.Split(f, ":")
		if len(parts) != 3 || len(m.Witnesses) >= witnessSlots {
			continue
		}
		p, e1 := strconv.ParseInt(parts[0], 0, 64)
		n, e2 := strconv.Atoi(parts[1])
		if e1 != nil || e2 != nil || p < 0 || n <= 0 || n > 1<<16 || len(parts[2]) != 24 {
			continue
		}
		m.Witnesses = append(m.Witnesses, Witness{Pos: p, Len: n, Sum: parts[2]})
		m.wmask |= 1 << uint(m.witnessSlot(p))
	}
}
