package app

import (
	"context"
	"encoding/json"
	"github.com/flexit01/festplatten/internal/resize"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// partPlan liefert dem Partitionseditor die Aufteilung eines Laufwerks und – mit Wünschen – den
// Umbauplan als JSON (fpt part layout GERÄT bzw. fpt part umbau GERÄT NR:… --json --dry-run).
// Es wird nichts geschrieben: --dry-run und --json sind fest gesetzt, nur „layout“ und „umbau“
// sind erlaubt, und die Wünsche müssen die Form NR:start=…,size=… haben.
func (s *guiServer) partPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dev   string            `json:"dev"`
		Wants []string          `json:"wants"`
		Env   map[string]string `json:"env"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.Dev == "" || strings.HasPrefix(req.Dev, "-") || len(req.Wants) > 128 {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	args := []string{"part", "layout", req.Dev}
	if len(req.Wants) > 0 {
		args = []string{"part", "umbau", req.Dev}
		for _, wnt := range req.Wants {
			if !validWant(wnt) {
				http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
				return
			}
			args = append(args, wnt)
		}
		args = append(args, "--json", "--dry-run")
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
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, append([]string{"--no-color", "--yes"}, args...)...)
	cmd.Env = append(append(os.Environ(), "FPT_NO_ELEVATE=1", "FPT_RIGHTS="+s.rights), extra...)
	hideWindow(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var v interface{}
	if runErr != nil || json.Unmarshal(out, &v) != nil {
		msg := lastLine(stderr.String())
		if msg == "" {
			msg = lastLine(string(out))
		}
		http.Error(w, msg, 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// validWant: NR:schlüssel=wert[,schlüssel=wert] mit start/size und Werten aus Ziffern, Einheiten oder „max“.
func validWant(s string) bool {
	nr, rest, ok := strings.Cut(s, ":")
	if !ok || nr == "" || len(s) > 80 {
		return false
	}
	for _, c := range nr {
		if c < '0' || c > '9' {
			return false
		}
	}
	for _, kv := range strings.Split(rest, ",") {
		k, val, ok := strings.Cut(kv, "=")
		if !ok || (k != "start" && k != "size") || val == "" {
			return false
		}
		for _, c := range val {
			if !(c >= '0' && c <= '9' || strings.ContainsRune("kKmMgGtTiBsSaxX.", c)) {
				return false
			}
		}
	}
	return true
}

// umbauOpen nennt das Laufwerk eines unterbrochenen Umbaus. Nach einem Stromausfall ist der Auftrag selbst nicht
// mehr zu sehen; nur das Journal weiß noch davon.
func (s *guiServer) umbauOpen(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{}
	if p, err := umbauJournalDefault(); err == nil && !runningLive() {
		if st, err := resize.ReadJournal(p); err == nil && !st.Finished {
			out["dev"] = st.Plan.Device
		}
	}
	writeJSON(w, out)
}
