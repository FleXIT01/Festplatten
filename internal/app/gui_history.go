package app

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Dauerhafter Auftragsverlauf der Oberfläche: abgeschlossene Aufträge (Titel, Befehl, Zeiten,
// Ergebnis, letzte Ausgabezeilen) bleiben über Neustarts erhalten. Geheimnisse stehen nie darin –
// Kennwörter werden nur über Umgebungsvariablen übergeben, nicht in der Befehlszeile.

const historyMax = 200 // Aufträge im Verlauf
const historyLines = 200

type historyEntry struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Args    []string          `json:"args"`
	Started time.Time         `json:"started"`
	Ended   time.Time         `json:"ended"`
	Code    int               `json:"code"`
	Meta    map[string]string `json:"meta,omitempty"`
	Lines   []string          `json:"lines"`
	Rescue  *rescueJobReport  `json:"rescue,omitempty"`
}

// historyPath liefert die Verlaufsdatei (FPT_HISTORY überschreibt, leer = aus).
func historyPath() string {
	if p, ok := os.LookupEnv("FPT_HISTORY"); ok {
		return p
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "fpt", "auftragsverlauf.jsonl")
}

func loadHistory() []historyEntry {
	p := historyPath()
	if p == "" {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []historyEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var e historyEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.ID != "" {
			out = append(out, e)
		}
	}
	if len(out) > historyMax {
		out = out[len(out)-historyMax:]
	}
	return out
}

func saveHistory(list []historyEntry) bool {
	p := historyPath()
	if p == "" {
		return false
	}
	if len(list) > historyMax {
		list = list[len(list)-historyMax:]
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	tmp := p + ".neu"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	enc := json.NewEncoder(f)
	for _, e := range list {
		if err := enc.Encode(e); err != nil {
			f.Close()
			_ = os.Remove(tmp)
			return false
		}
	}
	if f.Close() == nil {
		return os.Rename(tmp, p) == nil
	}
	return false
}

// remember nimmt einen abgeschlossenen Auftrag in den Verlauf auf (j ist gesperrt).
func (s *guiServer) remember(j *job) {
	lines := j.lines
	if len(lines) > historyLines {
		lines = lines[len(lines)-historyLines:]
	}
	e := historyEntry{ID: j.ID, Title: j.Title, Args: j.Args, Started: j.Started, Ended: j.Ended, Code: j.Code, Meta: j.Meta, Lines: append([]string(nil), lines...), Rescue: j.rescue}
	historyMu.Lock()
	defer historyMu.Unlock()
	list := append(loadHistory(), e)
	if saveHistory(list) && len(list) > historyMax {
		for _, old := range list[:len(list)-historyMax] {
			if old.Rescue != nil && old.Rescue.HasMap {
				_ = os.Remove(s.rescueSnapshotPath(old.ID))
			}
		}
	}
}

// restoreHistory lädt frühere Aufträge als abgeschlossene Einträge in die Liste.
func (s *guiServer) restoreHistory() {
	for _, e := range loadHistory() {
		if _, ok := s.jobs[e.ID]; ok {
			continue
		}
		meta := e.Meta
		if meta == nil {
			meta = map[string]string{}
		}
		meta["verlauf"] = "1"
		j := &job{ID: e.ID, Title: e.Title, Args: e.Args, Started: e.Started, Ended: e.Ended, Done: true, Code: e.Code, Meta: meta, lines: e.Lines, rescue: e.Rescue}
		if len(e.Args) > 0 {
			if c := find(e.Args[0]); c != nil && c.name == "rescue" {
				j.Kind = c.name
				pos, _, _ := guiRescueArgs(c, e.Args)
				if e.Rescue != nil && len(pos) > 0 && isRescueNetworkSource(pos[0]) {
					e.Rescue.Source = rescueSourcePath(pos[0])
				}
			}
		}
		s.jobs[e.ID] = j
		s.order = append(s.order, e.ID)
	}
}

// forgetHistory entfernt einen Auftrag auch aus dem Verlauf.
func forgetHistory(id string) {
	historyMu.Lock()
	defer historyMu.Unlock()
	var keep []historyEntry
	for _, e := range loadHistory() {
		if e.ID != id {
			keep = append(keep, e)
		}
	}
	saveHistory(keep)
}
