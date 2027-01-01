package app

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Zertifikat-PDF „herunterladen“ in der lokalen Oberfläche: fpt legt die Datei selbst im
// Download-Ordner des angemeldeten Benutzers ab. Der Browser im App-Modus hat keine eigene
// Download-Leiste und wich dafür je nach Chrome-Version und Fenstermanager auf ein Zusatzfenster
// bzw. einen Speichern-Dialog aus, der auch außerhalb des Bildschirms landen konnte. Bei der
// Fernbedienung (Handy/Laptop) bleibt es beim normalen Browser-Download auf dem anderen Gerät.

// isCertFile: nur fpt-Zertifikate mit einer der Endungen, dazu die PDF-Berichte des Fälschungstests.
func isCertFile(p string, exts ...string) bool {
	if !strings.Contains(strings.ToLower(filepath.Base(p)), "zertifikat") && !strings.HasPrefix(filepath.Base(p), "fpt-nachweis-") && !isCapacityReport(p) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(p))
	for _, e := range exts {
		if ext == e {
			return true
		}
	}
	return false
}

// downloadsDir liefert den Download-Ordner des angemeldeten Benutzers (Linux: XDG_DOWNLOAD_DIR
// aus ~/.config/user-dirs.dirs, sonst ~/Downloads bzw. ~/Herunterladen).
func downloadsDir() string {
	home, _, _ := defaultDirs()
	if b, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if !strings.HasPrefix(l, "XDG_DOWNLOAD_DIR=") {
				continue
			}
			v := strings.Trim(strings.TrimPrefix(l, "XDG_DOWNLOAD_DIR="), `"`)
			v = filepath.Clean(strings.Replace(v, "$HOME", home, 1))
			if filepath.IsAbs(v) && v != filepath.Clean(home) { // = $HOME heißt „abgeschaltet“
				return v
			}
		}
	}
	for _, n := range []string{"Downloads", "Herunterladen"} {
		if d := filepath.Join(home, n); dirExists(d) {
			return d
		}
	}
	return filepath.Join(home, "Downloads")
}

// certSave kopiert ein Zertifikat-PDF in den Download-Ordner und meldet den Zielpfad.
func (s *guiServer) certSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if s.allowed != nil {
		http.Error(w, "nur in der lokalen Oberfläche", 403)
		return
	}
	p := filepath.Clean(r.URL.Query().Get("path"))
	if !isCertFile(p, ".pdf") {
		http.Error(w, "nicht erlaubt", 403)
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	dir := downloadsDir()
	created := !dirExists(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	dst := uniquePath(filepath.Join(dir, filepath.Base(p)))
	if err := writeOutput(dst, b, 0o644); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// fpt läuft mit erhöhten Rechten: Datei (und einen neu angelegten Ordner) dem Benutzer geben.
	if u := desktopUser(); u != nil && u.gid >= 0 {
		_ = os.Chown(dst, u.uid, u.gid)
		if created {
			_ = os.Chown(dir, u.uid, u.gid)
		}
	}
	writeJSON(w, map[string]string{"path": dst, "dir": dir})
}

// openPath öffnet ein Zertifikat oder den Download-Ordner mit dem Standardprogramm des Benutzers.
func (s *guiServer) openPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if s.allowed != nil {
		http.Error(w, "nur in der lokalen Oberfläche", 403)
		return
	}
	p := filepath.Clean(r.URL.Query().Get("path"))
	if p != filepath.Clean(downloadsDir()) && !isCertFile(p, ".pdf", ".html") && !openedDrive(p) {
		http.Error(w, "nicht erlaubt", 403)
		return
	}
	if _, err := os.Stat(p); err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	openBrowser(p) // xdg-open / open / Windows-Standardprogramm, als angemeldeter Benutzer
	writeJSON(w, map[string]bool{"ok": true})
}
