package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"time"
)

// Links nach außen öffnen: Das App-Fenster läuft mit einem eigenen, leeren Browserprofil – dort ist man
// auf GitHub nicht angemeldet. Deshalb öffnet fpt Seiten des Projekts im normalen Standardbrowser des
// Benutzers. Übergeben wird nur eine kurze Adresse dieser Oberfläche, die weiterleitet: Windows nimmt
// Programmaufrufe mit Adressen über etwa 2000 Zeichen nicht zuverlässig an, ausgefüllte Berichte sind länger.

const externTTL = 10 * time.Minute

type externLink struct {
	url string
	at  time.Time
}

// externAllowed: nur Seiten dieses Projekts auf GitHub.
func externAllowed(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "github.com" && u.User == nil &&
		path.Clean(u.Path) == u.Path && strings.HasPrefix(u.Path, "/FleXIT01/Festplatten/")
}

// externOpen (POST {"url": …}) öffnet eine Projektseite im Standardbrowser des Benutzers.
func (s *guiServer) externOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if s.allowed != nil {
		http.Error(w, "nur in der lokalen Oberfläche", 403)
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil || !externAllowed(req.URL) {
		http.Error(w, "nicht erlaubt", 403)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	now := time.Now()
	s.mu.Lock()
	if s.extern == nil {
		s.extern = map[string]externLink{}
	}
	for k, l := range s.extern {
		if now.Sub(l.at) > externTTL {
			delete(s.extern, k)
		}
	}
	s.extern[id] = externLink{req.URL, now}
	s.mu.Unlock()
	if err := startBrowser("http://" + s.host + "/go/" + id); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// externGo leitet die kurze Adresse weiter. Ohne Zugangsschlüssel, denn der Standardbrowser kennt ihn
// nicht und soll ihn auch nicht bekommen; die zufällige Kennung führt nur zu einer erlaubten Projektseite.
func (s *guiServer) externGo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	l, ok := s.extern[strings.TrimPrefix(r.URL.Path, "/go/")]
	s.mu.Unlock()
	if !ok || time.Since(l.at) > externTTL {
		http.Error(w, "Link abgelaufen – bitte in fpt noch einmal klicken.", http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, l.url, http.StatusFound)
}

// startBrowser öffnet eine Adresse mit dem Standardprogramm und meldet, wenn das nicht geht.
func startBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = asDesktopUser("open", url)
	default:
		if _, err := exec.LookPath("xdg-open"); err != nil {
			return err
		}
		cmd = asDesktopUser("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return errors.New("kein Browser gefunden: " + err.Error())
		}
	case <-time.After(3 * time.Second): // läuft noch: der Browser selbst
	}
	return nil
}
