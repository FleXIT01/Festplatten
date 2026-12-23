package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExternAllowed(t *testing.T) {
	for u, want := range map[string]bool{
		"https://github.com/FleXIT01/Festplatten/issues/new?body=x": true,
		"https://github.com/FleXIT01/Festplatten/releases/latest":   true,
		"http://github.com/FleXIT01/Festplatten/issues":             false,
		"https://github.com/FleXIT01/Festplatten/../../boese":       false,
		"https://github.com/FleXIT01/Festplatten/%2e%2e/x":          false,
		"https://github.com.boese.at/FleXIT01/Festplatten/":         false,
		"https://x@github.com/FleXIT01/Festplatten/issues":          false,
		"file:///etc/passwd": false, "javascript:alert(1)": false, "": false,
	} {
		if externAllowed(u) != want {
			t.Errorf("externAllowed(%q) = %v", u, !want)
		}
	}
}

// Der Standardbrowser bekommt nur die kurze Adresse, nie den Zugangsschlüssel; sie leitet zum Bericht weiter.
func TestExternOpen(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 && os.Getenv("SUDO_UID") != "" {
		t.Skip("ersetzt xdg-open, nur unter Linux")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "aufruf")
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nprintf %s \"$1\" > '"+out+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := &guiServer{token: "geheim", host: "127.0.0.1:9"}
	call := func(body string) int {
		w := httptest.NewRecorder()
		s.externOpen(w, httptest.NewRequest("POST", "/api/extern", strings.NewReader(body)))
		return w.Code
	}
	target := hwRepo + "/issues/new?body=" + strings.Repeat("a", 5000)
	if c := call(`{"url":"` + target + `"}`); c != 200 {
		t.Fatalf("Code %d", c)
	}
	b, _ := os.ReadFile(out)
	short := string(b)
	if !strings.HasPrefix(short, "http://127.0.0.1:9/go/") || len(short) > 100 || strings.Contains(short, "geheim") {
		t.Fatalf("falsche Adresse: %q", short)
	}
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.externGo(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	p := strings.TrimPrefix(short, "http://127.0.0.1:9")
	if w := get(p); w.Code != 302 || w.Header().Get("Location") != target {
		t.Fatalf("Weiterleitung: %d %.80s", w.Code, w.Header().Get("Location"))
	}
	if w := get("/go/falsch"); w.Code != 404 {
		t.Fatalf("unbekannte Kennung: %d", w.Code)
	}
	for k, l := range s.extern {
		l.at = time.Now().Add(-2 * externTTL)
		s.extern[k] = l
	}
	if w := get(p); w.Code != 404 {
		t.Fatalf("abgelaufen: %d", w.Code)
	}
	if c := call(`{"url":"https://example.com/"}`); c != 403 {
		t.Fatalf("fremde Adresse: %d", c)
	}
	s.allowed = map[string]bool{"x": true}
	if c := call(`{"url":"` + target + `"}`); c != 403 {
		t.Fatalf("Fernbedienung: %d", c)
	}
	s.allowed = nil
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c := call(`{"url":"` + target + `"}`); c != 500 { // Oberfläche öffnet den Link dann selbst
		t.Fatalf("ohne Browser: %d", c)
	}
}
