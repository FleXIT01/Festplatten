package app

import (
	"errors"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// lostDrive: an den Stellen, die bad nennt, lässt sich nichts lesen.
type lostDrive struct {
	*testutil.MemDisk
	bad func(off int64) bool
}

func (d *lostDrive) ReadAt(p []byte, off int64) (int, error) {
	if d.bad(off) {
		return 0, errors.New("input/output error")
	}
	return d.MemDisk.ReadAt(p, off)
}

func (d *lostDrive) WriteAt([]byte, int64) (int, error) {
	panic("der Laufwerks-Check darf nicht schreiben")
}

func (d *lostDrive) IsFile() bool { return false } // ein Laufwerk, keine Image-Datei

// captureOutput sammelt, was fpt beim Ausführen von f schreibt.
func captureOutput(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, quiet := os.Stdout, os.Stderr, ui.Quiet
	os.Stdout, os.Stderr, ui.Quiet = w, w, false
	out := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		out <- string(b)
	}()
	defer func() { os.Stdout, os.Stderr, ui.Quiet = stdout, stderr, quiet }()
	f()
	w.Close()
	return <-out
}

// Ein gefälschter Stick (ab einer Grenze ist nichts mehr da) heißt „Verdacht“; ein echter und ein defekter nicht.
func TestCheckFakeCapacity(t *testing.T) {
	const size = int64(128 << 20)
	stick := &disk.Info{Path: "/dev/sdk", Transport: "usb", Removable: true, Size: size}
	for name, c := range map[string]struct {
		bad     func(int64) bool
		inf     *disk.Info
		suspect bool
		verdict string
		advice  string // "" = kein Hinweis auf den Fälschungstest
	}{
		"gefälscht": {func(o int64) bool { return o >= size/3 }, stick, true, checkReplace, "liest nur. Sicherheit"},
		"echt":      {func(int64) bool { return false }, stick, false, checkGood, "nicht jede Fälschung"},
		"defekt":    {func(o int64) bool { return o > size/3 && o < size/2 }, stick, false, checkReplace, ""},
		"eingebaute Platte, hinten tot": {func(o int64) bool { return o >= size/3 },
			&disk.Info{Path: "/dev/sda", Transport: "sata", RotationalKnown: true, Rotational: true, Size: size}, false, checkReplace, ""},
	} {
		d := &lostDrive{testutil.NewMemDisk(size), c.bad}
		var r *checkResult
		var err error
		out := captureOutput(t, func() {
			if r, err = runCheck(d, c.inf); err == nil {
				printCheck(r, c.inf)
			}
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if r.SuspectFake != c.suspect || r.Verdict != c.verdict {
			t.Errorf("%s: Verdacht %v, Urteil %s\n%s", name, r.SuspectFake, r.Verdict, out)
		}
		if c.advice == "" && strings.Contains(out, "fpt fakecheck") || !strings.Contains(out, c.advice) {
			t.Errorf("%s: Hinweis\n%s", name, out)
		}
		e := checkError(r)
		if c.suspect && (e == nil || !strings.Contains(e.Error(), "VERDACHT") || !strings.Contains(e.Error(), "sofort sichern")) {
			t.Errorf("%s: Urteilszeile %v", name, e)
		}
		if !c.suspect && errors.Is(e, errSuspectFake) {
			t.Errorf("%s: Verdacht gemeldet", name)
		}
	}
}

// Die Oberfläche erkennt die Sätze des Checks in allen Sprachen – und nur sie.
func TestNextRecognisesCheckAdvice(t *testing.T) {
	js, err := os.ReadFile("web/next.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const FAKE_ADVICE = /(.*)/;`).FindSubmatch(js)
	if m == nil {
		t.Fatal("FAKE_ADVICE fehlt")
	}
	re := regexp.MustCompile(string(m[1]))
	defer ui.SetLang(ui.Lang)
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "pl"} {
		ui.SetLang(lang)
		for _, s := range []string{"Der Laufwerks-Check liest nur. Sicherheit gibt erst der Fälschungstest: fpt fakecheck %s",
			"Der Laufwerks-Check liest nur und erkennt nicht jede Fälschung. Sicherheit gibt erst der Fälschungstest: fpt fakecheck %s"} {
			if !re.MatchString(ui.Tf(s, "/dev/sdk")) {
				t.Errorf("%s: nicht erkannt: %s", lang, ui.Tf(s, "/dev/sdk"))
			}
		}
		if other := fakeHint("check", "x", func(string) *disk.Info { return &disk.Info{Removable: true} }); re.MatchString(other) {
			t.Errorf("%s: allgemeiner Hinweis erkannt: %s", lang, other)
		}
		// Auch den Bericht findet die Oberfläche in jeder Sprache
		rm := regexp.MustCompile(`const FAKE_REPORT = /(.*)/;`).FindSubmatch(js)
		report := regexp.MustCompile(strings.ReplaceAll(string(rm[1]), `\/`, `/`))
		p := `C:\Users\A B\Documents\fpt-Zertifikate\fpt-kapazitaetsbericht-20260101-101010-X1.pdf`
		if got := report.FindStringSubmatch("» " + ui.Tf("Bericht für den Händler gespeichert: %s", p)); got == nil || got[1] != p {
			t.Errorf("%s: Bericht nicht erkannt: %q", lang, got)
		}
	}
}

// Nach „Fälschung/Defekt“ liegt ein Bericht da: nie über einen vorhandenen, nie als Zertifikat gezählt.
func TestCapacityReport(t *testing.T) {
	t.Setenv("FPT_SIM", "1")
	old, yes := probeRaw, ui.AssumeYes
	defer func() { probeRaw, ui.AssumeYes = old, yes }()
	ui.AssumeYes = true
	fake := &diag.FakeResult{Claimed: 4 << 40, Real: 32 << 30, Fake: true, FirstBad: 32 << 30}
	probeRaw = func(disk.Device) (*diag.FakeResult, error) { r := *fake; return &r, nil }
	dir := filepath.Join(t.TempDir(), "zertifikate")

	var out string
	for i := 0; i < 2; i++ {
		var err error
		out = captureOutput(t, func() { err = cmdFake([]string{"--cert-dir", dir, "sim:ata:stick"}) })
		if err == nil || !strings.Contains(err.Error(), "nicht bestanden") {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("zwei Berichte erwartet: %v %v\n%s", files, err, out)
	}
	for _, f := range files {
		if !isCapacityReport(f) || strings.Contains(strings.ToLower(filepath.Base(f)), "zertifikat") {
			t.Errorf("Name: %s", f)
		}
	}
	if found, err := collectCerts([]string{dir}); err == nil {
		t.Errorf("als Zertifikat gezählt: %v", found)
	}
	// Die Oberfläche darf ihn öffnen
	s := &guiServer{certDirs: map[string]bool{realDir(dir): true}}
	w := httptest.NewRecorder()
	s.certFile(w, httptest.NewRequest("GET", "/api/certfile?path="+url.QueryEscape(files[0]), nil))
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "%PDF") {
		t.Errorf("certFile: %d", w.Code)
	}

	// Lässt er sich nicht speichern, bleibt das Ergebnis stehen und es wird gesagt
	blocked := filepath.Join(t.TempDir(), "datei")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out = captureOutput(t, func() { err = cmdFake([]string{"--cert-dir", blocked, "sim:ata:stick"}) })
	if err == nil || !strings.Contains(err.Error(), "nicht bestanden") || !strings.Contains(out, "Echt:") || !strings.Contains(out, "nicht speichern") {
		t.Errorf("%v\n%s", err, out)
	}

	// Echt: kein Bericht
	fake = &diag.FakeResult{Claimed: 1 << 30, Real: 1 << 30, FirstBad: -1}
	empty := filepath.Join(t.TempDir(), "leer")
	captureOutput(t, func() { err = cmdFake([]string{"--cert-dir", empty, "sim:ata:stick"}) })
	if _, e := os.Stat(empty); err != nil || !os.IsNotExist(e) {
		t.Errorf("echt: %v, Ordner: %v", err, e)
	}
}

// Der Fälschungstest nennt die Laufwerksart so wie der Laufwerks-Check, auch wenn das System „dreht sich“ meldet (#32).
func TestFakeAndCheckNameSameKind(t *testing.T) {
	inf := &disk.Info{Path: "/dev/sdk", Transport: "usb", Removable: true, RotationalKnown: true, Rotational: true, Size: 1 << 30}
	cl, _ := classifyDrive(&lostDrive{MemDisk: testutil.NewMemDisk(1 << 20), bad: func(int64) bool { return false }}, inf)
	if cl.ID != "flash" {
		t.Fatalf("Art: %+v", cl)
	}
	if s := describeAs(inf, ui.T(cl.Name)); strings.Contains(s, "HDD") || !strings.Contains(s, "USB-Stick / Speicherkarte") {
		t.Error(s)
	}
	c := capacityData(&diag.FakeResult{Claimed: 4 << 40, Real: 1 << 30, Fake: true}, inf, ui.T(cl.Name))
	b := cert.RenderCapacityPDF(c)
	if len(b) < 500 || string(b[:4]) != "%PDF" {
		t.Error("kein PDF")
	}
}
