package fleet

// Zentrale 2.0: Aufträge, Live-Ansicht, Webhooks, REST-Schnittstelle (OpenAPI) und Anmeldung.

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/cert"
)

// ---------- Aufträge ----------

// Job ist ein Auftrag (z. B. „Kunde X, 40 Rechner“). Die Melde-Adresse des Auftrags trägt
// seine Nummer (&a=…); jede Meldung darüber wird dem Auftrag zugeordnet.
type Job struct {
	ID       string    `json:"id"`
	Customer string    `json:"kunde"`
	Title    string    `json:"bezeichnung"`
	Note     string    `json:"notiz,omitempty"`
	Expected int       `json:"erwartet,omitempty"`
	Created  time.Time `json:"angelegt"`
	By       string    `json:"von"`
	Done     int       `json:"gemeldet"`
	OK       int       `json:"erfolgreich"`
}

const jobFile = "auftraege.json"

var safeJob = regexp.MustCompile(`^[0-9a-f]{8}$`)

// Jobs liefert alle Aufträge mit Zählern.
func (s *Server) Jobs() []Job {
	var js []Job
	if b, err := os.ReadFile(filepath.Join(s.Dir, jobFile)); err == nil {
		_ = json.Unmarshal(b, &js)
	}
	cnt, ok := map[string]int{}, map[string]int{}
	for _, r := range s.Records() {
		if r.Job != "" {
			cnt[r.Job]++
			if r.Result == "ERFOLGREICH" {
				ok[r.Job]++
			}
		}
	}
	for i := range js {
		js[i].Done, js[i].OK = cnt[js[i].ID], ok[js[i].ID]
	}
	sort.SliceStable(js, func(i, j int) bool { return js[i].Created.After(js[j].Created) })
	return js
}

func (s *Server) job(id string) (Job, bool) {
	for _, j := range s.Jobs() {
		if j.ID == id {
			return j, true
		}
	}
	return Job{}, false
}

// AddJob legt einen Auftrag an.
func (s *Server) AddJob(customer, title, note string, expected int, by string) (*Job, error) {
	customer, title = strings.TrimSpace(customer), strings.TrimSpace(title)
	if !safeName.MatchString(customer) {
		return nil, errors.New("Kunde: 1–40 Buchstaben, Ziffern, Leerzeichen, . _ -")
	}
	if title == "" {
		title = customer
	}
	if len([]rune(title)) > 80 || len([]rune(note)) > 500 || expected < 0 || expected > 1000000 {
		return nil, errors.New("Bezeichnung höchstens 80, Notiz höchstens 500 Zeichen")
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	j := Job{ID: hex.EncodeToString(b), Customer: customer, Title: clip(title, 80), Note: clip(note, 500), Expected: expected, Created: time.Now().UTC(), By: by}
	s.mu.Lock()
	var js []Job
	if b, err := os.ReadFile(filepath.Join(s.Dir, jobFile)); err == nil {
		_ = json.Unmarshal(b, &js)
	}
	js = append(js, j)
	out, _ := json.MarshalIndent(js, "", "  ")
	err := atomicfile.Write(filepath.Join(s.Dir, jobFile), out, 0o600)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.audit(by, "auftrag.angelegt", j.ID, customer+" – "+j.Title, "")
	return &j, nil
}

// ---------- Live-Ansicht ----------

// Progress ist eine Fortschrittsmeldung einer Station (fpt wipe … --report).
type Progress struct {
	Station  string    `json:"station"`
	Device   string    `json:"geraet"`
	Model    string    `json:"modell,omitempty"`
	Serial   string    `json:"seriennr,omitempty"`
	Customer string    `json:"kunde,omitempty"`
	Job      string    `json:"auftrag,omitempty"`
	Stage    string    `json:"schritt,omitempty"`
	Done     int64     `json:"erledigt"`
	Total    int64     `json:"gesamt"`
	Rate     float64   `json:"rate,omitempty"` // Byte/s
	ETA      int64     `json:"rest_s,omitempty"`
	State    string    `json:"zustand"` // laeuft, fertig, fehler
	Updated  time.Time `json:"aktualisiert"`
	Via      string    `json:"zugang,omitempty"`
}

func (p Progress) key() string { return p.Station + "|" + p.Device + "|" + p.Serial }

type liveStore struct {
	mu sync.Mutex
	m  map[string]Progress
}

func (s *Server) liveStore() *liveStore {
	s.liveOnce.Do(func() { s.live = &liveStore{m: map[string]Progress{}} })
	return s.live
}

// Live liefert die laufenden (und kürzlich beendeten) Löschungen, die p sehen darf.
func (s *Server) Live(p *Principal) []Progress {
	st := s.liveStore()
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []Progress
	now := time.Now()
	for k, v := range st.m {
		age := now.Sub(v.Updated)
		if (v.State == "laeuft" && age > 5*time.Minute) || age > 30*time.Minute {
			delete(st.m, k)
			continue
		}
		if p.SeesCustomer(v.Customer) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Station != out[j].Station {
			return out[i].Station < out[j].Station
		}
		return out[i].Device < out[j].Device
	})
	return out
}

func (s *Server) putProgress(p Progress) {
	st := s.liveStore()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.m) > 5000 { // Schutz vor Überflutung
		for k := range st.m {
			delete(st.m, k)
			break
		}
	}
	st.m[p.key()] = p
}

func sanitizeProgress(p *Progress) error {
	for _, f := range []*string{&p.Station, &p.Device, &p.Model, &p.Serial, &p.Customer, &p.Job, &p.Stage, &p.State} {
		*f = clip(strings.TrimSpace(*f), 120)
	}
	if p.Station == "" || p.Device == "" {
		return errors.New("station und geraet fehlen")
	}
	if p.Done < 0 || p.Total < 0 || p.Done > p.Total && p.Total > 0 {
		return errors.New("erledigt/gesamt ungültig")
	}
	switch p.State {
	case "", "laeuft":
		p.State = "laeuft"
	case "fertig", "fehler":
	default:
		return errors.New("zustand: laeuft, fertig oder fehler")
	}
	if p.Rate < 0 || p.Rate > 1e12 || p.ETA < 0 {
		p.Rate, p.ETA = 0, 0
	}
	return nil
}

// ---------- Webhooks ----------

// Webhook meldet jedes neu empfangene Zertifikat an ein anderes System (Warenwirtschaft, ITAD).
type Webhook struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Secret    string    `json:"geheimnis"`
	Customers []string  `json:"kunden,omitempty"`
	Created   time.Time `json:"angelegt"`
}

const hookFile = "webhooks.json"

// Webhooks liefert die eingerichteten Webhooks.
func (s *Server) Webhooks() []Webhook {
	var hs []Webhook
	if b, err := os.ReadFile(filepath.Join(s.Dir, hookFile)); err == nil {
		_ = json.Unmarshal(b, &hs)
	}
	return hs
}

// AddWebhook richtet einen Webhook ein; das Geheimnis signiert jede Zustellung (HMAC-SHA256).
func (s *Server) AddWebhook(u string, customers []string, by string) (*Webhook, error) {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" || pu.User != nil {
		return nil, errors.New("Webhook-Adresse muss mit https:// (oder http://) beginnen, ohne Benutzer:Kennwort")
	}
	for _, c := range customers {
		if !safeName.MatchString(c) {
			return nil, fmt.Errorf("Kunde %q: 1–40 Buchstaben, Ziffern, Leerzeichen, . _ -", c)
		}
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	sec := make([]byte, 24)
	_, _ = rand.Read(sec)
	h := Webhook{ID: hex.EncodeToString(b), URL: pu.String(), Secret: hex.EncodeToString(sec), Customers: customers, Created: time.Now().UTC()}
	s.mu.Lock()
	hs := append(s.Webhooks(), h)
	out, _ := json.MarshalIndent(hs, "", "  ")
	err = atomicfile.Write(filepath.Join(s.Dir, hookFile), out, 0o600)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.audit(by, "webhook.angelegt", h.ID, pu.Redacted(), "")
	return &h, nil
}

// RemoveWebhook entfernt einen Webhook (Nummer oder Adresse).
func (s *Server) RemoveWebhook(idOrURL, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hs := s.Webhooks()
	for i, h := range hs {
		if h.ID == idOrURL || h.URL == idOrURL {
			hs = append(hs[:i], hs[i+1:]...)
			out, _ := json.MarshalIndent(hs, "", "  ")
			if err := atomicfile.Write(filepath.Join(s.Dir, hookFile), out, 0o600); err != nil {
				return err
			}
			s.audit(by, "webhook.entfernt", h.ID, h.URL, "")
			return nil
		}
	}
	return fmt.Errorf("Webhook %q gibt es nicht", idOrURL)
}

// HookEvent ist der Inhalt einer Webhook-Zustellung.
type HookEvent struct {
	Event       string          `json:"ereignis"` // zertifikat, test
	Time        time.Time       `json:"zeit"`
	Record      *Record         `json:"eintrag,omitempty"`
	Certificate json.RawMessage `json:"zertifikat,omitempty"`
}

// Sign liefert den Wert des Kopfes X-FPT-Signatur für einen Inhalt.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

var hookClient = &http.Client{Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// hookDelays sind die Wartezeiten zwischen Zustellversuchen (in Tests kürzer).
var hookDelays = []time.Duration{0, 2 * time.Second, 10 * time.Second, 60 * time.Second}

// Deliver stellt ein Ereignis einem Webhook zu (mit Wiederholungen) und meldet das Ergebnis.
func (s *Server) Deliver(h Webhook, ev HookEvent) error {
	body, _ := json.Marshal(ev)
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	var last error
	for _, d := range hookDelays {
		time.Sleep(d)
		req, _ := http.NewRequest("POST", h.URL, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "fpt-zentrale")
		req.Header.Set("X-FPT-Ereignis", ev.Event)
		req.Header.Set("X-FPT-Zustellung", hex.EncodeToString(id))
		req.Header.Set("X-FPT-Signatur", Sign(h.Secret, body))
		resp, err := hookClient.Do(req)
		if err != nil {
			last = err
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
		last = fmt.Errorf("Antwort %s", resp.Status)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
			break // falsch eingerichtet – Wiederholen hilft nicht
		}
	}
	return last
}

func (s *Server) fireHooks(rec *Record, raw []byte) {
	for _, h := range s.Webhooks() {
		if len(h.Customers) > 0 && !(&Principal{Customers: h.Customers}).SeesCustomer(rec.Customer) {
			continue
		}
		h := h
		s.hookWG.Add(1)
		go func() {
			defer s.hookWG.Done()
			r := *rec
			if err := s.Deliver(h, HookEvent{Event: "zertifikat", Time: time.Now().UTC(), Record: &r, Certificate: raw}); err != nil {
				s.logf("Webhook %s: Zertifikat %s nicht zugestellt: %v", h.ID, rec.ID[:8], err)
				s.audit("zentrale", "webhook.fehlgeschlagen", h.ID, rec.ID+": "+err.Error(), "")
			}
		}()
	}
}

// WaitHooks wartet auf laufende Zustellungen (Tests, Beenden).
func (s *Server) WaitHooks() { s.hookWG.Wait() }

// ---------- Zugriff ----------

// visible liefert die Einträge, die p mit dem Filter sehen darf.
func (s *Server) visible(p *Principal, f Filter) []Record {
	var out []Record
	for _, r := range s.Filtered(f) {
		if p.SeesCustomer(r.Customer) {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) record(id string) (Record, bool) {
	for _, r := range s.Records() {
		if r.ID == id {
			return r, true
		}
	}
	return Record{}, false
}

// need prüft Anmeldung und Recht; schreibt bei Fehlern die Antwort selbst.
func (s *Server) need(w http.ResponseWriter, r *http.Request, action string) *Principal {
	p := s.principal(r)
	if p == nil {
		if wantsHTML(r) && len(s.Users()) > 0 {
			http.Redirect(w, r, "/anmelden", http.StatusSeeOther)
			return nil
		}
		apiError(w, r, 401, "Anmeldung fehlt – Benutzer/Kennwort, API-Schlüssel oder Zugangsschlüssel")
		return nil
	}
	if !p.Can(action) {
		apiError(w, r, 403, fmt.Sprintf("Rolle „%s“ darf das nicht (%s)", p.Role, action))
		return nil
	}
	// Schutz vor Anfragen fremder Seiten im Namen einer angemeldeten Sitzung
	if p.Kind == "sitzung" && r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
		apiError(w, r, 403, "Anfrage von fremder Seite abgewiesen")
		return nil
	}
	return p
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		o = r.Header.Get("Referer")
	}
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func wantsHTML(r *http.Request) bool {
	return !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/v1/") && strings.Contains(r.Header.Get("Accept"), "text/html")
}

func apiError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"fehler": msg})
		return
	}
	http.Error(w, msg, code)
}

func apiFilter(r *http.Request) (Filter, string, string) {
	f := parseFilter(r)
	q := r.URL.Query()
	return f, q.Get("auftrag"), strings.ToUpper(q.Get("ergebnis"))
}

func (s *Server) apiRecords(p *Principal, r *http.Request) []Record {
	f, job, res := apiFilter(r)
	var out []Record
	for _, x := range s.visible(p, f) {
		if job != "" && x.Job != job {
			continue
		}
		if res != "" && x.Result != res {
			continue
		}
		out = append(out, x)
	}
	return out
}

// ---------- Routen ----------

func (s *Server) registerV2(mux *http.ServeMux) {
	mux.HandleFunc("/anmelden", s.handleLogin)
	mux.HandleFunc("/abmelden", s.handleLogout)
	mux.HandleFunc("/export.json", s.handleExportJSON)
	mux.HandleFunc("/bericht.pdf", s.handleReportPDF)
	mux.HandleFunc("/api/v1/bericht.pdf", s.handleReportPDF)
	mux.HandleFunc("/api/openapi.json", s.handleOpenAPI)
	mux.HandleFunc("/api/v1/ich", s.handleMe)
	mux.HandleFunc("/api/v1/zertifikate", s.handleCerts)
	mux.HandleFunc("/api/v1/zertifikate/", s.handleCert)
	mux.HandleFunc("/api/v1/auftraege", s.handleJobs)
	mux.HandleFunc("/api/v1/laufend", s.handleLive)
	mux.HandleFunc("/api/v1/fortschritt", s.handleProgress)
	mux.HandleFunc("/v1/progress", s.handleProgress)
	mux.HandleFunc("/api/v1/meldungen", s.handleReport)
	mux.HandleFunc("/api/v1/protokoll", s.handleAudit)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		if u, ok := s.sessionUser(c.Value); ok && sameOrigin(r) {
			s.endSession(c.Value)
			s.audit(u, "abmeldung", u, "", clientIP(r))
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", MaxAge: -1, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	http.SetCookie(w, &http.Cookie{Name: "fpt_zentrale", Value: "", MaxAge: -1, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/anmelden", http.StatusSeeOther)
}

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "ansehen")
	if p == nil {
		return
	}
	recs := s.apiRecords(p, r)
	s.audit(p.Name, "export.json", "", fmt.Sprintf("%d Einträge", len(recs)), clientIP(r))
	w.Header().Set("Content-Disposition", `attachment; filename="fpt-loeschungen.json"`)
	writeJSON(w, recs)
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(openAPI))
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if p == nil {
		apiError(w, r, 401, "Anmeldung fehlt")
		return
	}
	writeJSON(w, p)
}

func (s *Server) handleCerts(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "ansehen")
	if p == nil {
		return
	}
	recs := s.apiRecords(p, r)
	total := len(recs)
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	lim, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || lim <= 0 || lim > 10000 {
		lim = 1000
	}
	if off < 0 || off > total {
		off = total
	}
	end := off + lim
	if end > total {
		end = total
	}
	writeJSON(w, map[string]interface{}{"anzahl": total, "offset": off, "eintraege": nonNil(recs[off:end])})
}

func (s *Server) handleCert(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "ansehen")
	if p == nil {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/v1/zertifikate/")
	id, ext := name, ".json"
	if strings.HasSuffix(name, ".pdf") {
		id, ext = strings.TrimSuffix(name, ".pdf"), ".pdf"
	} else if strings.HasSuffix(name, ".json") {
		id = strings.TrimSuffix(name, ".json")
	}
	rec, ok := s.record(id)
	if !safeID.MatchString(id) || !ok || !p.SeesCustomer(rec.Customer) {
		apiError(w, r, 404, "Zertifikat nicht gefunden")
		return
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, "zertifikate", id+".json"))
	if err != nil {
		apiError(w, r, 404, "Zertifikat nicht gefunden")
		return
	}
	if ext == ".pdf" {
		pl, env, err := cert.VerifyBytes(b, "")
		if err != nil {
			apiError(w, r, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Write(cert.RenderPDF(pl, env))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		p := s.need(w, r, "ansehen")
		if p == nil {
			return
		}
		var out []Job
		for _, j := range s.Jobs() {
			if p.SeesCustomer(j.Customer) {
				out = append(out, j)
			}
		}
		writeJSON(w, nonNil(out))
	case http.MethodPost:
		s.addJob(w, r)
	default:
		apiError(w, r, 405, "GET oder POST")
	}
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "ansehen")
	if p == nil {
		return
	}
	writeJSON(w, nonNil(s.Live(p)))
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "verwalten")
	if p == nil {
		return
	}
	res, err := VerifyAudit(s.Dir)
	if err != nil {
		apiError(w, r, 500, err.Error())
		return
	}
	writeJSON(w, map[string]interface{}{"intakt": len(res.Problems) == 0, "probleme": nonNil(res.Problems), "kontrollwert": res.Last, "eintraege": nonNil(res.Entries)})
}

func (s *Server) addJob(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "auftrag")
	if p == nil {
		return
	}
	var in struct {
		Customer string `json:"kunde"`
		Title    string `json:"bezeichnung"`
		Note     string `json:"notiz"`
		Expected int    `json:"erwartet"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		apiError(w, r, 400, "JSON erwartet: {\"kunde\":…, \"bezeichnung\":…}")
		return
	}
	if !p.SeesCustomer(in.Customer) {
		apiError(w, r, 403, "Kunde gehört nicht zu diesem Zugang")
		return
	}
	j, err := s.AddJob(in.Customer, in.Title, in.Note, in.Expected, p.Name)
	if err != nil {
		apiError(w, r, 400, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	json.NewEncoder(w).Encode(j)
}

func nonNil[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

// handleReport nimmt ein signiertes Zertifikat an (/v1/report und /api/v1/meldungen).
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiError(w, r, 405, "POST erwartet")
		return
	}
	p := s.principal(r)
	if p == nil || !p.Can("melden") {
		s.logf("abgewiesen (Zugangsschlüssel) von %s", r.RemoteAddr)
		apiError(w, r, 401, "Zugangsschlüssel falsch")
		return
	}
	if p.Kind == "sitzung" && !sameOrigin(r) {
		apiError(w, r, 403, "Anfrage von fremder Seite abgewiesen")
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		apiError(w, r, 400, err.Error())
		return
	}
	job := r.Header.Get("X-FPT-Auftrag")
	if job == "" {
		job = r.URL.Query().Get("auftrag")
	}
	rec, err := s.StoreAs(b, r.RemoteAddr, p, job)
	if err != nil {
		s.logf("Zertifikat von %s abgewiesen: %v", r.RemoteAddr, err)
		code := 422
		if errors.Is(err, errForbidden) {
			code = 403
		}
		apiError(w, r, code, err.Error())
		return
	}
	s.logf("Zertifikat %s von %s: %s %s – %s", rec.ID[:8], r.RemoteAddr, rec.Model, rec.Serial, rec.Result)
	writeJSON(w, map[string]string{"id": rec.ID, "status": "gespeichert"})
}

var errForbidden = errors.New("nicht erlaubt")

func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiError(w, r, 405, "POST erwartet")
		return
	}
	p := s.principal(r)
	if p == nil || !p.Can("melden") {
		apiError(w, r, 401, "Zugangsschlüssel falsch")
		return
	}
	var pr Progress
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&pr); err != nil {
		apiError(w, r, 400, "JSON erwartet")
		return
	}
	if err := sanitizeProgress(&pr); err != nil {
		apiError(w, r, 400, err.Error())
		return
	}
	if pr.Job != "" {
		if j, ok := s.job(pr.Job); ok && pr.Customer == "" {
			pr.Customer = j.Customer
		}
	}
	if !p.SeesCustomer(pr.Customer) {
		apiError(w, r, 403, "Kunde gehört nicht zu diesem Zugang")
		return
	}
	pr.Updated, pr.Via = time.Now().UTC(), p.Name
	s.putProgress(pr)
	writeJSON(w, map[string]string{"status": "ok"})
}

func (s *Server) handleReportPDF(w http.ResponseWriter, r *http.Request) {
	p := s.need(w, r, "ansehen")
	if p == nil {
		return
	}
	recs := s.apiRecords(p, r)
	var ps []*cert.Payload
	for _, x := range recs {
		if b, err := os.ReadFile(filepath.Join(s.Dir, "zertifikate", x.ID+".json")); err == nil {
			if pl, _, err := cert.VerifyBytes(b, ""); err == nil {
				ps = append(ps, pl)
			}
		}
	}
	f, job, _ := apiFilter(r)
	title := "Löschnachweis"
	org := f.Customer
	if j, ok := s.job(job); ok && p.SeesCustomer(j.Customer) {
		org = j.Customer + " – " + j.Title
	}
	s.audit(p.Name, "export.pdf", org, fmt.Sprintf("%d Zertifikate", len(ps)), clientIP(r))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="fpt-loeschnachweis.pdf"`)
	w.Write(cert.RenderReportPDF(ps, title, org, nil))
}

const loginCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", loginCSP)
	w.Header().Set("Cache-Control", "no-store")
	msg := ""
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err == nil {
			id, err := s.Login(r.PostForm.Get("name"), r.PostForm.Get("kennwort"), r.PostForm.Get("code"), clientIP(r))
			if err == nil {
				http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: id, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL / time.Second)})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			msg = err.Error()
		}
	}
	e := html.EscapeString
	hint := ""
	if len(s.Users()) == 0 {
		hint = `<p class="m">Noch keine Benutzer angelegt. Anlegen mit: fpt fleet benutzer NAME --rolle verwaltung --dir ` + e(s.Dir) + `</p>`
	}
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="de-AT"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>fpt Zentrale – Anmelden</title>
<style>%s form{max-width:360px}label{display:block;margin:10px 0}input{width:100%%;box-sizing:border-box}.err{color:#cf222e}</style></head><body>
<h1>fpt Zentrale</h1><form method="post" action="/anmelden"><p class="err">%s</p>
<label>Benutzername<input name="name" autocomplete="username" required autofocus></label>
<label>Kennwort<input name="kennwort" type="password" autocomplete="current-password" required></label>
<label>Code der Code-App (falls eingerichtet)<input name="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6"></label>
<button>Anmelden</button></form>%s</body></html>`, pageCSS, e(msg), hint)
}

// ---------- Client: Fortschritt melden ----------

// SendProgress meldet den Fortschritt einer Löschung an die Zentrale (ein Versuch, kurz).
func SendProgress(reportURL string, p Progress) error {
	cl, host, tok, job, err := pinnedClient(reportURL, 8*time.Second)
	if err != nil {
		return err
	}
	if p.Job == "" {
		p.Job = job
	}
	b, _ := json.Marshal(p)
	req, _ := http.NewRequest("POST", "https://"+host+"/v1/progress", bytes.NewReader(b))
	req.Header.Set("X-FPT-Token", tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Zentrale: %s", resp.Status)
	}
	return nil
}

// JobByID liefert einen Auftrag.
func (s *Server) JobByID(id string) (Job, bool) { return s.job(id) }
