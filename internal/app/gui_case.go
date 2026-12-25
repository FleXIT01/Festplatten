package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
)

// Aktive Fallakte der Oberfläche. Sie wird in fpt gespeichert, nicht nur im Browser: die
// Oberfläche läuft bei jedem Start auf einem neuen (zufälligen) Port, und der Browser-Speicher
// gilt je Port – ohne diese Datei wäre die aktive Fallakte nach jedem Neustart verschwunden.

// casePath liefert die Datei mit dem Ordner der aktiven Fallakte (leer = nicht speicherbar).
func casePath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "fpt", "aktive-fallakte.txt")
}

// isCaseDir: Ordner enthält eine Fallakte (fall.json).
func isCaseDir(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "fall.json"))
	return err == nil && st.Mode().IsRegular()
}

func loadActiveCase() string {
	p := casePath()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	dir := strings.TrimSpace(string(b))
	if dir == "" || !isCaseDir(dir) { // gelöscht, verschoben oder Datenträger nicht angesteckt
		return ""
	}
	return dir
}

func saveActiveCase(dir string) error {
	p := casePath()
	if p == "" {
		return nil
	}
	if dir == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(p, []byte(dir+"\n"), 0o600)
}

// caseH: GET liefert die aktive Fallakte (mit ?check=ORDNER: ob dort eine Fallakte liegt), POST {"dir": "..."} setzt sie (leer = schließen).
func (s *guiServer) caseH(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Dir string `json:"dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		dir := strings.TrimSpace(req.Dir)
		if dir != "" {
			dir = filepath.Clean(dir)
		}
		if err := saveActiveCase(dir); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]string{"dir": dir})
		return
	}
	if q, ok := r.URL.Query()["check"]; ok { // Ist dieser Ordner eine Fallakte?
		writeJSON(w, map[string]bool{"ok": len(q) > 0 && q[0] != "" && isCaseDir(q[0])})
		return
	}
	writeJSON(w, map[string]string{"dir": loadActiveCase()})
}
