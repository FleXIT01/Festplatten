package backup

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// Snapshot (Stand) beschreibt eine vollständige Sicherung.
type Snapshot struct {
	Name       string   `json:"-"` // Dateiname ohne Endung, z. B. 20261220-143000-ab12cd
	Version    int      `json:"version"`
	Time       string   `json:"time"` // RFC 3339, UTC
	Host       string   `json:"host,omitempty"`
	Source     string   `json:"source"`
	SourceInfo string   `json:"source_info,omitempty"` // Modell/Seriennummer
	Note       string   `json:"note,omitempty"`
	Size       int64    `json:"size"`
	SectorSize int      `json:"sector_size"`
	ChunkSize  int      `json:"chunk_size"`
	UsedOnly   bool     `json:"used_only,omitempty"`
	Stats      Stats    `json:"stats"`
	Blocks     []string `json:"blocks"`
}

// Stats eines Laufs.
type Stats struct {
	ReadBytes   int64   `json:"read"`         // gelesen
	SkipBytes   int64   `json:"skipped"`      // als frei übersprungen
	ZeroBytes   int64   `json:"zero"`         // Nullblöcke (nicht gespeichert)
	NewChunks   int     `json:"new_chunks"`   // neu gespeicherte Blöcke
	NewBytes    int64   `json:"new_bytes"`    // davon gespeicherte Größe (komprimiert)
	ReusedBytes int64   `json:"reused_bytes"` // schon vorhandene Blöcke
	Seconds     float64 `json:"seconds"`
}

// sortSnaps: älteste zuerst (nach Zeit, bei Gleichstand nach Name).
func sortSnaps(l []*Snapshot) {
	sort.SliceStable(l, func(i, j int) bool {
		ti, tj := l[i].When(), l[j].When()
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return l[i].Name < l[j].Name
	})
}

// When liefert die Zeit des Stands.
func (s *Snapshot) When() time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s.Time)
	return t
}

func nowUTC() string { return time.Now().UTC().Format(time.RFC3339Nano) }

const snapExt = ".stand"

func (r *Repo) snapDir() string { return filepath.Join(r.Dir, "staende") }

// SaveSnapshot schreibt einen Stand (zuletzt – erst dann gilt die Sicherung).
func (r *Repo) SaveSnapshot(s *Snapshot) error {
	if s.Name == "" {
		t := s.When()
		if t.IsZero() {
			t = time.Now().UTC()
		}
		s.Name = t.Format("20060102-150405") + "-" + randHex(3)
	}
	s.Version = 1
	js, err := json.Marshal(s)
	if err != nil {
		return err
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(js)
	w.Close()
	b := z.Bytes()
	if r.aead != nil {
		if b, err = r.seal(b, []byte("stand:"+s.Name)); err != nil {
			return err
		}
	}
	return atomicfile.Write(filepath.Join(r.snapDir(), s.Name+snapExt), b, 0o644)
}

// Snapshots liest alle Stände, älteste zuerst.
func (r *Repo) Snapshots() ([]*Snapshot, error) {
	es, err := os.ReadDir(r.snapDir())
	if err != nil {
		return nil, err
	}
	var out []*Snapshot
	for _, e := range es {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, snapExt) {
			continue
		}
		s, err := r.LoadSnapshot(strings.TrimSuffix(n, snapExt))
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	sortSnaps(out)
	return out, nil
}

// LoadSnapshot liest einen Stand.
func (r *Repo) LoadSnapshot(name string) (*Snapshot, error) {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return nil, fmt.Errorf("ungültiger Stand %q", name)
	}
	b, err := os.ReadFile(filepath.Join(r.snapDir(), name+snapExt))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("Stand %q nicht gefunden (Liste: fpt backup list ORDNER)", name)
		}
		return nil, err
	}
	if r.aead != nil {
		if b, err = r.open(b, []byte("stand:"+name)); err != nil {
			return nil, fmt.Errorf("Stand %s beschädigt oder falsches Kennwort", name)
		}
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("Stand %s beschädigt: %v", name, err)
	}
	js, err := io.ReadAll(io.LimitReader(zr, 1<<30))
	if err != nil {
		return nil, fmt.Errorf("Stand %s beschädigt: %v", name, err)
	}
	s := &Snapshot{}
	if err := json.Unmarshal(js, s); err != nil {
		return nil, fmt.Errorf("Stand %s beschädigt: %v", name, err)
	}
	s.Name = name
	if s.ChunkSize <= 0 || s.Size < 0 || int64(len(s.Blocks)) != (s.Size+int64(s.ChunkSize)-1)/int64(s.ChunkSize) {
		return nil, fmt.Errorf("Stand %s beschädigt: Blockliste passt nicht zur Größe", name)
	}
	if s.SectorSize <= 0 || s.SectorSize > 65536 {
		s.SectorSize = 512
	}
	return s, nil
}

// Find sucht einen Stand: leer oder „neuester“ = letzter, sonst Name oder eindeutiger Anfang,
// oder eine Nummer (1 = ältester, -1 = neuester).
func (r *Repo) Find(sel string) (*Snapshot, error) {
	all, err := r.Snapshots()
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("im Sicherungsordner gibt es noch keinen Stand")
	}
	switch sel {
	case "", "neuester", "latest", "last":
		return all[len(all)-1], nil
	}
	var n int
	if _, err := fmt.Sscanf(sel, "%d", &n); err == nil && fmt.Sprint(n) == sel {
		if n < 0 {
			n = len(all) + 1 + n
		}
		if n >= 1 && n <= len(all) {
			return all[n-1], nil
		}
		return nil, fmt.Errorf("Stand %s gibt es nicht (1 bis %d)", sel, len(all))
	}
	var hit *Snapshot
	for _, s := range all {
		if s.Name == sel {
			return s, nil
		}
		if strings.HasPrefix(s.Name, sel) {
			if hit != nil {
				return nil, fmt.Errorf("Stand %q ist nicht eindeutig", sel)
			}
			hit = s
		}
	}
	if hit == nil {
		return nil, fmt.Errorf("Stand %q nicht gefunden (Liste: fpt backup list ORDNER)", sel)
	}
	return hit, nil
}

// DeleteSnapshot entfernt einen Stand (Blöcke räumt GC auf).
func (r *Repo) DeleteSnapshot(name string) error {
	if _, err := r.LoadSnapshot(name); err != nil {
		return err
	}
	return os.Remove(filepath.Join(r.snapDir(), name+snapExt))
}

// Retention: wie viele Stände behalten bleiben (0 = Regel aus). Ohne jede Regel bleibt alles.
type Retention struct {
	Last, Daily, Weekly, Monthly, Yearly int
}

// Empty meldet, ob keine Regel gesetzt ist.
func (k Retention) Empty() bool {
	return k.Last == 0 && k.Daily == 0 && k.Weekly == 0 && k.Monthly == 0 && k.Yearly == 0
}

// Apply entscheidet je Quelle, welche Stände bleiben (Muster wie restic/borg: je Zeitraum der jüngste).
func (k Retention) Apply(all []*Snapshot) (keep, drop []*Snapshot) {
	if k.Empty() {
		return all, nil
	}
	bySrc := map[string][]*Snapshot{}
	var order []string
	for _, s := range all {
		if _, ok := bySrc[s.Source]; !ok {
			order = append(order, s.Source)
		}
		bySrc[s.Source] = append(bySrc[s.Source], s)
	}
	for _, src := range order {
		list := bySrc[src]
		sortSnaps(list)
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 { // neueste zuerst
			list[i], list[j] = list[j], list[i]
		}
		kept := map[*Snapshot]bool{}
		for i := 0; i < k.Last && i < len(list); i++ {
			kept[list[i]] = true
		}
		bucket := func(n int, key func(time.Time) string) {
			seen := map[string]bool{}
			for _, s := range list {
				if len(seen) >= n {
					break
				}
				b := key(s.When().Local())
				if !seen[b] {
					seen[b] = true
					kept[s] = true
				}
			}
		}
		bucket(k.Daily, func(t time.Time) string { return t.Format("2006-01-02") })
		bucket(k.Weekly, func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprintf("%d-%02d", y, w) })
		bucket(k.Monthly, func(t time.Time) string { return t.Format("2006-01") })
		bucket(k.Yearly, func(t time.Time) string { return t.Format("2006") })
		for i := len(list) - 1; i >= 0; i-- {
			if kept[list[i]] {
				keep = append(keep, list[i])
			} else {
				drop = append(drop, list[i])
			}
		}
	}
	return keep, drop
}

// GC löscht Blöcke, die kein Stand mehr braucht. Liefert Anzahl und Bytes.
func (r *Repo) GC(dry bool) (int, int64, error) {
	all, err := r.Snapshots()
	if err != nil {
		return 0, 0, err
	}
	used := map[string]bool{}
	for _, s := range all {
		for _, id := range s.Blocks {
			if len(id) == 64 {
				used[id] = true
			}
		}
	}
	n, bytes := 0, int64(0)
	err = r.walkChunks(func(id, p string) error {
		if used[id] {
			return nil
		}
		if fi, err := os.Stat(p); err == nil {
			bytes += fi.Size()
		}
		n++
		if !dry {
			if err := os.Remove(p); err != nil {
				return err
			}
			r.known.Delete(id)
		}
		return nil
	})
	if !dry {
		r.cleanTemp()
	}
	return n, bytes, err
}

// RepoUsage: Anzahl und Gesamtgröße der Blöcke im Ordner.
func (r *Repo) RepoUsage() (int, int64) {
	n, b := 0, int64(0)
	r.walkChunks(func(id, p string) error {
		if fi, err := os.Stat(p); err == nil {
			b += fi.Size()
		}
		n++
		return nil
	})
	return n, b
}
