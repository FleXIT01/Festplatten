package testutil

import (
	"crypto/sha256"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Halbe findet Dateien, die schon unter ihrem endgültigen Namen liegen, bevor sie fertig sind – nach einem
// Stromausfall oder erzwungenen Abbruch sähen sie wie fertige aus. Look wird während des Schreibens aufgerufen
// (z. B. aus dem Lesen der Quelle), Check danach.
type Halbe struct {
	Dir  string
	mu   sync.Mutex
	seen map[string]map[[32]byte]bool
}

// Vorlaeufig: trägt der Name sichtbar, dass die Datei noch nicht fertig ist?
func Vorlaeufig(name string) bool {
	return strings.HasSuffix(name, ".fpt-neu") || strings.HasPrefix(name, "fpt-unfertig-") || name == "fpt-NICHT-FERTIG.txt"
}

func (h *Halbe) files(f func(path string, sum [32]byte)) {
	_ = filepath.WalkDir(h.Dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && !Vorlaeufig(d.Name()) {
			if b, err := os.ReadFile(p); err == nil {
				f(p, sha256.Sum256(b))
			}
		}
		return nil
	})
}

// Look merkt sich, was gerade unter einem endgültigen Namen zu sehen ist.
func (h *Halbe) Look() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seen == nil {
		h.seen = map[string]map[[32]byte]bool{}
	}
	h.files(func(p string, sum [32]byte) {
		if h.seen[p] == nil {
			h.seen[p] = map[[32]byte]bool{}
		}
		h.seen[p][sum] = true
	})
}

// Check meldet jede Datei, die zwischendurch anders aussah als am Ende oder die wieder verschwunden ist.
func (h *Halbe) Check(t interface {
	Errorf(string, ...interface{})
	Helper()
}) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	final := map[string][32]byte{}
	h.files(func(p string, sum [32]byte) { final[p] = sum })
	for p, sums := range h.seen {
		end, ok := final[p]
		if !ok || len(sums) != 1 || !sums[end] {
			rel, _ := filepath.Rel(h.Dir, p)
			t.Errorf("%s war halb fertig unter dem endgültigen Namen zu sehen", rel)
		}
	}
}
