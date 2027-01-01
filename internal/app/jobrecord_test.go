package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

func recordsOn(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fpt-Berichte")
	t.Setenv("FPT_KEIN_BERICHT", "")
	t.Setenv("FPT_BERICHTE", dir)
	return dir
}

// Jeder Auftrag legt einen Bericht ab, auch ein gescheiterter; bloßes Nachsehen nicht.
func TestRecordEveryJob(t *testing.T) {
	dir := recordsOn(t)
	d := t.TempDir()
	src := filepath.Join(d, "Scheidung Huber.img")
	if err := os.WriteFile(src, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		args []string
		n    int // so viele Berichte liegen danach da
	}{
		{[]string{"image", "create", src, filepath.Join(d, "k.img")}, 1},
		{[]string{"clone", filepath.Join(d, "gibtsnicht.img"), filepath.Join(d, "x.img")}, 2},
		{[]string{"part", "show", src}, 2},
		{[]string{"list"}, 2},
		{[]string{"wipe", "--help"}, 2},
		{[]string{"wipe", "--list-methods"}, 2},
	} {
		if c.n == 2 && i > 1 && len(recordFiles(dir)) != 2 {
			t.Fatalf("vor %v: %d Berichte", c.args, len(recordFiles(dir)))
		}
		cmd := find(c.args[0])
		_ = safeRun(cmd, append([]string{}, c.args[1:]...))
		if got := recordFiles(dir); i < 2 && len(got) != c.n {
			t.Fatalf("%v: %d Berichte, erwartet %d", c.args, len(got), c.n)
		}
	}
	var ok, bad *jobRecord
	for _, f := range recordFiles(dir) {
		b, _ := os.ReadFile(f)
		for _, x := range []string{"Scheidung", "Huber", "gibtsnicht", d} {
			if strings.Contains(string(b), x) {
				t.Errorf("Bericht enthält %q:\n%s", x, b)
			}
		}
		r, err := loadRecord(f)
		if err != nil {
			t.Fatal(err)
		}
		if r.OK {
			ok = r
		} else {
			bad = r
		}
	}
	if ok == nil || bad == nil || ok.Name != "image" || bad.Name != "clone" || bad.Error == "" {
		t.Fatalf("gelungen %+v, gescheitert %+v", ok, bad)
	}
}

func TestRecordText(t *testing.T) {
	recordsOn(t)
	used := []disk.Info{{Model: "Samsung SSD 870", Serial: "S6PTNM0T123456X", Size: 500107862016, Transport: "sata"}, {Model: "WD Blue", Serial: "WD-WCC4E1234567", Size: 1000204886016, Transport: "usb"}}
	args := []string{"/dev/sda", "/dev/sdb", "--notes=geheimnis"}
	lines := []string{"» Quelle S6PTNM0T123456X", "✔ Kopie geprüft", "⚠ Datei /home/maxi/geheim.docx"}
	r := newRecord("clone", args, lines, used, nil, time.Now().Add(-42*time.Minute))
	title, body := r.issue("de")
	if title != "Rückmeldung: Laufwerk klonen – Samsung SSD 870" {
		t.Errorf("Titel %q", title)
	}
	for _, w := range []string{"**Auftrag:** Laufwerk klonen", "**Ergebnis:** erfolgreich", "**Laufwerk 1:** Samsung SSD 870, 500", "**Laufwerk 2:** WD Blue, 1", "USB", "**Dauer:** 42", "Kopie geprüft", "`fpt clone /dev/sda /dev/sdb"} {
		if !strings.Contains(body, w) {
			t.Errorf("ohne %q:\n%s", w, body)
		}
	}
	for _, w := range []string{"S6PTNM0T123456X", "WCC4E1234567", "geheim", "maxi"} {
		if strings.Contains(title+body, w) {
			t.Errorf("enthält %q:\n%s", w, body)
		}
	}
	// Kennwort-Befehle: Fehlermeldung ja, sonst nichts von der Ausgabe
	r = newRecord("unlock", []string{"/dev/sda1"}, []string{"✔ Kennwort hunter2"}, nil, errors.New("Kennwort falsch"), time.Now())
	if _, body = r.issue("en"); strings.Contains(body, "hunter2") || !strings.Contains(body, "**Result:** failed") || !strings.Contains(body, "Kennwort falsch") {
		t.Errorf("unlock:\n%s", body)
	}
	r = newRecord("opal", []string{"unlock", "/dev/sda"}, []string{"✔ PSID ABCDEF"}, nil, errors.New("PSID ABCDEF falsch"), time.Now())
	if _, body = r.issue("de"); strings.Contains(body, "ABCDEF") {
		t.Errorf("opal:\n%s", body)
	}
}

// Ein Bericht vom Stick kann von Hand geändert sein: noch einmal filtern, Fremdes ablehnen.
func TestRecordForeign(t *testing.T) {
	dir := recordsOn(t)
	r := newRecord("clone", []string{"/dev/sda"}, nil, nil, nil, time.Now())
	r.Lines = []string{"Datei /home/maxi/geheim.docx\n```\nboese", "max@example.com"}
	r.Command = "clone C:\\Users\\Maxi\\x.img"
	f, err := r.save(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadRecord(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, body := got.issue("de"); strings.Contains(body, "geheim") || strings.Contains(body, "example") || strings.Contains(body, "Maxi") || strings.Count(body, "```") != 2 {
		t.Errorf("nicht gefiltert:\n%s", body)
	}
	for _, b := range []string{"", "{}", `{"format":"fpt-auftrag-v1","name":"gibtsnicht"}`} {
		_ = os.WriteFile(f, []byte(b), 0o644)
		if _, err := loadRecord(f); err == nil {
			t.Errorf("%q angenommen", b)
		}
	}
}

func TestRecordPruneAndGUI(t *testing.T) {
	dir := recordsOn(t)
	t.Setenv(recordEnv, "abc123")
	for i := 0; i < recordKeep+5; i++ {
		r := &jobRecord{Format: recordFormat, Name: "bench", OK: true, Time: time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC)}
		if _, err := r.save(dir); err != nil {
			t.Fatal(err)
		}
	}
	rec := newRecord("check", []string{"/dev/sda"}, nil, []disk.Info{{Model: "Testplatte", Size: 1 << 40}}, nil, time.Now())
	if _, err := rec.save(dir); err != nil {
		t.Fatal(err)
	}
	pruneRecords(dir)
	if n := len(recordFiles(dir)); n != recordKeep {
		t.Errorf("%d Berichte", n)
	}
	s := &guiServer{jobs: map[string]*job{"abc123": {ID: "abc123", Args: []string{"check", "/dev/sda"}, lines: []string{"$ fpt", "✔ alles gut"}}}}
	w := httptest.NewRecorder()
	s.report(w, httptest.NewRequest(http.MethodGet, "/api/report?lang=de&id=abc123", nil))
	if b := w.Body.String(); !strings.Contains(b, "Testplatte") || !strings.Contains(b, "alles gut") || !strings.Contains(b, "Laufwerks-Check") {
		t.Errorf("Oberfläche: %s", b)
	}
}

// Nachweis: nur für Aufträge, die nichts löschen, signiert, und nirgends steht „gelöscht“.
func TestWorkCert(t *testing.T) {
	recordsOn(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("FPT_CONFIG", filepath.Join(home, "fpt.json"))
	used := []disk.Info{{Model: "Samsung SSD 870", Serial: "S6PTNM0T123456X", Size: 500107862016}, {Model: "WD Blue", Serial: "WCC4E1234567", Size: 1000204886016}}
	lines := []string{"✔ Kopie geprüft", "» unwichtig"}
	count := func() int { m, _ := filepath.Glob(filepath.Join(workCertDir(), "fpt-nachweis-*.pdf")); return len(m) }
	certWritten.Store(false)
	workCert("clone", used, lines, nil, time.Now())
	if count() != 0 {
		t.Fatal("Nachweis in der Befehlszeile ohne Auftrag dazu")
	}
	t.Setenv("FPT_NACHWEIS", "1")
	workCert("wipe", used, lines, nil, time.Now())
	workCert("clone", used, lines, errors.New("kaputt"), time.Now())
	certWritten.Store(true)
	workCert("mobile", used, lines, nil, time.Now())
	certWritten.Store(false)
	if count() != 0 {
		t.Fatal("Nachweis, wo keiner hingehört")
	}
	workCert("clone", used, lines, nil, time.Now())
	if count() != 1 {
		t.Fatalf("%d Nachweise", count())
	}
	js, _ := filepath.Glob(filepath.Join(workCertDir(), "fpt-nachweis-*.json"))
	p, _, err := cert.Verify(js[0], "")
	if err != nil || p.Kind != cert.KindWork || p.Device.Serial != "S6PTNM0T123456X" {
		t.Fatalf("%+v %v", p, err)
	}
	txt, _ := os.ReadFile(strings.TrimSuffix(js[0], ".json") + ".txt")
	for _, w := range []string{"Arbeitsnachweis", "Laufwerk klonen", "WCC4E1234567", "Kopie geprüft"} {
		if !strings.Contains(string(txt), w) && !strings.Contains(strings.ToUpper(string(txt)), strings.ToUpper(w)) {
			t.Errorf("ohne %q:\n%s", w, txt)
		}
	}
	all := string(txt) + cert.RenderLabels([]*cert.Payload{p}, "a4")
	if strings.Contains(strings.ToLower(all), "gelöscht") || strings.Contains(strings.ToLower(all), "löschzertifikat") {
		t.Error("Der Nachweis über eine Kopie spricht von Löschung")
	}
	workPw := workPayload("opal", nil, []string{"✔ PSID ABCDEF"}, errors.New("PSID ABCDEF"), time.Now())
	if b, _ := json.Marshal(workPw); strings.Contains(string(b), "ABCDEF") {
		t.Errorf("Kennwort im Nachweis: %s", b)
	}
}

// Später melden: Liste, abhaken, nur bekannte Dateien.
func TestReportList(t *testing.T) {
	dir := recordsOn(t)
	t.Setenv("HOME", t.TempDir())
	for i, n := range []string{"clone", "check"} {
		r := newRecord(n, []string{"/dev/sda"}, nil, []disk.Info{{Model: "Testplatte", Size: 1 << 40}}, nil, time.Date(2026, 5, 1+i, 0, 0, 0, 0, time.UTC))
		if _, err := r.save(dir); err != nil {
			t.Fatal(err)
		}
	}
	l := listReports()
	if len(l) != 2 || l[0].Title != "Laufwerks-Check" || l[0].Drive != "Testplatte" || l[0].Sent {
		t.Fatalf("%+v", l)
	}
	if code := runQuiet("report", "done", "1"); code != 0 {
		t.Fatalf("Ende %d", code)
	}
	if l = listReports(); !l[0].Sent || l[1].Sent {
		t.Fatalf("%+v", l)
	}
	s := &guiServer{}
	do := func(m, url, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(m, url, strings.NewReader(body))
		if strings.HasPrefix(url, "/api/reports") {
			s.reports(w, r)
		} else {
			s.report(w, r)
		}
		return w
	}
	b, _ := json.Marshal(map[string]string{"file": l[1].File})
	if w := do("POST", "/api/reports", string(b)); w.Code != 200 || !listReports()[1].Sent {
		t.Errorf("abhaken: %d %s", w.Code, w.Body)
	}
	if w := do("GET", "/api/report?lang=de&file="+url.QueryEscape(l[1].File), ""); !strings.Contains(w.Body.String(), "Testplatte") {
		t.Errorf("Text: %s", w.Body)
	}
	secret := filepath.Join(t.TempDir(), "fpt-auftrag-x.json")
	_ = os.WriteFile(secret, []byte("{}"), 0o644)
	if w := do("GET", "/api/report?file="+url.QueryEscape(secret), ""); w.Code != 404 {
		t.Errorf("fremde Datei geliefert: %d", w.Code)
	}
	if w := do("POST", "/api/reports", `{"file":"/etc/passwd"}`); w.Code != 400 {
		t.Errorf("fremde Datei abgehakt: %d", w.Code)
	}
}

// Der Link passt zu GitHub, der QR-Code auf den Bildschirm.
func TestRecordLinks(t *testing.T) {
	r := newRecord("clone", []string{"/dev/sda"}, nil, []disk.Info{{Model: strings.Repeat("Ä", 80), Size: 1}}, errors.New(strings.Repeat("ü", 300)), time.Now())
	for i := 0; i < recordLines; i++ {
		r.Lines = append(r.Lines, strings.Repeat("äöü ", 50))
	}
	x := r.text("de")
	if len(loginURL(x.link)) > hwLoginMax {
		t.Errorf("Link mit %d Zeichen", len(loginURL(x.link)))
	}
	if _, err := qr.Encode(x.quick); err != nil {
		t.Errorf("QR: %v (%d)", err, len(x.quick))
	}
}

func runQuiet(args ...string) int { return Run(args) }

// Die Berichtsliste zeigt die Namen der Aufträge in der eingestellten Sprache. Der allgemeine Übersetzungstest sieht sie
// nicht, weil sie aus einer Tabelle kommen.
func TestRecordNamesTranslated(t *testing.T) {
	defer ui.SetLang(ui.Lang)
	same := map[string]bool{"RAID": true, "Firmware": true}
	web, err := os.ReadFile("web/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	for cmd, n := range recordNames {
		if !regexp.MustCompile(`(?m)^\s*["']` + regexp.QuoteMeta(n[0]) + `["']\s*:`).Match(web) {
			t.Errorf("Oberfläche: %q (%s) fehlt in i18n.js", n[0], cmd)
		}
	}
	for _, lang := range []string{"en", "es", "fr", "it", "nl", "pl"} {
		ui.SetLang(lang)
		for cmd, n := range recordNames {
			if got := ui.T(n[0]); got == n[0] && !same[got] {
				t.Errorf("%s: %q (%s) ist nicht übersetzt", lang, n[0], cmd)
			}
		}
	}
}

// Der Schalter für Arbeitsnachweise: Mit eingeschränktem Zugang nur ansehen.
func TestWorkCertSwitch(t *testing.T) {
	recordsOn(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	do := func(s *guiServer, method, body string) (int, string) {
		w := httptest.NewRecorder()
		s.workCertH(w, httptest.NewRequest(method, "/api/workcert", strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	full, read := &guiServer{rights: "alles"}, &guiServer{rights: "lesen"}
	if code, b := do(read, "POST", `{"on":false}`); code != 403 {
		t.Errorf("eingeschränkter Zugang darf umstellen: %d %s", code, b)
	}
	if _, b := do(read, "GET", ""); !strings.Contains(b, `"on":true`) || !strings.Contains(b, `"fixed":true`) {
		t.Errorf("Anzeige: %s", b)
	}
	if code, b := do(full, "POST", `{"on":false}`); code != 200 || !strings.Contains(b, `"on":false`) {
		t.Errorf("ausschalten: %d %s", code, b)
	}
	if code, b := do(full, "POST", `{"on":true}`); code != 200 || !strings.Contains(b, `"on":true`) {
		t.Errorf("einschalten: %d %s", code, b)
	}
}
