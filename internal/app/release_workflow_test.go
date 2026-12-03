package app

import (
	"os"
	"strings"
	"testing"
)

// Beide Release-Workflows (GitHub und Forgejo) müssen eine Testfreigabe haben: Der Job „pruefen“ läuft
// die Tests, und jeder andere Job hängt (direkt oder über einen anderen Job) von ihm ab – sonst könnte ein
// Tag ein ungetestetes Programm veröffentlichen.
func TestReleaseWorkflowsHaveTestGate(t *testing.T) {
	for _, p := range []string{"../../.github/workflows/release.yml", "../../.forgejo/workflows/release.yml"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		needs := map[string][]string{}
		var order []string
		inJobs, cur := false, ""
		for _, l := range strings.Split(string(b), "\n") {
			switch {
			case l == "jobs:":
				inJobs = true
			case inJobs && strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "   ") && strings.HasSuffix(l, ":"):
				cur = strings.TrimSuffix(strings.TrimSpace(l), ":")
				order = append(order, cur)
				needs[cur] = nil
			case inJobs && cur != "" && strings.HasPrefix(l, "    needs:"):
				v := strings.Trim(strings.TrimSpace(strings.TrimPrefix(l, "    needs:")), "[]")
				for _, n := range strings.Split(v, ",") {
					needs[cur] = append(needs[cur], strings.TrimSpace(n))
				}
			}
		}
		if _, ok := needs["pruefen"]; !ok || !strings.Contains(string(b), "go test -count=1 ./...") {
			t.Errorf("%s: Job „pruefen“ mit go test fehlt", p)
			continue
		}
		var gated func(j string, depth int) bool
		gated = func(j string, depth int) bool {
			if j == "pruefen" {
				return true
			}
			for _, n := range needs[j] {
				if depth < 10 && gated(n, depth+1) {
					return true
				}
			}
			return false
		}
		for _, j := range order {
			if !gated(j, 0) {
				t.Errorf("%s: Job „%s“ läuft ohne Testfreigabe (needs: pruefen fehlt)", p, j)
			}
		}
	}
}
