package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// Start der Oberfläche: Rechte, Adresse, Fenster – und erkennen, wann sie wieder zu ist.

type guiOptions struct {
	port      int
	noWindow  bool // nur Adresse ausgeben
	browser   bool // Standardbrowser statt eigenem Fenster
	deskEnv   string
	remote    bool
	listen    string
	rights    string
	resumedAt *guiResume // Neustart nach dem Aktualisieren
}

// guiResume: dieselbe Adresse, derselbe Zugangsschlüssel und derselbe Arbeitsordner (Profil des offenen
// Fensters) wie vor dem Neustart – das Fenster lädt nur neu.
type guiResume struct{ addr, token, tmp string }

func takeGUIResume() *guiResume {
	v := os.Getenv(guiResumeEnv)
	if v == "" {
		return nil
	}
	os.Unsetenv(guiResumeEnv)
	f := strings.Split(v, "\t")
	if len(f) != 3 || f[0] == "" || f[1] == "" {
		return nil
	}
	_ = os.MkdirAll(f[2], 0o700)
	return &guiResume{f[0], f[1], f[2]}
}

func cmdGUI(args []string) error {
	o, err := parseGUI(args)
	if err != nil {
		return err
	}
	keepRunning(!o.noWindow)
	if o.deskEnv != "" && isAdmin() {
		applyDesktopEnv(o.deskEnv)
	}
	// ohne Administratorrechte: mit der Passwortabfrage des Systems neu starten
	// (Windows: UAC, macOS: Administratordialog, Linux: pkexec); abgelehnt → eingeschränkt weiter
	if !isAdmin() && !o.noWindow && os.Getenv("FPT_NO_ELEVATE") == "" {
		if relaunchElevated(elevatedArgs(args)) {
			return nil // erhöhte Instanz übernimmt
		}
	}
	cleanupOldExe()
	exePath, _ := selfExe() // vor einem Aktualisieren festhalten: danach liegt dort die neue Fassung
	if !o.remote {
		o.resumedAt = takeGUIResume()
	}
	s, ln, url, err := newGUIServer(o)
	if err != nil {
		return err
	}
	defer os.RemoveAll(s.tmp)
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	if !o.remote && exePath != "" {
		s.restart = func() error {
			env := append(os.Environ(), guiResumeEnv+"="+s.host+"\t"+s.token+"\t"+s.tmp, "FPT_NO_ELEVATE=1")
			return restartSelf(exePath, os.Args, env, func() { srv.Close() })
		}
	}
	if !o.remote {
		ui.OK("Oberfläche läuft: %s", url)
	}
	logGUIStart(o)
	w := &guiWindow{s: s, url: url, started: time.Now()}
	w.show(o)
	guiLog("Ende: %s", w.wait())
	return nil
}

func parseGUI(args []string) (*guiOptions, error) {
	o := &guiOptions{}
	fl := flags(find("gui"))
	fl.IntVar(&o.port, "port", 0, "Port (0 = zufällig)")
	fl.BoolVar(&o.noWindow, "no-window", false, "kein Fenster öffnen, nur Adresse ausgeben")
	noBrowser := fl.Bool("no-browser", false, "veraltet: wie --no-window")
	fl.BoolVar(&o.browser, "browser", false, "im normalen Standardbrowser statt im eigenen Fenster öffnen")
	fl.StringVar(&o.deskEnv, "desktop-env", "", "intern: Sitzungsumgebung nach Rechteanforderung")
	fl.BoolVar(&o.remote, "remote", false, "Fernbedienung: im Netz per HTTPS erreichbar, QR-Code für Handy/Laptop (z. B. im Live-System)")
	fl.StringVar(&o.listen, "listen", ":8444", "mit --remote: Adresse und Port")
	fl.StringVar(&o.rights, "rights", "alles", "Rechte der Oberfläche: lesen (nur ansehen/Diagnose), retten (zusätzlich Daten retten), alles (auch löschen)")
	if _, err := parse(fl, args); err != nil {
		return nil, err
	}
	if rightsLevels[o.rights] == 0 {
		return nil, fmt.Errorf("--rights: lesen, retten oder alles")
	}
	if o.remote {
		if err := remoteAllowed(); err != nil {
			return nil, err
		}
	}
	o.noWindow = o.noWindow || *noBrowser || o.remote
	return o, nil
}

// newGUIServer öffnet den Anschluss und liefert die Adresse samt Zugangsschlüssel.
func newGUIServer(o *guiOptions) (*guiServer, net.Listener, string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, nil, "", err
	}
	s := &guiServer{token: hex.EncodeToString(b), jobs: map[string]*job{}, quit: make(chan struct{}), rights: o.rights}
	addr := fmt.Sprintf("127.0.0.1:%d", o.port)
	if o.remote {
		addr = o.listen
	}
	if r := o.resumedAt; r != nil {
		addr, s.token, s.tmp = r.addr, r.token, r.tmp
	}
	if s.tmp == "" {
		var err error
		if s.tmp, err = os.MkdirTemp("", "fpt-gui-"); err != nil {
			return nil, nil, "", err
		}
	}
	s.restoreHistory()
	ln, err := listenRetry(addr, o.resumedAt != nil)
	if err != nil {
		os.RemoveAll(s.tmp)
		return nil, nil, "", err
	}
	s.host = ln.Addr().String()
	url := fmt.Sprintf("http://%s/?t=%s", s.host, s.token)
	if o.remote {
		if ln, url, err = s.startRemote(ln); err != nil {
			os.RemoveAll(s.tmp)
			return nil, nil, "", err
		}
	}
	return s, ln, url, nil
}

func (s *guiServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.hostOnly(s.index))
	mux.HandleFunc("/go/", s.hostOnly(s.externGo))
	mux.HandleFunc("/manifest.webmanifest", s.hostOnly(s.manifest))
	mux.HandleFunc("/static/", s.hostOnly(serveStatic))
	for p, h := range map[string]http.HandlerFunc{
		"/api/info": s.info, "/api/disks": s.disks, "/api/disk": s.diskDetail, "/api/methods": s.methods,
		"/api/browse": s.browse, "/api/run": s.run, "/api/jobs": s.listJobs, "/api/job": s.getJob, "/api/rescue-plan": s.rescuePlan, "/api/wipe-plan": s.wipePlanLines,
		"/api/rescue-map":   s.rescueMap,
		"/api/rescue-image": s.rescueImage, "/api/rescue-affected": s.rescueAffected,
		"/api/stream": s.stream, "/api/stop": s.stop, "/api/forget": s.forget, "/api/tempfile": s.tempFile, "/api/preview": s.preview,
		"/api/certs": s.certs, "/api/certfile": s.certFile, "/api/heartbeat": s.heartbeat, "/api/bye": s.bye, "/api/sleep": s.sleep, "/api/quit": s.quitH,
		"/api/datamap": s.datamapHTML, "/api/update": s.updateCheck, "/api/certsave": s.certSave, "/api/open": s.openPath, "/api/extern": s.externOpen, "/api/report": s.report, "/api/reports": s.reports, "/api/workcert": s.workCertH, "/api/restart": s.restartH,
		"/api/case": s.caseH, "/api/prefs": s.prefsH, "/api/browser": s.browserH, "/api/power": s.powerH, "/api/support": s.supportH, "/api/part-plan": s.partPlan,
		"/api/usage": s.usage, "/api/disk-mark": s.diskMark, "/api/smart-changes": s.smartChangesH, "/api/umbau-open": s.umbauOpen, "/api/smart-history": s.smartHistory,
	} {
		mux.HandleFunc(p, s.auth(h))
	}
	if os.Getenv("FPT_GUI_DEBUG") == "" {
		return mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // Fehlersuche: jede Anfrage (ohne Zugangsschlüssel)
		fmt.Fprintf(os.Stderr, "gui: %s %s (Host %s)\n", r.Method, r.URL.Path, r.Host)
		mux.ServeHTTP(w, r)
	})
}

// guiWindow ist das Fenster der Oberfläche. Ein eigenes (own) ist zu, wenn sein Prozess endet. Beim Standardbrowser
// und bei einem übergebenen Fenster (handedOff) entscheiden die Lebenszeichen der Seite.
//
// Übergeben heißt: Der gestartete Browser-Prozess hat sich gleich wieder beendet und das Fenster einem anderen
// Prozess überlassen. Edge tut das unter Windows immer, wenn fpt mit Administratorrechten läuft: Es startet sich
// über den Explorer ohne Administratorrechte neu, und der von fpt gestartete Prozess endet sofort.
type guiWindow struct {
	s         *guiServer
	url       string
	started   time.Time // Start der Oberfläche
	none      bool      // kein Fenster (--no-window, --remote): läuft bis Strg+C
	own       bool
	opened    time.Time
	done      chan struct{} // Prozess des eigenen Fensters beendet
	handedOff bool
	handoffAt int64 // Prozessende bei der Übergabe; 0 = die Seite hatte sich da noch nie gemeldet
	checked   int64 // letzte Prüfung in Unix-Millisekunden, siehe woke
}

func (w *guiWindow) show(o *guiOptions) {
	w.s.lastBeat.Store(w.started.UnixMilli())
	w.none = o.noWindow
	switch {
	case o.resumedAt != nil:
		ui.Info("Neu gestartet nach dem Aktualisieren – das offene Fenster lädt neu.")
	case o.remote:
	case o.noWindow:
		ui.Info("Nur von diesem Rechner erreichbar. Beenden mit Strg+C.")
	case o.browser:
		openBrowser(w.url)
	default:
		if !w.open() {
			ui.Info("Kein App-fähiger Browser (Edge/Chrome/Chromium/Brave) gefunden – öffne den Standardbrowser.")
			openBrowser(w.url)
		}
	}
}

// openWindow ist austauschbar für Tests.
var openWindow = func(url, tmp string) (wait func(), err error) {
	c, err := openAppWindow(url, tmp)
	if err != nil {
		return nil, err
	}
	return func() { _ = c.Wait() }, nil
}

func (w *guiWindow) open() bool {
	wait, err := openWindow(w.url, w.s.tmp)
	w.own, w.handedOff, w.handoffAt, w.opened = err == nil, false, 0, time.Now()
	w.done = nil // schließt nie
	if err != nil {
		return false
	}
	done := make(chan struct{})
	w.done = done
	go func() { wait(); close(done) }()
	return true
}

// reopen: Fenster geschlossen, aber Aufträge laufen.
func (w *guiWindow) reopen() {
	guiLog("Fenster zu, %d Aufträge laufen: neues Fenster", w.s.activeJobs())
	ui.Warn("Fenster geschlossen, aber es laufen noch Aufträge – öffne es erneut.")
	w.s.byeAt.Store(0)
	w.s.lastBeat.Store(time.Now().UnixMilli())
	if !w.open() {
		openBrowser(w.url)
	}
}

// wait kehrt zurück, wenn die Oberfläche beendet ist, und nennt den Grund.
func (w *guiWindow) wait() string {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-w.s.quit:
			w.s.stopAll(30 * time.Second)
			return "in der Oberfläche beendet"
		case <-w.done:
			// Der Prozess ist weg, das Fenster nicht unbedingt: gleich nach dem Start übergeben, oder der Browser hat
			// sich später neu gestartet. Ob es noch da ist, zeigen die Anfragen der Seite (closedEarly).
			w.handedOff, w.done = true, nil
			if atomic.LoadInt32(&w.s.beats) > 0 || time.Since(w.opened) >= windowHandoffTime {
				w.handoffAt = time.Now().UnixMilli()
			}
			guiLog("Fensterprozess beendet nach %s", time.Since(w.opened).Round(time.Second))
		case <-tick.C:
			if stopped() {
				w.s.stopAll(30 * time.Second)
				return "vom System oder mit Strg+C beendet"
			}
			closed, sure := w.pageClosed(time.Now())
			if !closed {
				continue
			}
			if w.s.activeJobs() == 0 {
				return "Fenster geschlossen"
			}
			if w.handedOff && sure {
				w.reopen()
			}
		}
	}
}

// pageClosed: Standardbrowser oder übergebenes Fenster ist an den fehlenden Lebenszeichen als geschlossen erkannt.
// sure: Die Seite wurde wirklich geschlossen – sonst schläft vielleicht nur der Rechner oder der Browser.
func (w *guiWindow) pageClosed(now time.Time) (closed, sure bool) {
	w.woke(now)
	if w.none || (w.own && !w.handedOff) {
		return false, false
	}
	beat, bye, sleeping := w.s.lastBeat.Load(), w.s.byeAt.Load(), w.s.sleeping()
	if w.handedOff && !sleeping && closedEarly(now, w.handoffAt, w.s.lastReq.Load()) {
		return true, true
	}
	if w.handoffAt > 0 && bye >= beat && now.UnixMilli()-w.handoffAt >= 2000 && w.s.lastReq.Load() <= bye+1000 {
		return true, true // Prozess weg und die Seite hat sich abgemeldet
	}
	wait := beatTimeout
	if sleeping {
		wait = sleepTimeout
	}
	return pageGone(now, w.started, beat, bye, atomic.LoadInt32(&w.s.beats), wait), bye >= beat
}

// sleepJump: Geprüft wird jede Sekunde. Liegt zwischen zwei Prüfungen so viel Zeit, hat der Rechner geschlafen.
const sleepJump = 10 * time.Second

// woke erkennt den Standby und gibt der Seite danach wieder die volle Zeit, sich zu melden – sonst beendete sich
// fpt beim Aufwachen, bevor die Seite wieder an der Reihe ist. Verglichen wird die Uhrzeit (Millisekunden seit
// 1970): Gos interne Uhr steht unter Linux im Standby. Eine schon eingegangene Abmeldung gilt weiter.
func (w *guiWindow) woke(now time.Time) {
	n, sleeping := now.UnixMilli(), w.s.sleeping()
	slept := w.checked > 0 && n-w.checked > sleepJump.Milliseconds()
	w.checked = n
	if !slept {
		return
	}
	w.started, w.handoffAt = now, 0
	if beat, bye := w.s.lastBeat.Load(), w.s.byeAt.Load(); bye == 0 || bye < beat {
		w.s.lastBeat.Store(n)
		if sleeping { // das Fenster schläft weiter: es behält auch seine lange Zeit
			w.s.sleepAt.Store(n)
		}
	}
}

// Ohne Lebenszeichen gilt die Seite nach beatTimeout als geschlossen. Hat sie vorher gemeldet, dass der Browser sie
// einschlafen lässt, erst nach sleepTimeout: Ein schlafendes Fenster, das zugemacht wird, meldet sich nicht mehr ab.
const (
	beatTimeout  = 3 * time.Minute
	sleepTimeout = 4 * time.Hour
)

// windowHandoffTime: Endet der Browser-Prozess so schnell nach dem Start, hat er das Fenster übergeben (siehe
// guiWindow) und wurde nicht vom Benutzer geschlossen.
const windowHandoffTime = 20 * time.Second

// pageGone entscheidet anhand der Lebenszeichen, ob die Oberfläche geschlossen wurde (alle Zeiten in
// Unix-Millisekunden): Die Seite meldet beim Verlassen „bye“ – kommt danach binnen 8 Sekunden kein
// Lebenszeichen (das wäre ein Neuladen), ist sie zu. Ohne „bye“ (Absturz, Browser beendet) nach
// wait ohne Lebenszeichen; hat sich nie eine Seite gemeldet, nach 2 Minuten.
func pageGone(now, start time.Time, lastBeat, byeAt int64, beats int32, wait time.Duration) bool {
	n := now.UnixMilli()
	switch {
	case byeAt > 0 && byeAt >= lastBeat && n-byeAt >= 8000:
		return true
	case beats > 0 && n-lastBeat > wait.Milliseconds():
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

// elevatedArgs: Aufruf für den Neustart mit Administratorrechten. Die Sprache geht ausdrücklich mit, denn als
// Administrator gelten andere Einstellungen (macOS: root hat keine Region) – sonst wäre die Oberfläche deutsch.
func elevatedArgs(args []string) []string {
	return append([]string{"--lang", ui.Lang, "gui"}, args...)
}
