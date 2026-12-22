package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

//go:embed web
var webFiles embed.FS

func init() {
	register(&command{name: "gui", aliases: []string{"web", "oberflaeche", "app"}, group: "Werkzeuge",
		short: "Grafische Oberfläche im eigenen Programmfenster (lokal, mit Zugangsschlüssel)",
		usage: "gui [--browser] [--no-window] [--port 0]\n" +
			"       Öffnet ein eigenes Fenster (Edge, Chrome, Chromium oder Brave im App-Modus); Schließen beendet fpt.\n" +
			"       --browser: im normalen Standardbrowser öffnen, --no-window: nur Adresse ausgeben\n" +
			"       --remote [--listen :8444]: Fernbedienung über das Netz (HTTPS, QR-Code für Handy/Laptop) – z. B. im Live-System", run: cmdGUI})
}

// ---------- Aufträge ----------

type job struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Args     []string          `json:"args"`
	Started  time.Time         `json:"started"`
	Ended    time.Time         `json:"ended,omitempty"`
	Done     bool              `json:"done"`
	Code     int               `json:"code"`
	Progress []json.RawMessage `json:"progress,omitempty"` // letzte Fortschrittsmeldung (je Gerät)
	JSON     bool              `json:"json"`
	Kind     string            `json:"kind,omitempty"` // z. B. "undelete-scan"
	Meta     map[string]string `json:"meta,omitempty"`

	mu     sync.Mutex
	lines  []string
	result bytes.Buffer
	rescue *rescueJobReport
	cmd    *exec.Cmd
	subs   []chan struct{}
}

const maxLines = 5000

func (j *job) isDone() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Done
}

func (j *job) notify() {
	for _, c := range j.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (j *job) addLine(l string) {
	j.lines = append(j.lines, l)
	if len(j.lines) > maxLines {
		j.lines = append([]string{"… (ältere Ausgaben gekürzt)"}, j.lines[len(j.lines)-maxLines+1:]...)
	}
}

type guiServer struct {
	certDirs map[string]bool // Zertifikatsordner, die die Oberfläche gelistet hat (certFile liefert nur daraus)
	token    string
	host     string
	mu       sync.Mutex
	jobs     map[string]*job
	order    []string
	lastBeat atomic.Int64 // letztes Lebenszeichen der Oberfläche (Unix-Millisekunden); atomic.Int64 ist auch auf 32-Bit richtig ausgerichtet
	beats    int32
	lastReq  atomic.Int64 // letzte Anfrage der Oberfläche (Unix-Millisekunden); sie fragt alle 2 Sekunden die Aufträge ab
	byeAt    atomic.Int64 // Seite wurde verlassen (Fenster zu oder neu geladen), Unix-Millisekunden
	quit     chan struct{}
	tmp      string
	allowed  map[string]bool // Fernbedienung: erlaubte Host-Angaben (eigene Adressen)
	remote   *remoteState    // Fernbedienung: Zertifikat und bekannte Adressen (wachsen mit dem Netz)
	rights   string          // Rechtestufe: lesen, retten, alles
	writeMu  sync.Mutex
	writers  map[string]guiWriteReservation
	restart  func() error // Neustart nach dem Aktualisieren (nil: nicht möglich, z. B. Fernbedienung)
}

func (s *guiServer) activeJobs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, j := range s.jobs {
		j.mu.Lock()
		if !j.Done {
			n++
		}
		j.mu.Unlock()
	}
	return n
}

func cmdGUI(args []string) error {
	c := find("gui")
	fl := flags(c)
	port := fl.Int("port", 0, "Port (0 = zufällig)")
	noWindow := fl.Bool("no-window", false, "kein Fenster öffnen, nur Adresse ausgeben")
	noBrowser := fl.Bool("no-browser", false, "veraltet: wie --no-window")
	useBrowser := fl.Bool("browser", false, "im normalen Standardbrowser statt im eigenen Fenster öffnen")
	deskEnv := fl.String("desktop-env", "", "intern: Sitzungsumgebung nach Rechteanforderung")
	remote := fl.Bool("remote", false, "Fernbedienung: im Netz per HTTPS erreichbar, QR-Code für Handy/Laptop (z. B. im Live-System)")
	listen := fl.String("listen", ":8444", "mit --remote: Adresse und Port")
	rights := fl.String("rights", "alles", "Rechte der Oberfläche: lesen (nur ansehen/Diagnose), retten (zusätzlich Daten retten), alles (auch löschen)")
	if _, err := parse(fl, args); err != nil {
		return err
	}
	if rightsLevels[*rights] == 0 {
		return fmt.Errorf("--rights: lesen, retten oder alles")
	}
	if *remote {
		*noWindow = true
	}
	if *deskEnv != "" && isAdmin() {
		applyDesktopEnv(*deskEnv)
	}
	// ohne Administratorrechte: mit der Passwortabfrage des Systems neu starten
	// (Windows: UAC, macOS: Administratordialog, Linux: pkexec); abgelehnt → eingeschränkt weiter
	if !isAdmin() && !*noWindow && !*noBrowser && os.Getenv("FPT_NO_ELEVATE") == "" {
		if relaunchElevated(append([]string{"gui"}, args...)) {
			return nil // erhöhte Instanz übernimmt
		}
	}
	cleanupOldExe()
	exePath, _ := selfExe() // vor einem Aktualisieren festhalten: danach liegt dort die neue Fassung
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	if *remote {
		addr = *listen
	}
	// Neustart nach dem Aktualisieren: dieselbe Adresse, derselbe Zugangsschlüssel und derselbe
	// Arbeitsordner (Profil des offenen Fensters) – das Fenster lädt nur neu.
	resumed := false
	if v := os.Getenv(guiResumeEnv); v != "" && !*remote {
		os.Unsetenv(guiResumeEnv)
		if f := strings.Split(v, "\t"); len(f) == 3 && f[0] != "" && f[1] != "" {
			addr, token, resumed = f[0], f[1], true
			_ = os.MkdirAll(f[2], 0o700)
			guiResumeTmp = f[2]
		}
	}
	tmp := guiResumeTmp
	if tmp == "" {
		tmp, _ = os.MkdirTemp("", "fpt-gui-")
	}
	s := &guiServer{token: token, jobs: map[string]*job{}, quit: make(chan struct{}), tmp: tmp, rights: *rights}
	s.restoreHistory()
	defer os.RemoveAll(tmp)
	ln, err := listenRetry(addr, resumed)
	if err != nil {
		return err
	}
	s.host = ln.Addr().String()
	var remoteURL string
	if *remote {
		if ln, remoteURL, err = s.startRemote(ln); err != nil {
			return err
		}
	}
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFiles, "web")
	mux.HandleFunc("/", s.hostOnly(s.index))
	mux.HandleFunc("/manifest.webmanifest", s.hostOnly(s.manifest))
	mux.Handle("/static/", s.hostOnlyH(http.StripPrefix("/static/", http.FileServer(http.FS(static)))))
	for p, h := range map[string]http.HandlerFunc{
		"/api/info": s.info, "/api/disks": s.disks, "/api/disk": s.diskDetail, "/api/methods": s.methods,
		"/api/browse": s.browse, "/api/run": s.run, "/api/jobs": s.listJobs, "/api/job": s.getJob, "/api/rescue-plan": s.rescuePlan, "/api/wipe-plan": s.wipePlanLines,
		"/api/rescue-map":   s.rescueMap,
		"/api/rescue-image": s.rescueImage, "/api/rescue-affected": s.rescueAffected,
		"/api/stream": s.stream, "/api/stop": s.stop, "/api/forget": s.forget, "/api/tempfile": s.tempFile, "/api/preview": s.preview,
		"/api/certs": s.certs, "/api/certfile": s.certFile, "/api/heartbeat": s.heartbeat, "/api/bye": s.bye, "/api/quit": s.quitH,
		"/api/datamap": s.datamapHTML, "/api/update": s.updateCheck, "/api/certsave": s.certSave, "/api/open": s.openPath, "/api/restart": s.restartH,
		"/api/case": s.caseH, "/api/prefs": s.prefsH, "/api/power": s.powerH, "/api/support": s.supportH, "/api/part-plan": s.partPlan,
		"/api/usage": s.usage, "/api/disk-mark": s.diskMark, "/api/smart-history": s.smartHistory,
	} {
		mux.HandleFunc(p, s.auth(h))
	}
	url := fmt.Sprintf("http://%s/?t=%s", s.host, s.token)
	if remoteURL != "" {
		url = remoteURL
	}
	var handler http.Handler = mux
	if os.Getenv("FPT_GUI_DEBUG") != "" { // Fehlersuche: jede Anfrage protokollieren (ohne Zugangsschlüssel)
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(os.Stderr, "gui: %s %s (Host %s)\n", r.Method, r.URL.Path, r.Host)
			mux.ServeHTTP(w, r)
		})
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	if !*remote && exePath != "" {
		s.restart = func() error {
			env := append(os.Environ(), guiResumeEnv+"="+s.host+"\t"+s.token+"\t"+tmp, "FPT_NO_ELEVATE=1")
			return restartSelf(exePath, os.Args, env, func() { srv.Close() })
		}
	}

	if !*remote {
		ui.OK("Oberfläche läuft: %s", url)
	}
	var win *exec.Cmd
	switch {
	case resumed:
		ui.Info("Neu gestartet nach dem Aktualisieren – das offene Fenster lädt neu.")
	case *remote:
	case *noWindow || *noBrowser:
		ui.Info("Nur von diesem Rechner erreichbar. Beenden mit Strg+C.")
	case *useBrowser:
		openBrowser(url)
	default:
		win, err = openAppWindow(url, tmp)
		if err != nil {
			ui.Info("Kein App-fähiger Browser (Edge/Chrome/Chromium/Brave) gefunden – öffne den Standardbrowser.")
			openBrowser(url)
		}
	}
	winDone := make(chan struct{})
	winStart := time.Now()
	if win != nil {
		go func() { _ = win.Wait(); close(winDone) }()
	}
	// Übergeben: Der gestartete Browser-Prozess hat sich gleich wieder beendet und das Fenster einem
	// anderen Prozess überlassen. Edge tut das unter Windows immer, wenn fpt mit Administratorrechten
	// läuft: Es startet sich über den Explorer ohne Administratorrechte neu, und der von fpt gestartete
	// Prozess endet sofort. Dann zählen die Lebenszeichen der Seite statt des Prozessendes.
	handedOff := false
	var handoffAt int64 // Prozessende; 0 = die Seite hatte sich da noch nie gemeldet
	start := time.Now()
	s.lastBeat.Store(start.UnixMilli())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.quit:
			s.stopAll()
			return nil
		case <-winDone:
			if !handedOff && time.Since(winStart) < windowHandoffTime {
				handedOff = true
				handoffAt = 0
				if atomic.LoadInt32(&s.beats) > 0 {
					handoffAt = time.Now().UnixMilli()
				}
				winDone = make(chan struct{}) // schließt nie: ab jetzt entscheiden die Lebenszeichen
				continue
			}
			if s.activeJobs() == 0 {
				return nil
			}
			// Fenster geschlossen, aber Aufträge laufen: Fenster erneut öffnen
			ui.Warn("Fenster geschlossen, aber es laufen noch Aufträge – öffne es erneut.")
			winDone = make(chan struct{})
			winStart = time.Now()
			if w2, err := openAppWindow(url, tmp); err == nil {
				go func(c chan struct{}) { _ = w2.Wait(); close(c) }(winDone)
			}
		case <-tick.C:
			if stopped() {
				s.stopAll()
				return nil
			}
			// Standardbrowser oder übergebenes Fenster: an den Lebenszeichen der Seite erkennen, ob sie zu ist
			closed := handedOff && closedEarly(time.Now(), handoffAt, s.lastReq.Load())
			if (win == nil || handedOff) && !*noWindow && !*noBrowser && !*remote &&
				(closed || pageGone(time.Now(), start, s.lastBeat.Load(), s.byeAt.Load(), atomic.LoadInt32(&s.beats))) {
				if s.activeJobs() == 0 {
					return nil
				}
				if closed || handedOff && s.byeAt.Load() >= s.lastBeat.Load() {
					ui.Warn("Fenster geschlossen, aber es laufen noch Aufträge – öffne es erneut.")
					s.byeAt.Store(0)
					s.lastBeat.Store(time.Now().UnixMilli())
					winStart = time.Now()
					winDone = make(chan struct{})
					if w2, err := openAppWindow(url, tmp); err == nil {
						go func(c chan struct{}) { _ = w2.Wait(); close(c) }(winDone)
						handedOff = false // der neue Prozess darf wieder übergeben
					}
				}
			}
		}
	}
}

// windowHandoffTime: Endet der Browser-Prozess so schnell nach dem Start, hat er das Fenster
// übergeben (siehe cmdGUI) und wurde nicht vom Benutzer geschlossen.
const windowHandoffTime = 20 * time.Second

// pageGone entscheidet anhand der Lebenszeichen, ob die Oberfläche geschlossen wurde (alle Zeiten in
// Unix-Millisekunden): Die Seite meldet beim Verlassen „bye“ – kommt danach binnen 8 Sekunden kein
// Lebenszeichen (das wäre ein Neuladen), ist sie zu. Ohne „bye“ (Absturz, Browser beendet) nach
// 3 Minuten ohne Lebenszeichen; hat sich nie eine Seite gemeldet, nach 2 Minuten.
func pageGone(now, start time.Time, lastBeat, byeAt int64, beats int32) bool {
	n := now.UnixMilli()
	switch {
	case byeAt > 0 && byeAt >= lastBeat && n-byeAt >= 8000:
		return true
	case beats > 0 && n-lastBeat > 3*60*1000:
		return true
	case beats == 0 && now.Sub(start) > 2*time.Minute:
		return true
	}
	return false
}

// closedEarly unterscheidet die Übergabe von einem Fenster, das der Benutzer gleich nach dem Start wieder
// geschlossen hat (oder dessen Browser abgestürzt ist): War die Seite beim Prozessende (handoffAt) schon
// geladen, müsste sie weiter alle 2 Sekunden anfragen. Bleibt das 10 Sekunden lang aus, ist sie zu – sonst
// liefe fpt noch 3 Minuten unsichtbar weiter. Ab der ersten späteren Anfrage gilt wieder pageGone.
func closedEarly(now time.Time, handoffAt, lastReq int64) bool {
	return handoffAt > 0 && lastReq < handoffAt+1500 && now.UnixMilli()-handoffAt >= 10000
}

func (s *guiServer) stopAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.cmd != nil && j.cmd.Process != nil && !j.Done {
			interruptProcess(j.cmd.Process)
		}
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = asDesktopUser("open", url)
	default:
		cmd = asDesktopUser("xdg-open", url)
	}
	_ = cmd.Start()
}

// ---------- Zugriffsschutz ----------

func (s *guiServer) hostOK(r *http.Request) bool {
	if s.allowed != nil {
		return s.remoteHostOK(r.Host)
	}
	return r.Host == s.host || strings.HasPrefix(r.Host, "localhost:") // Schutz vor DNS-Rebinding
}

func (s *guiServer) hostOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "ungültiger Host", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func (s *guiServer) hostOnlyH(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "ungültiger Host", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func (s *guiServer) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "ungültiger Host", http.StatusForbidden)
			return
		}
		t := r.Header.Get("X-FPT-Token")
		if t == "" {
			t = r.URL.Query().Get("t")
		}
		if !tokenEqual(t, s.token) {
			http.Error(w, "Zugangsschlüssel fehlt oder falsch", http.StatusUnauthorized)
			return
		}
		s.lastReq.Store(time.Now().UnixMilli())
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", guiCSP(""))
		h(w, r)
	}
}

// guiCSP: Skripte nur aus eigenen Dateien (/static/…) und – für die Starteinstellungen – das eine
// Inline-Skript mit dieser Nonce. Kein 'unsafe-inline' für Skripte: eingeschleustes HTML (etwa ein
// Dateiname mit <img onerror=…>) wird nicht ausgeführt. Inline-Styles bleiben erlaubt.
// guiCSP: Vorschau von Bildern, Videos, Ton und PDF läuft über blob:-Adressen, die die Seite selbst
// aus /api/preview erzeugt – deshalb blob: für img/media/frame, Skripte bleiben streng.
func guiCSP(nonce string) string {
	script := "script-src 'self'"
	if nonce != "" {
		script += " 'nonce-" + nonce + "'"
	}
	return "default-src 'self'; " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *guiServer) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !tokenEqual(r.URL.Query().Get("t"), s.token) {
		// z. B. Web-App am Handy nach einem Neustart von fpt: der Zugangsschlüssel ist dann neu
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(expiredPage))
		return
	}
	b, _ := webFiles.ReadFile("web/index.html")
	b = bytes.ReplaceAll(b, []byte("{{TOKEN}}"), []byte(s.token))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	nonce := randHex(16)
	w.Header().Set("Content-Security-Policy", guiCSP(nonce))
	b = bytes.ReplaceAll(b, []byte("{{VERSION}}"), []byte(fpt.Version))
	w.Write(bytes.Replace(b, []byte("{{PREFS}}"), prefsScript(nonce), 1))
}

// Seite bei fehlendem oder veraltetem Zugangsschlüssel – verständlich, auf Deutsch und Englisch.
const expiredPage = `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>Festplatten-Toolkit</title>
<style>body{font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#f3f5f8;color:#18202b}
@media(prefers-color-scheme:dark){body{background:#0f141a;color:#e6edf3}.c{background:#161c24!important}}
.c{background:#fff;border-radius:14px;padding:24px;margin:16px;max-width:440px;box-shadow:0 2px 12px rgba(0,0,0,.12)}h1{font-size:20px;margin:0 0 10px}p{margin:0 0 12px}.en{opacity:.75;font-size:14px;border-top:1px solid rgba(127,127,127,.3);padding-top:12px}</style></head>
<body><div class="c"><h1>Verbindung abgelaufen</h1>
<p>Der Zugangscode passt nicht mehr – fpt wurde neu gestartet oder der Link ist unvollständig.</p>
<p><b>Bitte den QR-Code am Rechner neu scannen</b> bzw. den Link aus dem Programmfenster oder Terminal verwenden.</p>
<p class="en">Connection expired: the access code no longer matches (fpt was restarted). Please scan the QR code on the computer again.</p></div></body></html>`

// Web-App-Beschreibung („Zum Startbildschirm hinzufügen“): öffnet fpt im Vollbild wie eine App.
func (s *guiServer) manifest(w http.ResponseWriter, r *http.Request) {
	if !tokenEqual(r.URL.Query().Get("t"), s.token) {
		http.Error(w, "Zugangsschlüssel fehlt oder falsch", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	writeJSONTo(w, map[string]interface{}{
		"name": "Festplatten-Toolkit", "short_name": "fpt", "id": "/fpt", "lang": "de",
		"start_url": "/?t=" + s.token, "scope": "/", "display": "standalone", "orientation": "any",
		"background_color": "#f3f5f8", "theme_color": "#1f6feb",
		"icons": []map[string]string{
			{"src": "/static/icon.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
			{"src": "/static/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
		},
	})
}

func writeJSONTo(w http.ResponseWriter, v interface{}) { _ = json.NewEncoder(w).Encode(v) }

// ---------- Informationen ----------

func defaultDirs() (home, certDir, outDir string) {
	home, _ = os.UserHomeDir()
	if u := desktopUser(); u != nil && u.home != "" { // mit erhöhten Rechten für den angemeldeten Benutzer
		home = u.home
	}
	docs := home
	if d := filepath.Join(home, "Documents"); dirExists(d) {
		docs = d
	} else if d := filepath.Join(home, "Dokumente"); dirExists(d) {
		docs = d
	}
	return home, filepath.Join(docs, "fpt-Zertifikate"), filepath.Join(docs, "fpt-Rettung")
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (s *guiServer) info(w http.ResponseWriter, r *http.Request) {
	home, certDir, outDir := defaultDirs()
	host, _ := os.Hostname()
	writeJSON(w, map[string]interface{}{
		"version": fpt.Version, "admin": isAdmin(), "os": runtime.GOOS, "arch": runtime.GOARCH, "host": host,
		"home": home, "certDir": certDir, "outDir": outDir, "assets": findAssets(""), "liveIso": findLiveISO(), "linux": linuxCatalogJSON(), "sep": string(filepath.Separator),
		"beats":  atomic.LoadInt32(&s.beats), // Lebenszeichen der geöffneten Oberfläche
		"rights": s.rights,
		"local":  s.allowed == nil, // lokale Oberfläche (nicht Fernbedienung)
		"live":   runningLive(),    // Live-System: Neustart/Ausschalten anbieten
	})
}

func (s *guiServer) methods(w http.ResponseWriter, r *http.Request) {
	type m struct {
		ID, Name, Description string
		Passes                int
	}
	out := []m{{"auto", "Automatisch – passend zur Laufwerksart (empfohlen)", "Festplatte: überschreiben. SSD, NVMe, Hybridplatte: Firmware-Löschung inkl. Reservebereiche mit Markerkontrolle, sonst einmal überschreiben + TRIM. USB-Stick/Speicherkarte: einmal überschreiben, vollständig prüfen, TRIM.", 0}}
	for id, x := range wipe.Methods {
		out = append(out, m{id, x.Name, x.Description, len(x.Passes)})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Passes < out[j].Passes || out[i].Passes == out[j].Passes && out[i].Name < out[j].Name
	})
	writeJSON(w, out)
}

type diskRow struct {
	disk.Info
	Media  string `json:"media"`
	Health string `json:"health,omitempty"`
	Temp   int    `json:"temp"`
	// FptLive: fpt-Live-Stick mit dieser Version ("?" = älter, ohne Versionseintrag)
	FptLive string `json:"fptLive,omitempty"`
	Table   *struct {
		Kind  string    `json:"kind"`
		Parts []partRow `json:"parts"`
	} `json:"table,omitempty"`
}

type partRow struct {
	Index int    `json:"index"`
	Start int64  `json:"start"`
	Size  int64  `json:"size"`
	Type  string `json:"type"`
	Name  string `json:"name,omitempty"`
	FS    string `json:"fs,omitempty"`
	Label string `json:"label,omitempty"`
	Boot  bool   `json:"boot,omitempty"`
}

func partRows(t *part.Table) []partRow {
	out := []partRow{}                              // nie null: die Oberfläche erwartet eine Liste (auch bei leerer Tabelle)
	if len(t.Partitions) == 0 && t.WholeFS != nil { // Dateisystem direkt auf dem Gerät (ohne Tabelle)
		size := t.WholeFS.Size
		if size <= 0 {
			size = int64(t.DiskSectors) * int64(t.SectorSize)
		}
		return []partRow{{Index: 0, Start: 0, Size: size, Type: "ganzes Laufwerk", FS: t.WholeFS.Type, Label: t.WholeFS.Label}}
	}
	for _, p := range t.Partitions {
		r := partRow{Index: p.Index, Start: int64(p.StartLBA) * int64(t.SectorSize), Size: int64(p.Sectors()) * int64(t.SectorSize), Type: p.TypeName, Name: p.Name, Boot: p.Bootable}
		if p.FS != nil {
			r.FS, r.Label = p.FS.Type, p.FS.Label
			if p.FS.Encrypted && r.FS == "" {
				r.FS = "verschlüsselt"
			}
		}
		out = append(out, r)
	}
	return out
}

func (s *guiServer) disks(w http.ResponseWriter, r *http.Request) {
	list, err := disk.List()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder) nur mit ?all=1 oder per Einstellung – echte zuerst.
	all := r.URL.Query().Get("all") == "1" || showVirtualDrives()
	list, hidden := disk.Visible(list, all)
	w.Header().Set("X-Hidden-Virtual", fmt.Sprint(hidden))
	// ?only=PFAD (mehrfach): nur diese Laufwerke lesen. ?brief=1: kein Laufwerk öffnen. Beides für die
	// automatische Erkennung – ein neu angesteckter Stick soll nicht alle anderen Platten aufwecken.
	if only := r.URL.Query()["only"]; len(only) > 0 {
		var l []disk.Info
		for _, d := range list {
			for _, p := range only {
				if d.Path == p {
					l = append(l, d)
					break
				}
			}
		}
		list = l
	}
	brief := r.URL.Query().Get("brief") == "1"
	out := make([]diskRow, len(list))
	samples := make([]monSample, len(list))
	var wg sync.WaitGroup
	for i, d := range list {
		out[i] = diskRow{Info: d, Media: d.MediaType(), Temp: -1}
		if brief {
			continue
		}
		wg.Add(1)
		go func(i int, d disk.Info) {
			defer wg.Done()
			dev, err := openRead(d.Path, false)
			if err != nil {
				return
			}
			defer dev.Close()
			if ok, v := liveMediumVersion(dev); ok {
				if v == "" {
					v = "?"
				}
				out[i].FptLive = v
			}
			if t, err := part.Read(dev); err == nil {
				out[i].Table = &struct {
					Kind  string    `json:"kind"`
					Parts []partRow `json:"parts"`
				}{t.Kind, partRows(t)}
			}
			if r.URL.Query().Get("smart") == "1" {
				if rep, err := smart.Read(dev); err == nil {
					out[i].Health, out[i].Temp = rep.Health, rep.TemperatureC
					if !d.Virtual && rep.Health != "UNBEKANNT" {
						samples[i] = monSample{Time: time.Now(), Device: d.Path, Model: d.Model, Serial: d.Serial, Health: rep.Health,
							HealthPct: rep.HealthPct, Temperature: rep.TemperatureC, Reallocated: rep.Reallocated, Pending: rep.Pending, PowerOnH: rep.PowerOnHours}
					}
				}
			}
		}(i, d)
	}
	wg.Wait()
	rememberSmart(samples)
	writeJSON(w, out)
}

func (s *guiServer) diskDetail(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	dev, err := openRead(p, false)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	defer dev.Close()
	res := map[string]interface{}{"path": p, "size": dev.Size(), "sector": dev.SectorSize()}
	if inf := disk.FindInfo(p); inf != nil {
		res["info"] = inf
		res["media"] = inf.MediaType()
	}
	if t, err := part.Read(dev); err == nil {
		res["table"] = map[string]interface{}{"kind": t.Kind, "parts": partRows(t), "problems": t.Problems}
	} else {
		res["tableError"] = err.Error()
	}
	if r.URL.Query().Get("smart") == "1" {
		if rep, err := smart.Read(dev); err == nil {
			res["smart"] = rep
		} else {
			res["smartError"] = err.Error()
		}
	}
	writeJSON(w, res)
}

// ---------- Dateiauswahl ----------

func (s *guiServer) browse(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	home, _, _ := defaultDirs()
	if dir == "" {
		dir = home
	}
	dir = filepath.Clean(dir)
	for i := 0; i < 64 && !dirExists(dir); i++ { // nicht vorhanden: nächster existierender Elternordner
		p := filepath.Dir(dir)
		if p == dir {
			dir = home
			break
		}
		dir = p
	}
	type ent struct {
		Name  string    `json:"name"`
		Path  string    `json:"path"`
		Dir   bool      `json:"dir"`
		Size  int64     `json:"size"`
		MTime time.Time `json:"mtime"`
	}
	var roots []ent
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			p := string(c) + `:\`
			if _, err := os.Stat(p); err == nil {
				roots = append(roots, ent{Name: string(c) + ":", Path: p, Dir: true})
			}
		}
	} else {
		roots = append(roots, ent{Name: "/", Path: "/", Dir: true})
		for _, m := range []string{"/media", "/mnt", "/run/media", "/Volumes"} {
			if dirExists(m) {
				roots = append(roots, ent{Name: m, Path: m, Dir: true})
			}
		}
	}
	roots = append([]ent{{Name: "Persönlicher Ordner", Path: home, Dir: true}}, roots...)
	list, err := os.ReadDir(dir)
	res := map[string]interface{}{"dir": dir, "parent": filepath.Dir(dir), "roots": roots}
	if err != nil {
		res["error"] = err.Error()
		writeJSON(w, res)
		return
	}
	var out []ent
	for _, e := range list {
		if strings.HasPrefix(e.Name(), ".") && r.URL.Query().Get("hidden") != "1" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		isDir := e.IsDir()
		if info.Mode()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, ent{Name: e.Name(), Path: filepath.Join(dir, e.Name()), Dir: isDir, Size: info.Size(), MTime: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	res["entries"] = out
	writeJSON(w, res)
}

// tempFile speichert Text (z. B. eine Dateiauswahl) und liefert den Pfad.
func (s *guiServer) tempFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	f, err := os.CreateTemp(s.tmp, "auswahl-*.txt")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	f.Write(b)
	f.Close()
	writeJSON(w, map[string]string{"path": f.Name()})
}

// jobEnvVars lässt nur bekannte Variablen für Aufträge zu (Geheimnisse nie in der Befehlszeile).
func jobEnvVars(env map[string]string) ([]string, error) {
	var out []string
	for k, v := range env {
		switch k {
		case "FPT_KEY", "FPT_KEYFILE", "FPT_TOKEN", "FPT_OPAL_PASSWORD", "FPT_FALL", "FPT_LANG", "FPT_BASIS", "FPT_SMTP_USER", "FPT_SMTP_PASSWORD", "FPT_KENNWORT", expectEnv:
			if v != "" {
				out = append(out, k+"="+v)
			}
		default:
			return nil, fmt.Errorf("Variable nicht erlaubt: %s", k)
		}
	}
	return out, nil
}

// preview stellt eine gefundene Datei (höchstens 20 MB) in einen Zwischenordner wieder her und
// liefert sie zur Ansicht – ohne etwas am Quelllaufwerk zu verändern.
func (s *guiServer) preview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct {
		Dev, Member, Key, Part, Sector, Snapshot, ApfsVol string
		Env                                               map[string]string
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Dev == "" || req.Key == "" {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	extra, err := jobEnvVars(req.Env)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	dir, err := os.MkdirTemp(s.tmp, "vorschau-")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer os.RemoveAll(dir)
	sel := filepath.Join(dir, "auswahl.txt")
	_ = os.WriteFile(sel, []byte(req.Key), 0o600)
	out := filepath.Join(dir, "datei")
	exe, _ := os.Executable()
	args := []string{"--no-color", "--yes", "undelete", req.Dev, "--all", "--select", sel, "--out", out, "--limit", "20M"}
	if req.Member != "" {
		args = append(args, "--member", req.Member)
	}
	if req.Part != "" {
		args = append(args, "--part="+req.Part)
	}
	if req.Sector != "" {
		args = append(args, "--sector-size="+req.Sector)
	}
	if req.Snapshot != "" {
		args = append(args, "--snapshot", req.Snapshot)
	}
	if req.ApfsVol != "" {
		args = append(args, "--apfs-volume", req.ApfsVol)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(append(os.Environ(), "FPT_NO_ELEVATE=1", "FPT_GUI=1"), extra...)
	hideWindow(cmd)
	msg, runErr := cmd.CombinedOutput()
	var file string
	_ = filepath.Walk(out, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && file == "" {
			file = p
		}
		return nil
	})
	if file == "" {
		m := strings.TrimSpace(string(msg))
		if runErr != nil && m == "" {
			m = runErr.Error()
		}
		http.Error(w, "Vorschau nicht möglich: "+lastLine(m), 422)
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(file)))
	if ct == "" || strings.HasPrefix(ct, "application/octet") {
		ct = http.DetectContentType(b)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox") // Vorschau darf nichts ausführen
	w.Header().Set("X-FPT-Name", url.PathEscape(filepath.Base(file)))
	w.Write(b)
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

var historyMu sync.Mutex

// ---------- Aufträge ausführen ----------

func (s *guiServer) run(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct {
		Args  []string          `json:"args"`
		Env   map[string]string `json:"env"` // Geheimnisse (Kennwort, Token) – nie in der Befehlszeile
		Title string            `json:"title"`
		JSON  bool              `json:"json"`
		Kind  string            `json:"kind"`
		Meta  map[string]string `json:"meta"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || len(req.Args) == 0 {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	lang := req.Env["FPT_LANG"] // Sprache der Browser-Oberfläche – Ablehnungen in derselben Sprache melden
	if lang == "" {
		lang = ui.Lang
	}
	c := find(req.Args[0])
	if c == nil || c.name == "gui" || c.name == "menu" {
		http.Error(w, ui.TEFor(lang, "Befehl nicht erlaubt"), 400)
		return
	}
	if c.name == "rescue" {
		pos, _, _ := guiRescueArgs(c, req.Args)
		if len(pos) > 0 && isRescueNetworkSource(pos[0]) {
			address, token, err := networkRescueAddress(pos[0])
			if err != nil {
				http.Error(w, ui.TEFor(lang, err.Error()), 400)
				return
			}
			for i, arg := range req.Args[1:] {
				if arg == pos[0] {
					req.Args[i+1] = address
				}
			}
			req.Title = strings.ReplaceAll(req.Title, pos[0], address)
			if token != "" {
				if req.Env == nil {
					req.Env = make(map[string]string)
				}
				req.Env["FPT_TOKEN"] = token
			}
		}
	}
	if err := rightsAllow(s.rights, req.Args); err != nil {
		http.Error(w, ui.TEFor(lang, err.Error()), 403)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	args := append([]string{"--no-color", "--yes"}, req.Args...)
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "FPT_PROGRESS=json", "FPT_NO_ELEVATE=1", "FPT_GUI=1")
	extra, err := jobEnvVars(req.Env)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	cmd.Env = append(cmd.Env, extra...)
	// Rechtestufe zuletzt anhängen (bei doppelten Namen gilt der letzte Eintrag): Der Auftrag setzt sie
	// beim tatsächlichen Schreiben selbst durch, auch wenn die Vorprüfung oben ein Ziel nicht erkennt.
	cmd.Env = append(cmd.Env, "FPT_RIGHTS="+s.rights)
	hideWindow(cmd)
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	title := req.Title
	if title == "" {
		title = "fpt " + strings.Join(req.Args, " ")
	}
	j := &job{ID: hex.EncodeToString(b), Title: title, Args: req.Args, Started: time.Now(), JSON: req.JSON, Kind: req.Kind, Meta: req.Meta, cmd: cmd}
	if c.name == "rescue" {
		j.Kind = c.name
	}
	release, err := s.reserveWriteTargets(j.ID, j.Title, guiWritePaths(c, req.Args))
	if err != nil {
		http.Error(w, ui.TEFor(lang, err.Error()), http.StatusConflict)
		return
	}
	j.addLine("$ fpt " + strings.Join(req.Args, " "))
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		release()
		http.Error(w, err.Error(), 500)
		return
	}
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.order = append(s.order, j.ID)
	s.mu.Unlock()
	var wg sync.WaitGroup
	reader := func(rd io.Reader, isStdout bool) {
		defer wg.Done()
		br := bufio.NewReaderSize(rd, 1<<16)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				line = strings.TrimRight(line, "\r\n")
				j.mu.Lock()
				switch {
				case strings.HasPrefix(line, ui.ProgressPrefix):
					var items []json.RawMessage
					if json.Unmarshal([]byte(line[len(ui.ProgressPrefix):]), &items) == nil {
						j.Progress = items
					}
				case isStdout && c.name == "rescue" && strings.HasPrefix(line, rescueReportPrefix):
					var report rescueJobReport
					if json.Unmarshal([]byte(strings.TrimPrefix(line, rescueReportPrefix)), &report) == nil {
						j.rescue = &report
					}
				case isStdout && j.JSON:
					j.result.WriteString(line)
					j.result.WriteByte('\n')
				default:
					// Wagenrücklauf-Zeilen (Textbalken) auf den letzten Stand reduzieren
					if i := strings.LastIndex(line, "\r"); i >= 0 {
						line = line[i+1:]
					}
					j.addLine(line)
				}
				j.notify()
				j.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}
	wg.Add(2)
	go reader(outR, true)
	go reader(errR, false)
	go func() {
		err := cmd.Wait()
		outW.Close()
		errW.Close()
		wg.Wait()
		j.mu.Lock()
		s.captureRescueMap(j)
		release()
		j.Done = true
		j.Ended = time.Now()
		if err != nil {
			j.Code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				j.Code = ee.ExitCode()
			}
		}
		j.notify()
		s.remember(j)
		j.mu.Unlock()
	}()
	writeJSON(w, map[string]string{"id": j.ID})
}

func (s *guiServer) listJobs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ids := append([]string(nil), s.order...)
	s.mu.Unlock()
	var out []map[string]interface{}
	for i := len(ids) - 1; i >= 0; i-- {
		s.mu.Lock()
		j := s.jobs[ids[i]]
		s.mu.Unlock()
		if j == nil {
			continue
		}
		j.mu.Lock()
		last := ""
		if len(j.lines) > 0 {
			last = j.lines[len(j.lines)-1]
		}
		out = append(out, map[string]interface{}{"id": j.ID, "title": j.Title, "args": j.Args, "started": j.Started, "ended": j.Ended,
			"done": j.Done, "code": j.Code, "progress": j.Progress, "kind": j.Kind, "meta": j.Meta, "last": last})
		j.mu.Unlock()
	}
	if out == nil {
		out = []map[string]interface{}{}
	}
	writeJSON(w, out)
}

func (s *guiServer) jobByID(r *http.Request) *job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[r.URL.Query().Get("id")]
}

func (s *guiServer) getJob(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	res := map[string]interface{}{"id": j.ID, "title": j.Title, "args": j.Args, "started": j.Started, "ended": j.Ended,
		"done": j.Done, "code": j.Code, "progress": j.Progress, "kind": j.Kind, "meta": j.Meta, "lines": j.lines}
	if j.Done && j.rescue != nil {
		res["rescue"] = j.rescue
	}
	if j.JSON && j.Done {
		res["result"] = json.RawMessage(bytes.TrimSpace(j.result.Bytes()))
		if !json.Valid(res["result"].(json.RawMessage)) {
			res["result"] = nil
		}
	}
	writeJSON(w, res)
}

func (s *guiServer) stream(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming nicht unterstützt", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan struct{}, 1)
	j.mu.Lock()
	j.subs = append(j.subs, ch)
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		for i, sub := range j.subs {
			if sub == ch {
				j.subs = append(j.subs[:i], j.subs[i+1:]...)
				break
			}
		}
	}()
	sent := 0
	for {
		j.mu.Lock()
		if sent > len(j.lines) {
			sent = 0
		}
		lines := append([]string(nil), j.lines[sent:]...)
		sent = len(j.lines)
		prog, _ := json.Marshal(j.Progress)
		done, code := j.Done, j.Code
		j.mu.Unlock()
		for _, l := range lines {
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "event: line\ndata: %s\n\n", b)
		}
		fmt.Fprintf(w, "event: progress\ndata: %s\n\n", prog)
		if done {
			fmt.Fprintf(w, "event: done\ndata: %d\n\n", code)
			fl.Flush()
			return
		}
		fl.Flush()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *guiServer) stop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	j := s.jobByID(r)
	if j == nil || j.cmd == nil || j.cmd.Process == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	interruptProcess(j.cmd.Process)
	io.WriteString(w, "ok")
}

func (s *guiServer) forget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.URL.Query().Get("id")
	if j := s.jobs[id]; j != nil {
		j.mu.Lock()
		done := j.Done
		j.mu.Unlock()
		if done {
			go forgetHistory(id)
			if j.rescue != nil && j.rescue.HasMap {
				_ = os.Remove(s.rescueSnapshotPath(id))
			}
			delete(s.jobs, id)
			for i, x := range s.order {
				if x == id {
					s.order = append(s.order[:i], s.order[i+1:]...)
					break
				}
			}
		}
	}
	io.WriteString(w, "ok")
}

func (s *guiServer) heartbeat(w http.ResponseWriter, r *http.Request) {
	s.lastBeat.Store(time.Now().UnixMilli())
	atomic.AddInt32(&s.beats, 1)
	writeJSON(w, map[string]int{"active": s.activeJobs()})
}

// bye: Die Seite wird verlassen (Fenster geschlossen oder neu geladen) – per navigator.sendBeacon.
func (s *guiServer) bye(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	s.byeAt.Store(time.Now().UnixMilli())
	io.WriteString(w, "ok")
}

func (s *guiServer) quitH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	io.WriteString(w, "ok")
	go func() {
		time.Sleep(300 * time.Millisecond)
		select {
		case <-s.quit:
		default:
			close(s.quit)
		}
	}()
}

// powerH startet das Live-System neu oder schaltet es aus (nur Live-System, nur mit Rechtestufe „alles“).
func (s *guiServer) powerH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct{ What string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	if req.What != "reboot" && req.What != "poweroff" {
		http.Error(w, "reboot oder poweroff", 400)
		return
	}
	if !runningLive() {
		http.Error(w, ui.T("nur im fpt-Live-System – sonst bitte über das Betriebssystem neu starten bzw. ausschalten"), 403)
		return
	}
	if r := s.rights; r != "" && rightsLevels[r] < 3 {
		http.Error(w, "nicht erlaubt: Neustart/Ausschalten braucht die Rechtestufe „alles“", 403)
		return
	}
	io.WriteString(w, "ok")
	go func() {
		time.Sleep(500 * time.Millisecond) // Antwort noch zustellen
		s.mu.Lock()
		running := 0
		for _, j := range s.jobs { // laufende Aufträge sauber abbrechen (Mapdatei, Zertifikat-Abbruchvermerk)
			if j.cmd != nil && j.cmd.Process != nil && !j.isDone() {
				interruptProcess(j.cmd.Process)
				running++
			}
		}
		s.mu.Unlock()
		if running > 0 {
			time.Sleep(3 * time.Second)
		}
		_ = livePower(req.What)
	}()
}

// ---------- Zertifikate ----------

func (s *guiServer) certDir(r *http.Request) string {
	if d := r.URL.Query().Get("dir"); d != "" {
		return filepath.Clean(d)
	}
	_, d, _ := defaultDirs()
	return d
}

func (s *guiServer) certs(w http.ResponseWriter, r *http.Request) {
	dir := s.certDir(r)
	if real := realDir(dir); real != "" {
		s.mu.Lock()
		if s.certDirs == nil {
			s.certDirs = map[string]bool{}
		}
		s.certDirs[real] = true
		s.mu.Unlock()
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit")) // Übersicht: nur die neuesten, ohne Prüfkette
	if limit > 0 {
		files = newestFiles(files, limit)
	}
	type row struct {
		File       string    `json:"file"`
		HTML       string    `json:"html,omitempty"`
		PDF        string    `json:"pdf,omitempty"`
		Kind       string    `json:"kind"`
		Created    time.Time `json:"created"`
		Result     string    `json:"result"`
		Standard   string    `json:"standard"`
		Device     string    `json:"device"`
		Serial     string    `json:"serial"`
		Operator   string    `json:"operator"`
		Customer   string    `json:"customer"`
		Valid      bool      `json:"valid"`
		Seq        int       `json:"seq,omitempty"`
		ChainErr   string    `json:"chain_err,omitempty"`
		Confidence string    `json:"confidence,omitempty"`
		Level      string    `json:"level,omitempty"` // Einstufung nach NIST SP 800-88 Rev. 2 / IEEE 2883
		Timestamp  string    `json:"timestamp,omitempty"`
		TSBad      bool      `json:"ts_bad,omitempty"`
		Smart      string    `json:"smart,omitempty"`
		HPA        string    `json:"hpa,omitempty"`
		DCO        string    `json:"dco,omitempty"`
	}
	out := []row{}
	// Prüfkette des Ordners einmal auswerten → Nr. und etwaige Bruchstelle je Datei.
	chainSeq := map[string]int{}
	chainErr := map[string]string{}
	chainIntact := false
	chainLen := 0
	if limit > 0 {
		// Prüfkette nur auf der Zertifikatsseite
	} else if entries, intact, err := cert.VerifyChain(dir, ""); err == nil && len(entries) > 0 {
		chainIntact, chainLen = intact, len(entries)
		for _, e := range entries {
			chainSeq[e.File] = e.Seq
			chainErr[e.File] = e.Problem
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var env cert.Envelope
		if json.Unmarshal(b, &env) != nil || len(env.Payload) == 0 {
			continue
		}
		var p cert.Payload
		if json.Unmarshal(env.Payload, &p) != nil {
			continue
		}
		rw := row{File: f, Kind: p.Kind, Created: p.Created, Result: p.Result, Standard: p.Standard, Operator: p.Operator, Customer: p.Customer}
		if p.Device != nil {
			rw.Device, rw.Serial = p.Device.Model, p.Device.Serial
			rw.HPA, rw.DCO = p.Device.HPA, p.Device.DCO
			if b, a := p.Device.SmartBefore, p.Device.SmartAfter; b != nil && a != nil {
				rw.Smart = fmt.Sprintf("%s → %s (defekte Sektoren %d/%d → %d/%d)", b.Health, a.Health, b.Reallocated, b.Pending, a.Reallocated, a.Pending)
			} else if p.Device.SmartHealth != "" {
				rw.Smart = p.Device.SmartHealth
			}
		}
		for _, kv := range p.Summary {
			if kv.K == "Statistische Konfidenz" {
				rw.Confidence = kv.V
			}
		}
		if c := p.Compliance; c != nil && c.Level != "" {
			rw.Level = c.Level
			if c.Technique != "" {
				rw.Level += " – " + c.Technique
			}
		}
		if inf, err := checkTimestamp(f, ""); err != nil {
			rw.Timestamp, rw.TSBad = err.Error(), true
		} else if inf != nil {
			rw.Timestamp = inf.Time.Format("02.01.2006 15:04:05") + " UTC · " + inf.Signer
		}
		rw.Seq = chainSeq[f]
		rw.ChainErr = chainErr[f]
		if _, _, err := cert.Verify(f, ""); err == nil {
			rw.Valid = true
		}
		if h := strings.TrimSuffix(f, ".json") + ".html"; fileExistsApp(h) {
			rw.HTML = h
		}
		if pf := strings.TrimSuffix(f, ".json") + ".pdf"; fileExistsApp(pf) {
			rw.PDF = pf
		}
		out = append(out, rw)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	writeJSON(w, map[string]interface{}{"dir": dir, "certs": out, "chainIntact": chainIntact, "chainLen": chainLen})
}

func fileExistsApp(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// certFile liefert eine Zertifikatsdatei (nur .pdf/.html/.json/.txt) – und nur aus dem
// Standard-Zertifikatsordner oder einem Ordner, den die Oberfläche zuvor über /api/certs
// gelistet hat. Verknüpfungen werden aufgelöst, bevor geprüft wird; nur normale Dateien.
// HTML läuft in einer Sandbox ohne Skripte (eigener Ursprung): eine untergeschobene Seite
// kann so weder die Oberfläche noch ihren Zugangsschlüssel erreichen.
// Mit ?download=1 (bei PDF immer) wird die Datei zum Herunterladen angeboten.
func (s *guiServer) certFile(w http.ResponseWriter, r *http.Request) {
	p := filepath.Clean(r.URL.Query().Get("path"))
	ext := strings.ToLower(filepath.Ext(p))
	ct := map[string]string{".pdf": "application/pdf", ".html": "text/html; charset=utf-8", ".json": "application/json", ".txt": "text/plain; charset=utf-8"}[ext]
	if ct == "" || !strings.Contains(strings.ToLower(filepath.Base(p)), "zertifikat") || !s.inCertDir(p) {
		http.Error(w, "nicht erlaubt", 403)
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	// PDF immer als Download; andere Formate auf Wunsch (?download=1).
	if ext == ".pdf" || r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(p)+`"`)
	}
	w.Write(b)
}

// realDir: absoluter Ordner mit aufgelösten Verknüpfungen ("" wenn es ihn nicht gibt).
func realDir(d string) string {
	a, err := filepath.Abs(d)
	if err != nil {
		return ""
	}
	r, err := filepath.EvalSymlinks(a)
	if err != nil {
		return ""
	}
	return r
}

// inCertDir: p ist eine normale Datei direkt in einem erlaubten Zertifikatsordner.
func (s *guiServer) inCertDir(p string) bool {
	a, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false
	}
	if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
		return false
	}
	dir := filepath.Dir(real)
	_, def, _ := defaultDirs()
	if dir == realDir(def) {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.certDirs[dir]
}

// datamapHTML liefert die Karte eines fertigen Datenkarten-Auftrags – nur die Datei, die dieser
// Auftrag selbst geschrieben hat (Pfad aus seinen Argumenten), keine beliebigen Dateien.
func (s *guiServer) datamapHTML(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	j.mu.Lock()
	args, done, code := append([]string(nil), j.Args...), j.Done, j.Code
	j.mu.Unlock()
	path := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--html" {
			path = args[i+1]
		}
	}
	// Nur nach erfolgreichem Ende: dann hat dieser Auftrag die Datei eben selbst geschrieben.
	if len(args) == 0 || args[0] != "datamap" || !done || code != 0 || path == "" {
		http.Error(w, "keine Datenkarte", 404)
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Nur in der eigenen Oberfläche einbettbar (Auftragsansicht), sonst wie überall gesperrt.
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'self'")
	w.Write(b)
}

// updateCheck fragt die Update-Quelle ab und meldet, ob eine neuere Version vorliegt.
// Die Prüfung läuft nur auf Anfrage (Knopf in der Oberfläche), nie von selbst.
func (s *guiServer) updateCheck(w http.ResponseWriter, r *http.Request) {
	info, err := checkUpdate("")
	if err != nil {
		writeJSON(w, map[string]interface{}{"error": err.Error(), "current": fpt.Version})
		return
	}
	writeJSON(w, info)
}

// guiResumeEnv übergibt beim Neustart nach dem Aktualisieren Adresse, Zugangsschlüssel und
// Arbeitsordner (durch Tabulator getrennt) an die neue Fassung.
const guiResumeEnv = "FPT_GUI_RESUME"

var guiResumeTmp string

// listenRetry: Nach einem Neustart kann die alte Fassung den Port noch kurz belegen (Windows).
func listenRetry(addr string, retry bool) (net.Listener, error) {
	deadline := time.Now().Add(15 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil || !retry || time.Now().After(deadline) {
			return ln, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// restartH startet die Oberfläche mit der (eben aktualisierten) Programmdatei neu.
func (s *guiServer) restartH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if s.restart == nil {
		writeJSON(w, map[string]string{"error": ui.T("Neustart hier nicht möglich – fpt bitte von Hand neu starten.")})
		return
	}
	if n := s.activeJobs(); n > 0 {
		writeJSON(w, map[string]string{"error": fmt.Sprintf(ui.T("Es läuft noch %d Auftrag – Neustart danach."), n)})
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if err := s.restart(); err != nil {
			ui.Warn("Neustart fehlgeschlagen: %v", err)
		}
	}()
}

// randHex: n Zufallsbytes als Hex (Nonce für die CSP).
func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tokenEqual vergleicht Zugangsschlüssel in konstanter Zeit (keine Rückschlüsse über die Antwortzeit).
func tokenEqual(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
