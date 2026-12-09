package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Die aktive Fallakte überlebt einen Neustart der Oberfläche (eigene Datei in fpt statt nur
// Browser-Speicher, der je Port gilt); verschwundene Fallakten gelten nicht mehr als aktiv.
func TestGUIActiveCase(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	t.Setenv("AppData", cfg)
	caseDir := filepath.Join(t.TempDir(), "Fall-1")
	if err := os.MkdirAll(caseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fall.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := func(s *guiServer, method, target, body string) map[string]interface{} {
		t.Helper()
		w := httptest.NewRecorder()
		s.caseH(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, target, w.Code, w.Body.String())
		}
		var m map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	b, _ := json.Marshal(map[string]string{"dir": caseDir})
	call(&guiServer{}, "POST", "/api/case", string(b))
	if got := call(&guiServer{}, "GET", "/api/case", "")["dir"]; got != caseDir { // neue Oberfläche, gleicher Stand
		t.Fatalf("aktive Fallakte nach Neustart = %v, erwartet %s", got, caseDir)
	}
	for dir, want := range map[string]bool{caseDir: true, filepath.Dir(caseDir): false, "": false} {
		if got := call(&guiServer{}, "GET", "/api/case?check="+url.QueryEscape(dir), "")["ok"]; got != want {
			t.Errorf("check %q = %v, erwartet %v", dir, got, want)
		}
	}
	if err := os.Remove(filepath.Join(caseDir, "fall.json")); err != nil {
		t.Fatal(err)
	}
	if got := call(&guiServer{}, "GET", "/api/case", "")["dir"]; got != "" {
		t.Fatalf("verschwundene Fallakte noch aktiv: %v", got)
	}
	call(&guiServer{}, "POST", "/api/case", `{"dir":""}`)
	if _, err := os.Stat(casePath()); !os.IsNotExist(err) {
		t.Fatalf("Schließen hat die Datei nicht entfernt: %v", err)
	}
}

// Sprache und Hell/Dunkel überleben einen Neustart und kommen gleich mit der Seite.
func TestGUIPrefs(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	t.Setenv("AppData", cfg)
	s := &guiServer{token: "tok"}
	w := httptest.NewRecorder()
	s.prefsH(w, httptest.NewRequest("POST", "/api/prefs", strings.NewReader(`{"lang":"en"}`)))
	w = httptest.NewRecorder()
	s.prefsH(w, httptest.NewRequest("POST", "/api/prefs", strings.NewReader(`{"theme":"dark","lang":"<script>"}`)))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	s2 := &guiServer{token: "tok"} // neue Oberfläche
	w = httptest.NewRecorder()
	s2.index(w, httptest.NewRequest("GET", "/?t=tok", nil))
	page := w.Body.String()
	if !strings.Contains(page, `window.FPT_PREFS={"lang":"en","theme":"dark"};`) {
		t.Fatalf("Einstellungen nicht in der Seite:\n%s", page[:400])
	}
	if strings.Contains(page, "{{PREFS}}") || strings.Contains(page, "<script>\"") {
		t.Fatal("Platzhalter oder ungültiger Wert in der Seite")
	}
}
