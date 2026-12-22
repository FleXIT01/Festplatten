package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// Zertifikat-PDF in der lokalen Oberfläche: fpt legt es selbst im Download-Ordner ab (kein
// Browser-Download, der im App-Fenster ein Zusatzfenster bzw. einen Speichern-Dialog öffnete).
func TestGUICertSaveToDownloads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows
	for _, k := range []string{"SUDO_UID", "PKEXEC_UID", "FPT_DESKTOP_UID"} {
		t.Setenv(k, "")
	}
	certs := t.TempDir()
	pdf := filepath.Join(certs, "fpt-zertifikat-20261206-test.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4 test"), 0o644)
	other := filepath.Join(certs, "geheim.pdf")
	os.WriteFile(other, []byte("%PDF-1.4 fremd"), 0o644)

	call := func(s *guiServer, h func(*guiServer) http.HandlerFunc, method, p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h(s)(w, httptest.NewRequest(method, "/x?path="+url.QueryEscape(p), nil))
		return w
	}
	save := func(s *guiServer) http.HandlerFunc { return s.certSave }
	open := func(s *guiServer) http.HandlerFunc { return s.openPath }
	local := &guiServer{}

	// gespeichert in ~/Downloads (angelegt, falls er fehlt), zweites Mal mit neuem Namen
	w := call(local, save, "POST", pdf)
	if w.Code != 200 {
		t.Fatalf("certsave: %d %s", w.Code, w.Body)
	}
	var res map[string]string
	json.Unmarshal(w.Body.Bytes(), &res)
	if filepath.Dir(res["path"]) != filepath.Join(home, "Downloads") || res["dir"] != filepath.Join(home, "Downloads") {
		t.Fatalf("Ziel: %v", res)
	}
	if b, _ := os.ReadFile(res["path"]); string(b) != "%PDF-1.4 test" {
		t.Fatalf("Inhalt: %q", b)
	}
	w = call(local, save, "POST", pdf)
	var res2 map[string]string
	json.Unmarshal(w.Body.Bytes(), &res2)
	if res2["path"] == res["path"] || res2["path"] == "" {
		t.Fatalf("zweite Kopie überschreibt die erste: %v", res2)
	}

	// XDG-Download-Ordner aus user-dirs.dirs hat Vorrang
	os.MkdirAll(filepath.Join(home, ".config"), 0o755)
	os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte("XDG_DOWNLOAD_DIR=\"$HOME/Heruntergeladen\"\n"), 0o644)
	if d := downloadsDir(); d != filepath.Join(home, "Heruntergeladen") {
		t.Fatalf("XDG_DOWNLOAD_DIR nicht beachtet: %s", d)
	}

	// abgelehnt: fremde Dateien, andere Endungen, GET, Fernbedienung
	if w := call(local, save, "POST", other); w.Code != 403 {
		t.Fatalf("fremde Datei: %d", w.Code)
	}
	if w := call(local, save, "POST", filepath.Join(certs, "fpt-zertifikat-x.json")); w.Code != 403 {
		t.Fatalf("JSON statt PDF: %d", w.Code)
	}
	if w := call(local, save, "GET", pdf); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	remote := &guiServer{allowed: map[string]bool{"x": true}}
	if w := call(remote, save, "POST", pdf); w.Code != 403 {
		t.Fatalf("Fernbedienung darf nicht auf dem Rechner speichern: %d", w.Code)
	}
	if w := call(remote, open, "POST", pdf); w.Code != 403 {
		t.Fatalf("Fernbedienung darf nichts öffnen: %d", w.Code)
	}
	// Öffnen nur für Zertifikate und den Download-Ordner
	if w := call(local, open, "POST", other); w.Code != 403 {
		t.Fatalf("öffnen fremde Datei: %d", w.Code)
	}
	if w := call(local, open, "POST", "/etc"); w.Code != 403 {
		t.Fatalf("öffnen /etc: %d", w.Code)
	}
}
