package backup

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/mem"
)

// CheckResult einer Prüfung.
type CheckResult struct {
	Snapshots int
	Chunks    int      // geprüfte bzw. vorhandene Blöcke
	Missing   []string // fehlende Blöcke (Name)
	Damaged   []string // beschädigte Blöcke (nur bei Vollprüfung)
	Affected  []string // betroffene Stände
}

// OK meldet, ob alles in Ordnung ist.
func (c *CheckResult) OK() bool { return len(c.Missing) == 0 && len(c.Damaged) == 0 }

// Check prüft, ob alle Stände lesbar sind und jeder benötigte Block vorhanden ist.
// full = jeden Block lesen, entschlüsseln, entpacken und gegen seine Prüfsumme prüfen.
func (r *Repo) Check(full bool, progress func(done, total int64), stop func() bool) (*CheckResult, error) {
	all, err := r.Snapshots()
	if err != nil {
		return nil, err
	}
	res := &CheckResult{Snapshots: len(all)}
	need := map[string][]string{} // Block → Stände
	for _, s := range all {
		for _, id := range s.Blocks {
			if len(id) == 64 {
				if l := need[id]; len(l) == 0 || l[len(l)-1] != s.Name {
					need[id] = append(l, s.Name)
				}
			} else if id != FreeID && id != ZeroID {
				res.Damaged = append(res.Damaged, id)
				res.Affected = append(res.Affected, s.Name)
			}
		}
	}
	ids := make([]string, 0, len(need))
	for id := range need {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	res.Chunks = len(ids)
	var (
		mu      sync.Mutex
		next    atomic.Int64
		pmu     sync.Mutex
		done    int64
		wg      sync.WaitGroup
		bad     = map[string]bool{}
		workers = runtime.NumCPU()
	)
	if workers > 8 {
		workers = 8
	}
	workers = mem.Fit(workers, 1, perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for stop == nil || !stop() {
				i := next.Add(1) - 1
				if i >= int64(len(ids)) {
					return
				}
				id := ids[i]
				var missing, damaged bool
				if full {
					if _, err := r.Get(id, r.Cfg.ChunkSize); err != nil {
						if _, serr := os.Stat(r.chunkPath(id)); os.IsNotExist(serr) {
							missing = true
						} else {
							damaged = true
						}
					}
				} else if _, err := os.Stat(r.chunkPath(id)); err != nil {
					missing = true
				}
				if missing || damaged {
					mu.Lock()
					if missing {
						res.Missing = append(res.Missing, id)
					} else {
						res.Damaged = append(res.Damaged, id)
					}
					bad[id] = true
					mu.Unlock()
				}
				if progress != nil { // nacheinander: Der Aufrufer muss sich nicht um gleichzeitige Meldungen kümmern
					pmu.Lock()
					done++
					progress(done, int64(len(ids)))
					pmu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if stop != nil && stop() {
		return nil, ErrStopped
	}
	seen := map[string]bool{}
	for id := range bad {
		for _, s := range need[id] {
			if !seen[s] {
				seen[s] = true
				res.Affected = append(res.Affected, s)
			}
		}
	}
	sort.Strings(res.Missing)
	sort.Strings(res.Damaged)
	sort.Strings(res.Affected)
	return res, nil
}

// Describe: kurze Beschreibung eines Stands.
func (s *Snapshot) Describe() string {
	t := s.When().Local().Format("02.01.2006 15:04")
	d := fmt.Sprintf("%s  %s", t, s.Source)
	if s.Note != "" {
		d += "  „" + s.Note + "“"
	}
	return d
}
