package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"sync"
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

// startBrowser öffnet eine Adresse mit dem eingestellten Browser, sonst mit dem Standardprogramm, und meldet, wenn
// das nicht geht.
func startBrowser(url string) error {
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		if b, ok := chosenBrowser(); ok && runBrowser(b.command(url)) == nil {
			return nil
		}
	}
	switch runtime.GOOS {
	case "windows":
		return runBrowser(exec.Command("rundll32", "url.dll,FileProtocolHandler", url))
	case "darwin":
		return runBrowser(asDesktopUser("open", url))
	}
	err := errors.New("kein Browser gefunden")
	for _, c := range linuxOpeners {
		if _, e := exec.LookPath(c[0]); e != nil {
			continue
		}
		if err = runBrowser(asDesktopUser(c[0], append(append([]string{}, c[1:]...), url)...)); err == nil {
			return nil
		}
	}
	return err
}

// linuxOpeners: zuerst der eingestellte Standardbrowser, sonst irgendein vorhandener.
var linuxOpeners = [][]string{{"xdg-open"}, {"gio", "open"}, {"sensible-browser"}, {"x-www-browser"}, {"firefox"}, {"firefox-esr"},
	{"librewolf"}, {"google-chrome"}, {"chromium"}, {"chromium-browser"}, {"brave-browser"}, {"microsoft-edge"}, {"vivaldi"}, {"opera"}, {"epiphany"}, {"konqueror"}, {"falkon"}}

func runBrowser(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return err
		}
	case <-time.After(3 * time.Second): // läuft noch: der Browser selbst
	}
	return nil
}

// openExternal öffnet eine auch sehr lange Adresse von der Kommandozeile aus. Der Browser bekommt nur eine
// kurze lokale Adresse, die einmal weiterleitet (siehe oben: Windows und lange Adressen).
func openExternal(link string) error {
	if len(link) < 1800 {
		return startBrowser(link)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	p := "/go/" + hex.EncodeToString(b)
	fetched := make(chan struct{})
	var once sync.Once
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != p || r.Host != ln.Addr().String() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, link, http.StatusFound)
		once.Do(func() { close(fetched) })
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx) // laufende Antwort noch zu Ende schicken
	}()
	if err := startBrowser("http://" + ln.Addr().String() + p); err != nil {
		return err
	}
	select {
	case <-fetched:
		return nil
	case <-time.After(20 * time.Second):
		return errors.New("der Browser hat die Seite nicht abgerufen")
	}
}
