package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// wipePlanLines holt vor dem Bestätigen eines Löschauftrags Vorgehen und geschätzte Dauer (fpt wipe … --plan):
// Laufwerksart erkennen und Lesetempo kurz messen – es wird nichts geschrieben.
func (s *guiServer) wipePlanLines(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Args []string          `json:"args"`
		Env  map[string]string `json:"env"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || len(req.Args) < 2 || req.Args[0] != "wipe" {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	for _, a := range req.Args {
		if a == "--quick" { // Schnell-Löschen: nur Strukturen, keine Schätzung nötig
			writeJSONResp(w, map[string][]string{"lines": {}})
			return
		}
	}
	lang := req.Env["FPT_LANG"]
	if err := rightsAllow(s.rights, req.Args); err != nil {
		http.Error(w, ui.TEFor(lang, err.Error()), http.StatusForbidden)
		return
	}
	extra, err := jobEnvVars(req.Env)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, append(append([]string{"--no-color", "--yes"}, req.Args...), "--plan")...)
	cmd.Env = append(append(os.Environ(), "FPT_NO_ELEVATE=1"), extra...)
	cmd.Env = append(cmd.Env, "FPT_RIGHTS="+s.rights)
	hideWindow(cmd)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		http.Error(w, lastLine(string(out)), 422)
		return
	}
	writeJSONResp(w, map[string][]string{"lines": planLines(string(out))})
}

// planLines wählt aus der Vorschau die Zeilen zu Laufwerksart, Vorgehen und Dauer (beide Sprachen).
func planLines(out string) []string {
	keep := []string{"Laufwerksart:", "Vorgehen:", "falls nicht möglich:", "Geschätzte Dauer:", "Geschätzte Gesamtdauer:",
		"Drive type:", "Procedure:", "if not possible:", "Estimated duration:", "Estimated total duration:"}
	lines := []string{}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "»"))
		for _, k := range keep {
			if strings.HasPrefix(l, k) {
				lines = append(lines, l)
				break
			}
		}
	}
	return lines
}

func writeJSONResp(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
