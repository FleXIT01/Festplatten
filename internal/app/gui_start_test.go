package app

import (
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/ui"
)

// Die Dateien der Oberfläche: komprimiert für den Browser, unkomprimiert für alle anderen, und beim zweiten Mal
// reicht „unverändert“.
func TestServeStatic(t *testing.T) {
	get := func(path string, h map[string]string) *http.Response {
		r := httptest.NewRequest("GET", path, nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		serveStatic(w, r)
		return w.Result()
	}
	want, _ := webFiles.ReadFile("web/app.js")
	plain := get("/static/app.js", nil)
	b, _ := io.ReadAll(plain.Body)
	if string(b) != string(want) || plain.Header.Get("Content-Encoding") != "" {
		t.Errorf("unkomprimiert: %d statt %d Bytes (%s)", len(b), len(want), plain.Header.Get("Content-Encoding"))
	}
	if ct := plain.Header.Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("Typ %q", ct)
	}
	z := get("/static/app.js", map[string]string{"Accept-Encoding": "gzip, br"})
	if z.Header.Get("Content-Encoding") != "gzip" {
		t.Fatal("nicht komprimiert")
	}
	zr, err := gzip.NewReader(z.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ = io.ReadAll(zr); string(b) != string(want) {
		t.Error("komprimiert: anderer Inhalt")
	}
	if c := get("/static/app.js", map[string]string{"If-None-Match": plain.Header.Get("ETag")}).StatusCode; c != http.StatusNotModified {
		t.Errorf("zweites Laden: %d", c)
	}
	if png := get("/static/icon.png", map[string]string{"Accept-Encoding": "gzip"}); png.Header.Get("Content-Encoding") != "" || png.Header.Get("Content-Type") != "image/png" {
		t.Errorf("Bild: %v", png.Header)
	}
	for _, p := range []string{"/static/", "/static/gibtsnicht.js", "/static/../gui.go"} {
		if c := get(p, nil).StatusCode; c != http.StatusNotFound {
			t.Errorf("%s: %d statt 404", p, c)
		}
	}
}

func testWindow(t *testing.T, opens *int, end chan struct{}) *guiWindow {
	t.Helper()
	old := openWindow
	t.Cleanup(func() { openWindow = old })
	openWindow = func(string, string) (func(), error) {
		*opens++
		return func() { <-end }, nil
	}
	return &guiWindow{s: &guiServer{jobs: map[string]*job{}, quit: make(chan struct{})}, started: time.Now()}
}

func ended(w *guiWindow, d time.Duration) bool {
	done := make(chan struct{})
	go func() { w.wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		close(w.s.quit) // Goroutine nicht zurücklassen
		<-done
		return false
	}
}

// Eigenes Fenster nach längerer Zeit geschlossen: fpt ist fertig.
func TestWindowClosed(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{})
	w.opened = time.Now().Add(-time.Minute)
	w.s.byeAt.Store(time.Now().UnixMilli())
	close(end)
	if !ended(w, 6*time.Second) || n != 1 {
		t.Errorf("läuft weiter (%d Fenster)", n)
	}
}

// Läuft noch ein Auftrag, kommt das Fenster wieder.
func TestWindowClosedWithJob(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{})
	w.s.jobs["1"] = &job{}
	w.opened = time.Now().Add(-time.Minute)
	w.s.byeAt.Store(time.Now().UnixMilli())
	close(end)
	if ended(w, 4500*time.Millisecond) || n != 2 {
		t.Errorf("Fenster %d-mal geöffnet, erwartet 2", n)
	}
}

// Der Fensterprozess endet nach längerer Zeit, die Seite fragt aber weiter an (Browser hat sich neu gestartet): fpt
// bleibt. Erst wenn sie verstummt, ist Schluss, auch ohne Abmeldung.
func TestWindowProcessEndsPageLives(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{})
	w.opened = time.Now().Add(-time.Minute)
	w.s.beats = 3
	stop := make(chan struct{})
	quiet := make(chan struct{})
	go func() {
		defer close(quiet)
		for {
			w.s.lastReq.Store(time.Now().UnixMilli())
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	close(end)
	if ended(w, 12*time.Second) || n != 1 {
		t.Fatalf("beendet, obwohl die Seite lebt (%d Fenster)", n)
	}
	close(stop)
	<-quiet
	w.s.quit = make(chan struct{})
	w.handoffAt = time.Now().Add(-9 * time.Second).UnixMilli()
	w.s.lastReq.Store(w.handoffAt)
	if !ended(w, 5*time.Second) {
		t.Error("Seite verstummt, fpt läuft weiter")
	}
}

// Übergeben (Prozess endet sofort, die Seite lebt): fpt läuft weiter, bis die Seite sich abmeldet.
func TestWindowHandedOff(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{})
	close(end)
	if ended(w, 2500*time.Millisecond) {
		t.Fatal("beendet, obwohl das Fenster nur übergeben wurde")
	}
	w.s.quit = make(chan struct{})
	w.s.byeAt.Store(time.Now().Add(-10 * time.Second).UnixMilli())
	w.s.lastBeat.Store(time.Now().Add(-11 * time.Second).UnixMilli())
	if !ended(w, 5*time.Second) || n != 1 {
		t.Errorf("Seite geschlossen, fpt läuft weiter (%d Fenster)", n)
	}
}

// Übergeben, Auftrag läuft und nur die Lebenszeichen fehlen (Rechner schlief): kein zweites Fenster.
func TestWindowHandedOffAsleep(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{})
	w.handedOff, w.done = true, nil
	w.s.jobs["1"] = &job{}
	w.s.beats = 5
	w.s.lastBeat.Store(time.Now().Add(-10 * time.Minute).UnixMilli())
	if ended(w, 2500*time.Millisecond) || n != 1 {
		t.Errorf("Fenster %d-mal geöffnet, erwartet 1", n)
	}
	close(end)
}

// Ohne Fenster (--no-window, --remote) endet fpt nicht von selbst.
func TestWindowNone(t *testing.T) {
	n, end := 0, make(chan struct{})
	w := testWindow(t, &n, end)
	w.show(&guiOptions{noWindow: true})
	w.started = time.Now().Add(-time.Hour)
	if closed, _ := w.pageClosed(time.Now()); closed || n != 0 {
		t.Errorf("geschlossen=%v, %d Fenster", closed, n)
	}
	openWindow = func(string, string) (func(), error) { return nil, errors.New("kein Browser") }
	if w.open() || w.own {
		t.Error("ohne passenden Browser als eigenes Fenster gezählt")
	}
}

// Jede Skriptdatei der Oberfläche ist in index.html eingebunden, app.js (startet die Oberfläche) als letzte.
// Ob die Reihenfolge stimmt, prüft der Browser-Test.
func TestIndexScripts(t *testing.T) {
	index, _ := webFiles.ReadFile("web/index.html")
	files, _ := webFiles.ReadDir("web")
	last := -1
	for _, f := range files {
		n := f.Name()
		if !strings.HasSuffix(n, ".js") || strings.HasPrefix(n, "i18n-") {
			continue
		}
		i := strings.Index(string(index), `<script src="/static/`+n+`">`)
		if i < 0 {
			t.Errorf("%s fehlt in index.html", n)
		}
		if n == "app.js" {
			last = i
		}
	}
	if last < 0 || strings.Contains(string(index[last+10:]), "<script src=") {
		t.Error("app.js muss als Letztes geladen werden")
	}
}

// Nach der Passwortabfrage läuft fpt als Administrator neu. Die Sprache muss dabei erhalten bleiben.
func TestElevatedArgsBehaeltSprache(t *testing.T) {
	alt := ui.Lang
	defer ui.SetLang(alt)
	for _, l := range []string{"de", "en", "pl"} {
		ui.SetLang(l)
		got := strings.Join(elevatedArgs([]string{"--port", "0"}), " ")
		if got != "--lang "+l+" gui --port 0" {
			t.Errorf("%s: %q", l, got)
		}
	}
}
