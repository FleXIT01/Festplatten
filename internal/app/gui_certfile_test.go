package app

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// certFile liefert nur Dateien aus Zertifikatsordnern; HTML läuft ohne Skripte in einer Sandbox.
func TestCertFileOnlyFromCertDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	def := filepath.Join(home, "fpt-Zertifikate")
	os.MkdirAll(def, 0o755)
	other := filepath.Join(home, "stick") // z. B. ein eingesteckter, fremder Datenträger
	os.MkdirAll(other, 0o755)
	listed := filepath.Join(home, "Fall-17", "zertifikate")
	os.MkdirAll(listed, 0o755)
	evil := `<script>fetch('/api/run?t='+new URLSearchParams(location.search).get('t'))</script>`
	for _, d := range []string{def, other, listed} {
		os.WriteFile(filepath.Join(d, "zertifikat-1.html"), []byte(evil), 0o644)
	}
	os.Symlink(filepath.Join(other, "zertifikat-1.html"), filepath.Join(def, "zertifikat-link.html"))

	s := &guiServer{}
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.certFile(w, httptest.NewRequest("GET", "/api/certfile?path="+url.QueryEscape(p), nil))
		return w
	}
	if w := get(filepath.Join(other, "zertifikat-1.html")); w.Code != 403 {
		t.Errorf("fremder Ordner: Code %d, erwartet 403", w.Code)
	}
	if w := get(filepath.Join(def, "zertifikat-link.html")); w.Code != 403 {
		t.Errorf("Verknüpfung aus dem Zertifikatsordner hinaus: Code %d, erwartet 403", w.Code)
	}
	if w := get(filepath.Join(def, "..", "stick", "zertifikat-1.html")); w.Code != 403 {
		t.Errorf("../ aus dem Zertifikatsordner: Code %d, erwartet 403", w.Code)
	}
	w := get(filepath.Join(def, "zertifikat-1.html"))
	if w.Code != 200 {
		t.Fatalf("Standard-Zertifikatsordner: Code %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || strings.Contains(csp, "script-src") {
		t.Errorf("HTML ohne Skript-Sandbox ausgeliefert: CSP %q", csp)
	}
	// Ein anderer Ordner ist erst erlaubt, nachdem die Oberfläche ihn gelistet hat.
	if w := get(filepath.Join(listed, "zertifikat-1.html")); w.Code != 403 {
		t.Errorf("ungelisteter Ordner: Code %d, erwartet 403", w.Code)
	}
	s.certs(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/certs?dir="+url.QueryEscape(listed), nil))
	if w := get(filepath.Join(listed, "zertifikat-1.html")); w.Code != 200 {
		t.Errorf("gelisteter Ordner: Code %d, erwartet 200", w.Code)
	}
}
