//go:build linux

package app

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// TestGUIHilfsprozess ist fpt selbst, gestartet von TestGUIOhneTerminal.
func TestGUIHilfsprozess(t *testing.T) {
	if os.Getenv("FPT_TEST_GUI") == "" {
		t.Skip("nur als Hilfsprozess")
	}
	installSignal()
	openWindow = func(string, string) (func(), error) { return func() { select {} }, nil }
	if err := cmdGUI(nil); err != nil {
		t.Fatal(err)
	}
}

// Terminal oder Startprogramm verschwindet, während die Oberfläche läuft: Die Ausgabe ist abgeschnitten, und es kommt
// ein SIGHUP. Beides darf sie nicht beenden, sonst brechen laufende Aufträge ab.
func TestGUIOhneTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	c := exec.Command(os.Args[0], "-test.run=TestGUIHilfsprozess")
	c.Env = append(os.Environ(), "FPT_TEST_GUI=1", "FPT_NO_ELEVATE=1", "FPT_LANG=de", "HOME="+home, "FPT_HISTORY="+filepath.Join(home, "v.jsonl"), "FPT_GUI_DEBUG=1")
	c.Stdout, c.Stderr = w, w
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	exited := make(chan struct{})
	go func() { _ = c.Wait(); close(exited) }()
	t.Cleanup(func() { _ = c.Process.Kill(); <-exited })
	var url string
	for sc := bufio.NewScanner(r); url == "" && sc.Scan(); {
		url = regexp.MustCompile(`http://\S+`).FindString(sc.Text())
	}
	r.Close()
	if url == "" {
		t.Fatal("keine Adresse")
	}
	if err := c.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	base, token, _ := strings.Cut(url, "/?t=")
	for i := 0; i < 12; i++ { // FPT_GUI_DEBUG: jede Anfrage schreibt in die abgeschnittene Ausgabe
		res, err := http.Get(base + "/api/jobs?t=" + token)
		if err != nil {
			t.Fatalf("Oberfläche weg nach %d Anfragen: %v", i, err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		time.Sleep(250 * time.Millisecond)
	}
	var log string
	_ = filepath.Walk(home, func(p string, _ os.FileInfo, _ error) error {
		if strings.HasSuffix(p, "oberflaeche.log") {
			b, _ := os.ReadFile(p)
			log = string(b)
		}
		return nil
	})
	if !strings.Contains(log, "Start fpt") || strings.Contains(log, token) {
		t.Errorf("Protokoll: %q", log)
	}
}

// Ein Programmfehler beim Lesen eines Laufwerks bleibt bei diesem Laufwerk.
func TestLaufwerkslisteProgrammfehler(t *testing.T) {
	t.Setenv("FPT_HISTORY", filepath.Join(t.TempDir(), "v.jsonl"))
	defer func(o func(string, bool) (disk.Device, error)) { openForList = o }(openForList)
	openForList = func(string, bool) (disk.Device, error) { panic("Unsinn vom Laufwerk") }
	row := readDiskRow(disk.Info{Path: "/test/0", Size: 1 << 30}, true)
	if b, _ := json.Marshal(row); !strings.Contains(string(b), "/test/0") {
		t.Errorf("Laufwerk fehlt: %s", b)
	}
	if l := guiLogTail(50); !strings.Contains(l, "Unsinn vom Laufwerk") {
		t.Errorf("nicht protokolliert: %q", l)
	}
}
