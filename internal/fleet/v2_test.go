package fleet

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
)

func certFor(t *testing.T, serial, customer string) []byte {
	t.Helper()
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	p := cert.NewPayload("disk-wipe", "fpt", "test")
	p.Device = &cert.DeviceSection{Model: "Testplatte", Serial: serial, Size: 5e11}
	p.Standard, p.Result, p.Customer = "NIST", "ERFOLGREICH", customer
	files, err := cert.Write(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(files[0])
	return b
}

type tc struct {
	t    *testing.T
	base string
	cl   *http.Client
}

func newTC(t *testing.T, addr string) *tc {
	jar, _ := cookiejar.New(nil)
	return &tc{t: t, base: "https://" + addr, cl: &http.Client{Timeout: 20 * time.Second, Jar: jar,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *tc) do(method, path, auth string, body []byte, hdr ...string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	r, err := c.cl.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func TestZentraleRollenUndKunden(t *testing.T) {
	s, addr, _ := startServer(t)
	admin, err := s.SetUser("Anna", UserChange{Role: RoleAdmin, Password: "geheim-genug-1", NewAPIKey: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	techA, _ := s.SetUser("Tom", UserChange{Role: RoleTech, Customers: []string{"Kunde A"}, SetCustomer: true, NewAPIKey: true}, "test")
	readB, _ := s.SetUser("Lea", UserChange{Role: RoleRead, Customers: []string{"Kunde B"}, SetCustomer: true, NewAPIKey: true}, "test")
	c := newTC(t, addr)

	// melden: Techniker für Kunde A darf A melden, nicht B
	if code, b := c.do("POST", "/api/v1/meldungen", techA.APIKey, certFor(t, "A-1", "Kunde A")); code != 200 {
		t.Fatalf("Techniker meldet eigenen Kunden: %d %s", code, b)
	}
	if code, _ := c.do("POST", "/api/v1/meldungen", techA.APIKey, certFor(t, "B-1", "Kunde B")); code != 403 {
		t.Fatalf("Techniker meldet fremden Kunden: %d", code)
	}
	// lesen darf nicht melden
	if code, _ := c.do("POST", "/api/v1/meldungen", readB.APIKey, certFor(t, "B-2", "Kunde B")); code != 401 {
		t.Fatalf("Leser meldet: %d", code)
	}
	// Verwaltung meldet für B
	if code, _ := c.do("POST", "/api/v1/meldungen", admin.APIKey, certFor(t, "B-3", "Kunde B")); code != 200 {
		t.Fatalf("Verwaltung meldet: %d", code)
	}
	var list struct {
		Anzahl    int      `json:"anzahl"`
		Eintraege []Record `json:"eintraege"`
	}
	get := func(key string) []Record {
		code, b := c.do("GET", "/api/v1/zertifikate", key, nil)
		if code != 200 {
			t.Fatalf("Liste: %d %s", code, b)
		}
		list.Eintraege = nil
		_ = json.Unmarshal([]byte(b), &list)
		return list.Eintraege
	}
	if l := get(admin.APIKey); len(l) != 2 {
		t.Fatalf("Verwaltung sieht %d statt 2", len(l))
	}
	if l := get(techA.APIKey); len(l) != 1 || l[0].Customer != "Kunde A" {
		t.Fatalf("Techniker A sieht %+v", l)
	}
	l := get(readB.APIKey)
	if len(l) != 1 || l[0].Customer != "Kunde B" {
		t.Fatalf("Leser B sieht %+v", l)
	}
	idB := l[0].ID
	// fremdes Zertifikat direkt abrufen: überall nicht gefunden
	for _, p := range []string{"/api/v1/zertifikate/" + idB, "/api/v1/zertifikate/" + idB + ".pdf", "/zertifikat/" + idB + ".json", "/zertifikat/" + idB + ".html"} {
		if code, _ := c.do("GET", p, techA.APIKey, nil); code != 404 {
			t.Errorf("Techniker A holt %s: %d", p, code)
		}
	}
	if code, b := c.do("GET", "/api/v1/zertifikate/"+idB+".pdf", readB.APIKey, nil); code != 200 || !strings.HasPrefix(b, "%PDF") {
		t.Fatalf("PDF eigenes Zertifikat: %d", code)
	}
	// Exporte nur mit eigenen Kunden
	for _, p := range []string{"/export.csv", "/export.json", "/bericht.html", "/etiketten.html"} {
		code, b := c.do("GET", p, techA.APIKey, nil)
		if code != 200 || strings.Contains(b, "B-3") || !strings.Contains(b, "A-1") {
			t.Errorf("%s für Techniker A: %d, enthält fremde Daten: %v", p, code, strings.Contains(b, "B-3"))
		}
	}
	// Protokoll nur für Verwaltung
	if code, _ := c.do("GET", "/api/v1/protokoll", techA.APIKey, nil); code != 403 {
		t.Fatalf("Techniker liest Protokoll: %d", code)
	}
	// Aufträge: Techniker A darf für A anlegen, nicht für B; Leser gar nicht
	if code, _ := c.do("POST", "/api/v1/auftraege", techA.APIKey, []byte(`{"kunde":"Kunde B"}`)); code != 403 {
		t.Fatalf("Auftrag fremder Kunde: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/auftraege", readB.APIKey, []byte(`{"kunde":"Kunde B"}`)); code != 403 {
		t.Fatalf("Leser legt Auftrag an: %d", code)
	}
	code, b := c.do("POST", "/api/v1/auftraege", techA.APIKey, []byte(`{"kunde":"Kunde A","bezeichnung":"40 Laptops","erwartet":40}`))
	if code != 201 {
		t.Fatalf("Auftrag: %d %s", code, b)
	}
	var j Job
	_ = json.Unmarshal([]byte(b), &j)
	// Meldung über die Auftrags-Adresse: Zuordnung + Kunde aus dem Auftrag
	u := s.JobReportURL(addr, j.ID)
	if err := Upload(u, certFor(t, "A-2", "")); err != nil {
		t.Fatal(err)
	}
	if err := Upload(u, certFor(t, "A-3", "Kunde B")); err == nil || !strings.Contains(err.Error(), "passt nicht") {
		t.Fatalf("falscher Kunde zum Auftrag angenommen: %v", err)
	}
	if err := Upload(s.ReportURL(addr)+"&a=deadbeef", certFor(t, "A-4", "")); err == nil {
		t.Fatal("unbekannter Auftrag angenommen")
	}
	js := s.Jobs()
	if len(js) != 1 || js[0].Done != 1 || js[0].OK != 1 {
		t.Fatalf("Auftragszähler: %+v", js)
	}
	if l := get(techA.APIKey); len(l) != 2 {
		t.Fatalf("Techniker A sieht nach Auftragsmeldung %d", len(l))
	}
	code, b = c.do("GET", "/api/v1/zertifikate?auftrag="+j.ID, admin.APIKey, nil)
	if code != 200 || !strings.Contains(b, "A-2") || strings.Contains(b, "A-1") {
		t.Fatalf("Filter Auftrag: %s", b)
	}
	if code, b := c.do("GET", "/api/v1/bericht.pdf?auftrag="+j.ID, techA.APIKey, nil); code != 200 || !strings.HasPrefix(b, "%PDF") {
		t.Fatalf("Sammel-PDF: %d", code)
	}
	// gesperrter Benutzer verliert den Zugang sofort
	yes := true
	if _, err := s.SetUser("Tom", UserChange{Disable: &yes}, "test"); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.do("GET", "/api/v1/zertifikate", techA.APIKey, nil); code != 401 {
		t.Fatalf("gesperrter Benutzer: %d", code)
	}
	// letzte Verwaltung kann nicht entfernt/herabgestuft werden
	if _, err := s.SetUser("Anna", UserChange{Role: RoleRead}, "test"); err == nil {
		t.Fatal("letzte Verwaltung herabgestuft")
	}
	// Protokoll ist intakt und enthält die Vorgänge
	res, err := VerifyAudit(s.Dir)
	if err != nil || len(res.Problems) > 0 {
		t.Fatalf("Protokoll: %v %v", err, res.Problems)
	}
	var acts []string
	for _, e := range res.Entries {
		acts = append(acts, e.Action)
	}
	all := strings.Join(acts, ",")
	for _, want := range []string{"eingerichtet", "benutzer.angelegt", "zertifikat.empfangen", "auftrag.angelegt", "export.csv", "export.pdf", "benutzer.geaendert"} {
		if !strings.Contains(all, want) {
			t.Errorf("Protokoll ohne %s: %s", want, all)
		}
	}
}

func TestZentraleAnmeldungZweiterFaktor(t *testing.T) {
	s, addr, _ := startServer(t)
	r, err := s.SetUser("Max", UserChange{Role: RoleRead, Password: "richtig-langes-kw", NewTOTP: true}, "test")
	if err != nil || !strings.HasPrefix(r.TOTPURI, "otpauth://totp/") {
		t.Fatalf("%v %q", err, r.TOTPURI)
	}
	c := newTC(t, addr)
	// ohne Anmeldung: Weiterleitung zur Anmeldung
	if code, _ := c.do("GET", "/", "", nil, "Accept", "text/html"); code != 303 {
		t.Fatalf("ohne Anmeldung: %d", code)
	}
	login := func(name, pw, code string) int {
		form := url.Values{"name": {name}, "kennwort": {pw}, "code": {code}}
		st, _ := c.do("POST", "/anmelden", "", []byte(form.Encode()), "Content-Type", "application/x-www-form-urlencoded")
		return st
	}
	if login("Max", "richtig-langes-kw", "000000") != 200 {
		t.Fatal("falscher Code angenommen")
	}
	u, _ := s.User("Max")
	good, _ := totpCode(u.TOTP, time.Now())
	if login("Max", "falsch-falsch-falsch", good) != 200 {
		t.Fatal("falsches Kennwort angenommen")
	}
	if login("Max", "richtig-langes-kw", good) != 303 {
		t.Fatal("richtige Anmeldung abgewiesen")
	}
	if code, b := c.do("GET", "/", "", nil); code != 200 || !strings.Contains(b, "Max · Rolle lesen") {
		t.Fatalf("Übersicht nach Anmeldung: %d", code)
	}
	// Änderung mit Sitzung ohne passende Herkunft wird abgewiesen
	if code, _ := c.do("POST", "/api/v1/meldungen", "", certFor(t, "X", "")); code != 401 && code != 403 {
		t.Fatalf("Leser-Sitzung meldet: %d", code)
	}
	// Abmelden beendet die Sitzung
	if code, _ := c.do("POST", "/abmelden", "", nil, "Origin", c.base); code != 303 {
		t.Fatalf("Abmelden: %d", code)
	}
	if code, _ := c.do("GET", "/api/v1/zertifikate", "", nil); code != 401 {
		t.Fatalf("nach Abmelden: %d", code)
	}
	// Bremse: nach 5 Fehlversuchen auch richtige Daten gesperrt
	for i := 0; i < 5; i++ {
		login("Max", "falsch-"+fmt.Sprint(i), "")
	}
	good, _ = totpCode(u.TOTP, time.Now())
	if login("Max", "richtig-langes-kw", good) != 200 {
		t.Fatal("Bremse greift nicht")
	}
}

func TestZentraleSitzungFremdeSeite(t *testing.T) {
	s, addr, _ := startServer(t)
	if _, err := s.SetUser("Ina", UserChange{Role: RoleTech, Password: "langes-kennwort-1"}, "test"); err != nil {
		t.Fatal(err)
	}
	c := newTC(t, addr)
	form := url.Values{"name": {"Ina"}, "kennwort": {"langes-kennwort-1"}}
	if st, _ := c.do("POST", "/anmelden", "", []byte(form.Encode()), "Content-Type", "application/x-www-form-urlencoded"); st != 303 {
		t.Fatal("Anmeldung")
	}
	body := []byte(`{"kunde":"K"}`)
	if code, _ := c.do("POST", "/api/v1/auftraege", "", body, "Origin", "https://boese.example"); code != 403 {
		t.Fatalf("fremde Seite legt Auftrag an: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/auftraege", "", body); code != 403 {
		t.Fatalf("ohne Herkunft: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/auftraege", "", body, "Origin", c.base); code != 201 {
		t.Fatalf("eigene Seite: %d", code)
	}
}

func TestZentraleWebhookUndLive(t *testing.T) {
	old := hookDelays
	hookDelays = []time.Duration{0, 10 * time.Millisecond}
	t.Cleanup(func() { hookDelays = old })
	var mu sync.Mutex
	var got []HookEvent
	var sigOK, fails int
	fail := true
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if fail { // erster Versuch scheitert: Wiederholung muss greifen
			fail = false
			fails++
			w.WriteHeader(503)
			return
		}
		var ev HookEvent
		_ = json.Unmarshal(b, &ev)
		got = append(got, ev)
		if r.Header.Get("X-FPT-Ereignis") == "zertifikat" && strings.HasPrefix(r.Header.Get("X-FPT-Signatur"), "sha256=") {
			sigOK++
			gotSig = append(gotSig, [2]string{r.Header.Get("X-FPT-Signatur"), string(b)})
		}
	}))
	defer ts.Close()
	s, addr, _ := startServer(t)
	h, err := s.AddWebhook(ts.URL+"/fpt", []string{"Kunde A"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWebhook("ftp://x", nil, "test"); err == nil {
		t.Fatal("ftp-Webhook angenommen")
	}
	u := s.ReportURL(addr)
	if err := Upload(u, certFor(t, "W-1", "Kunde A")); err != nil {
		t.Fatal(err)
	}
	if err := Upload(u, certFor(t, "W-2", "Kunde B")); err != nil { // anderer Kunde: kein Webhook
		t.Fatal(err)
	}
	s.WaitHooks()
	mu.Lock()
	if len(got) != 1 || got[0].Record == nil || got[0].Record.Serial != "W-1" || len(got[0].Certificate) == 0 || fails != 1 || sigOK != 1 {
		t.Fatalf("Webhook: %d Zustellungen, %d Fehlschläge, %d signiert", len(got), fails, sigOK)
	}
	if Sign(h.Secret, []byte(gotSig[0][1])) != gotSig[0][0] {
		t.Fatal("Signatur passt nicht")
	}
	// das mitgeschickte Zertifikat ist selbst prüfbar
	if _, _, err := cert.VerifyBytes(got[0].Certificate, ""); err != nil {
		t.Fatalf("Zertifikat im Webhook: %v", err)
	}
	mu.Unlock()

	// Live-Ansicht
	if err := SendProgress(u, Progress{Station: "PC-7", Device: "/dev/sda", Serial: "L-1", Customer: "Kunde A", Stage: "Überschreiben", Done: 50, Total: 100, Rate: 2e8}); err != nil {
		t.Fatal(err)
	}
	if err := SendProgress(u, Progress{Station: "PC-8", Device: "/dev/sdb", Done: 5, Total: 1}); err == nil {
		t.Fatal("ungültiger Fortschritt angenommen")
	}
	techB, _ := s.SetUser("Ben", UserChange{Role: RoleRead, Customers: []string{"Kunde B"}, SetCustomer: true, NewAPIKey: true}, "test")
	c := newTC(t, addr)
	if code, b := c.do("GET", "/api/v1/laufend", s.Token, nil); code != 200 || !strings.Contains(b, "PC-7") {
		t.Fatalf("Live: %d %s", code, b)
	}
	if _, b := c.do("GET", "/api/v1/laufend", techB.APIKey, nil); strings.Contains(b, "PC-7") {
		t.Fatal("fremder Kunde sieht Live-Löschung")
	}
	if _, b := c.do("GET", "/?t="+s.Token, "", nil); !strings.Contains(b, "Laufende Löschungen") || !strings.Contains(b, "50.0 %") {
		t.Fatal("Übersicht ohne Live-Ansicht")
	}
}

var gotSig [][2]string

func TestZentraleProtokollManipulation(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		if err := AppendAudit(dir, "x", "test", fmt.Sprint(i), "", ""); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := VerifyAudit(dir)
	if len(res.Problems) != 0 || len(res.Entries) != 5 || res.Last == "" {
		t.Fatalf("frisches Protokoll: %+v", res.Problems)
	}
	p := filepath.Join(dir, auditFile)
	orig, _ := os.ReadFile(p)
	lines := strings.Split(strings.TrimSpace(string(orig)), "\n")
	cases := map[string]string{
		"geändert":   strings.Join(append(append([]string{}, lines[:2]...), append([]string{strings.Replace(lines[2], `"objekt":"2"`, `"objekt":"9"`, 1)}, lines[3:]...)...), "\n"),
		"entfernt":   strings.Join(append(append([]string{}, lines[:2]...), lines[3:]...), "\n"),
		"vertauscht": strings.Join([]string{lines[0], lines[2], lines[1], lines[3], lines[4]}, "\n"),
	}
	for name, content := range cases {
		os.WriteFile(p, []byte(content+"\n"), 0o600)
		res, _ := VerifyAudit(dir)
		if len(res.Problems) == 0 {
			t.Errorf("%s: nicht erkannt", name)
		}
	}
}

func TestOpenAPIPfadeWerdenBedient(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]interface{} `json:"paths"`
	}
	if err := json.Unmarshal([]byte(openAPI), &spec); err != nil {
		t.Fatal(err)
	}
	s, addr, _ := startServer(t)
	c := newTC(t, addr)
	if code, b := c.do("GET", "/api/openapi.json", "", nil); code != 200 || b != openAPI {
		t.Fatal("openapi.json nicht ausgeliefert")
	}
	for p, ops := range spec.Paths {
		path := strings.Replace(p, "{id}", "00000000-0000-0000-0000-000000000000", 1)
		for m := range ops {
			code, _ := c.do(strings.ToUpper(m), path, s.Token, []byte("{}"), "Content-Type", "application/json")
			if code == 404 && !strings.Contains(p, "{id}") || code == 405 {
				t.Errorf("%s %s: %d", strings.ToUpper(m), p, code)
			}
		}
	}
}

func TestKennwortUndTOTP(t *testing.T) {
	h := hashPassword("ein-kennwort-123")
	if !checkPassword(h, "ein-kennwort-123") || checkPassword(h, "ein-kennwort-124") || checkPassword("argon2id$99$1$1$x$y", "a") {
		t.Fatal("Kennwortprüfung")
	}
	// RFC-6238-Testvektor (SHA-1, Geheimnis "12345678901234567890"): 59 s → 94287082 (8 Stellen) → 287082
	sec := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if c, _ := totpCode(sec, time.Unix(59, 0)); c != "287082" {
		t.Fatalf("TOTP %s", c)
	}
	if !checkTOTP(sec, "287082", time.Unix(70, 0)) || checkTOTP(sec, "287082", time.Unix(200, 0)) {
		t.Fatal("TOTP-Fenster")
	}
}
