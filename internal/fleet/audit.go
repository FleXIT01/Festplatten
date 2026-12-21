package fleet

// Protokoll der Zentrale: wer hat wann was getan. Jede Zeile enthält die Prüfsumme der
// vorigen (Hash-Kette wie die Fallakte) – eine nachträglich geänderte, eingefügte oder
// entfernte Zeile fällt bei „fpt fleet protokoll --pruefen“ auf. Das Abschneiden der letzten
// Zeilen erkennt nur der Vergleich mit einem notierten Kontrollwert (oder den Webhook-Kopien).

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// AuditEntry ist eine Zeile in protokoll.jsonl.
type AuditEntry struct {
	N       int       `json:"nr"`
	Time    time.Time `json:"zeit"`
	Who     string    `json:"wer"`
	Action  string    `json:"aktion"`
	Object  string    `json:"objekt,omitempty"`
	Details string    `json:"details,omitempty"`
	IP      string    `json:"adresse,omitempty"`
	Prev    string    `json:"vorher"`
	Hash    string    `json:"pruefsumme"`
}

const auditFile = "protokoll.jsonl"

var auditMu sync.Mutex // auch über mehrere Server-Objekte im selben Prozess (Kommandozeile + Server)

func (e AuditEntry) compute() string {
	e.Hash = ""
	b, _ := json.Marshal(e)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// audit hängt einen Eintrag an. Fehler beim Schreiben werden gemeldet (Log), stoppen aber
// den Betrieb nicht.
func (s *Server) audit(who, action, object, details, ip string) {
	if err := AppendAudit(s.Dir, who, action, object, details, ip); err != nil {
		s.logf("Protokoll nicht geschrieben: %v", err)
	}
}

// AppendAudit hängt einen Protokolleintrag an (auch für die Kommandozeile).
func AppendAudit(dir, who, action, object, details, ip string) error {
	auditMu.Lock()
	defer auditMu.Unlock()
	p := filepath.Join(dir, auditFile)
	last, n := lastAudit(p)
	e := AuditEntry{N: n + 1, Time: time.Now().UTC().Truncate(time.Millisecond), Who: clip(who, 80), Action: action,
		Object: clip(object, 200), Details: clip(details, 500), IP: clip(ip, 64), Prev: last}
	e.Hash = e.compute()
	b, _ := json.Marshal(e)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// lastAudit liefert Prüfsumme und Nummer des letzten Eintrags.
func lastAudit(p string) (string, int) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	st, _ := f.Stat()
	// nur das Ende lesen
	const tail = 64 << 10
	off := int64(0)
	if st != nil && st.Size() > tail {
		off = st.Size() - tail
	}
	b := make([]byte, tail)
	n, _ := f.ReadAt(b, off)
	lines := strings.Split(strings.TrimRight(string(b[:n]), "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var e AuditEntry
		if json.Unmarshal([]byte(lines[i]), &e) == nil && e.Hash != "" {
			return e.Hash, e.N
		}
	}
	return "", 0
}

// AuditCheck ist das Ergebnis der Prüfung.
type AuditCheck struct {
	Entries  []AuditEntry
	Problems []string
	Last     string // Kontrollwert (Prüfsumme des letzten Eintrags)
}

// VerifyAudit liest das Protokoll und prüft die Kette.
func VerifyAudit(dir string) (*AuditCheck, error) {
	f, err := os.Open(filepath.Join(dir, auditFile))
	if err != nil {
		if os.IsNotExist(err) {
			return &AuditCheck{}, nil
		}
		return nil, err
	}
	defer f.Close()
	res := &AuditCheck{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	prev, line := "", 0
	for sc.Scan() {
		line++
		var e AuditEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("Zeile %d: nicht lesbar", line))
			prev = ""
			continue
		}
		if e.compute() != e.Hash {
			res.Problems = append(res.Problems, fmt.Sprintf("Zeile %d (Nr. %d): Inhalt verändert", line, e.N))
		}
		if e.Prev != prev {
			res.Problems = append(res.Problems, fmt.Sprintf("Zeile %d (Nr. %d): Kette unterbrochen – davor fehlt oder geändert", line, e.N))
		}
		if e.N != line {
			res.Problems = append(res.Problems, fmt.Sprintf("Zeile %d: Nummer %d erwartet %d – Einträge fehlen oder eingefügt", line, e.N, line))
		}
		prev = e.Hash
		res.Entries = append(res.Entries, e)
	}
	res.Last = prev
	return res, sc.Err()
}
