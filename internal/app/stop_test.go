package app

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// „Anhalten“ in der Oberfläche muss auf jedem System geordnet wirken: Der Auftrag merkt es selbst und sichert seinen
// Stand zum Fortsetzen. (Unter Windows wurde er früher hart beendet.)
func TestGUIStopIsOrderly(t *testing.T) {
	t.Setenv("FPT_TEST_MAIN", "1")
	dir := t.TempDir()
	img, certs := filepath.Join(dir, "ziel.img"), filepath.Join(dir, "zert")
	if err := os.WriteFile(img, make([]byte, 64<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"Knopf", "Fenster zu"} {
		s := &guiServer{jobs: map[string]*job{}, quit: make(chan struct{}), rights: "alles", tmp: dir}
		w := httptest.NewRecorder()
		s.run(w, httptest.NewRequest("POST", "/api/run", strings.NewReader(
			`{"args":["wipe","`+filepath.ToSlash(img)+`","--method","gutmann","--cert-dir","`+filepath.ToSlash(certs)+`"]}`)))
		if w.Code != 200 || len(s.jobs) != 1 {
			t.Fatalf("Start: %d %s", w.Code, w.Body)
		}
		j := s.jobs[s.order[0]]
		running := func() bool { j.mu.Lock(); defer j.mu.Unlock(); return len(j.Progress) > 0 || j.Done }
		for end := time.Now().Add(30 * time.Second); !running() && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
		if how == "Knopf" {
			w = httptest.NewRecorder()
			s.stop(w, httptest.NewRequest("POST", "/api/stop?id="+j.ID, nil))
			if w.Code != 200 {
				t.Fatalf("Anhalten: %d %s", w.Code, w.Body)
			}
			for end := time.Now().Add(30 * time.Second); !j.isDone() && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
		} else {
			s.stopAll(30 * time.Second)
		}
		out := strings.Join(j.lines, "\n")
		if !j.isDone() || j.Code == 0 || !strings.Contains(out, "Abbruch angefordert") {
			t.Fatalf("%s: fertig=%v Code=%d\n%s", how, j.isDone(), j.Code, out)
		}
		if st, _ := filepath.Glob(filepath.Join(certs, ".fpt-wipe-*.state")); len(st) != 1 {
			t.Fatalf("%s: kein Zwischenstand zum Fortsetzen %v\n%s", how, st, out)
		}
		os.RemoveAll(certs)
	}
}

func TestStopFromPipe(t *testing.T) {
	defer func() { Stop = 0 }()
	r, w := io.Pipe()
	code := make(chan int, 1)
	done := make(chan struct{})
	Stop = 0
	go func() { stopFromPipe(r, func(c int) { code <- c }); close(done) }()
	w.Write([]byte{1})
	w.Write([]byte{1}) // Doppelklick: noch nicht erzwingen
	for i := 0; !stopped() && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !stopped() || len(code) > 0 {
		t.Errorf("angehalten=%v, erzwungen=%v", stopped(), len(code) > 0)
	}
	time.Sleep(stopForceAfter + 100*time.Millisecond)
	w.Write([]byte{1})
	select {
	case c := <-code:
		if c != 130 {
			t.Errorf("Code %d", c)
		}
	case <-time.After(5 * time.Second):
		t.Error("zweites Anhalten erzwingt nichts")
	}
	w.Close()
	<-done

	Stop = 0 // Oberfläche weg: ebenfalls anhalten
	r, w = io.Pipe()
	w.Close()
	stopFromPipe(r, func(int) { t.Error("hart beendet") })
	if !stopped() {
		t.Error("Leitung zu, Auftrag läuft weiter")
	}
}
