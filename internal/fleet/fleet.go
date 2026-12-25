// Package fleet ist die Zentrale für das Löschen vieler Rechner: sie nimmt signierte
// Löschzertifikate entgegen (HTTPS mit festem Fingerabdruck und Zugangsschlüssel),
// prüft jede Signatur, legt sie ab, zeigt eine Übersicht und liefert die Startdateien
// des Live-Systems für den Netzwerkstart (iPXE).
package fleet

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/csvsafe"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
)

// Record ist ein empfangenes Zertifikat (Zeile in index.jsonl).
type Record struct {
	Received time.Time `json:"empfangen"`
	From     string    `json:"von"`
	ID       string    `json:"id"`
	Kind     string    `json:"art"`
	Model    string    `json:"modell,omitempty"`
	Serial   string    `json:"seriennr,omitempty"`
	Size     int64     `json:"groesse,omitempty"`
	Result   string    `json:"ergebnis"`
	Standard string    `json:"verfahren"`
	Host     string    `json:"rechner"`
	Operator string    `json:"bearbeiter,omitempty"`
	Customer string    `json:"kunde,omitempty"`
	Asset    string    `json:"inventarnr,omitempty"`
	KeyFP    string    `json:"schluessel"`
	Via      string    `json:"zugang,omitempty"` // Name des Zugangs, über den gemeldet wurde
	PCVendor string    `json:"rechner_hersteller,omitempty"`
	PCModel  string    `json:"rechner_modell,omitempty"`
	PCSerial string    `json:"rechner_seriennr,omitempty"`
	Job      string    `json:"auftrag,omitempty"` // Auftragsnummer (Melde-Adresse mit &a=…)
}

// PC liefert die Rechnerangaben in einer Zeile.
func (r Record) PC() string {
	s := strings.TrimSpace(r.PCVendor + " " + r.PCModel)
	if r.PCSerial != "" {
		s = strings.TrimSpace(s + " SN " + r.PCSerial)
	}
	return s
}

// Server ist die Zentrale.
type Server struct {
	Dir   string
	Token string // Hauptschlüssel: Übersicht, Export, Zertifikate, Meldungen
	// ReportToken darf NUR Zertifikate melden (/v1/report). Er steht in der Melde-Adresse und damit
	// auch in den Startparametern des Netzwerkstarts (boot.ipxe/grub.cfg, unverschlüsselt per HTTP/TFTP
	// abrufbar) – wer ihn mitliest, kann so höchstens Meldungen einliefern (die Signatur jedes
	// Zertifikats wird weiterhin geprüft), aber nichts einsehen.
	ReportToken string
	Fingerprint string
	Log         func(string, ...interface{})
	tlsCert     tls.Certificate
	mu          sync.Mutex
	kernel      []byte
	initrd      []byte
	netboot     map[string][]byte // bootx64.efi, grubx64.efi, … für den Start mit Secure Boot
	grubCfg     []byte
	sess        *sessionStore
	sessOnce    sync.Once
	live        *liveStore
	liveOnce    sync.Once
	hookWG      sync.WaitGroup
}

// Open lädt bzw. erzeugt Zentrale-Ordner, TLS-Schlüssel und Zugangsschlüssel (bleiben
// über Neustarts gleich, damit Startparameter und Adressen gültig bleiben).
func Open(dir string) (*Server, error) {
	if err := os.MkdirAll(filepath.Join(dir, "zertifikate"), 0o755); err != nil {
		return nil, err
	}
	s := &Server{Dir: dir}
	kp := filepath.Join(dir, "zentrale-tls.pem")
	b, err := os.ReadFile(kp)
	if err != nil {
		if b, err = newTLS(); err != nil {
			return nil, err
		}
		if err := atomicfile.Write(kp, b, 0o600); err != nil {
			return nil, err
		}
	}
	certPEM, rest := pem.Decode(b)
	keyPEM, _ := pem.Decode(rest)
	if certPEM == nil || keyPEM == nil {
		return nil, errors.New("zentrale-tls.pem beschädigt – Datei löschen, dann wird neu erzeugt")
	}
	c, err := tls.X509KeyPair(pem.EncodeToMemory(certPEM), pem.EncodeToMemory(keyPEM))
	if err != nil {
		return nil, err
	}
	s.tlsCert = c
	fp := sha256.Sum256(certPEM.Bytes)
	s.Fingerprint = hex.EncodeToString(fp[:])
	if s.Token, err = loadToken(filepath.Join(dir, "zentrale-token.txt")); err != nil {
		return nil, err
	}
	if s.ReportToken, err = loadToken(filepath.Join(dir, "zentrale-melde-token.txt")); err != nil {
		return nil, err
	}
	// Zentrale 2.0: Bestand beim ersten Start ins Protokoll übernehmen (alles andere bleibt, wie es war)
	if _, err := os.Stat(filepath.Join(dir, auditFile)); os.IsNotExist(err) {
		s.audit("zentrale", "eingerichtet", "", fmt.Sprintf("Zentrale 2.0: %d Zertifikate und %d Zugänge übernommen", len(s.Records()), len(s.Accesses())), "")
	}
	return s, nil
}

// loadToken liest einen Zugangsschlüssel oder legt ihn an (bleibt über Neustarts gleich).
func loadToken(tp string) (string, error) {
	if t, err := os.ReadFile(tp); err == nil && len(bytes.TrimSpace(t)) >= 16 {
		return string(bytes.TrimSpace(t)), nil
	}
	r := make([]byte, 16)
	_, _ = rand.Read(r)
	tok := hex.EncodeToString(r)
	return tok, atomicfile.Write(tp, []byte(tok+"\n"), 0o600)
}

func newTLS() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "fpt Zentrale " + host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})...), nil
}

// ReportURL ist die Adresse, die Clients für --report brauchen.
func (s *Server) ReportURL(hostport string) string {
	// Zugangsschlüssel im Pfad: ohne „&“, das in iPXE-Skripten und Shells stören kann
	// Nur der Melde-Schlüssel – nie der Hauptschlüssel der Übersicht.
	return fmt.Sprintf("fpts://%s/%s?fp=%s", hostport, s.ReportToken, s.Fingerprint)
}

// SetBootFiles legt Kernel und Initrd des Live-Systems für den Netzwerkstart fest.
// JobReportURL liefert die Melde-Adresse eines Auftrags.
func (s *Server) JobReportURL(hostport, job string) string {
	return fmt.Sprintf("fpts://%s/%s/%s?fp=%s", hostport, s.ReportToken, job, s.Fingerprint)
}

func (s *Server) SetBootFiles(kernel, initrd []byte) { s.kernel, s.initrd = kernel, initrd }

// SetNetBoot legt die signierten Lader für den UEFI-Netzwerkstart mit Secure Boot fest
// (bootx64.efi = shim, grubx64.efi = Netz-GRUB, optional mmx64.efi) und die Startparameter.
func (s *Server) SetNetBoot(loaders map[string][]byte, cmdline string) {
	s.netboot = loaders
	s.grubCfg = []byte(GrubConfig(cmdline))
}

// HasNetBoot meldet, ob signierte Lader für den Secure-Boot-Netzwerkstart vorliegen.
func (s *Server) HasNetBoot() bool {
	return len(s.netboot["bootx64.efi"]) > 0 && len(s.netboot["grubx64.efi"]) > 0
}

// GrubConfig erzeugt die grub.cfg für den Netzwerkstart. Kernel und Initrd werden relativ
// zum Startgerät geladen – per TFTP oder bei UEFI-HTTP-Boot per HTTP. Jeder Parameter steht
// in einfachen Anführungszeichen, damit GRUB „?“ und „=“ nicht als Muster deutet.
func GrubConfig(cmdline string) string {
	var args []string
	for _, a := range strings.Fields(cmdline) {
		args = append(args, "'"+strings.ReplaceAll(a, "'", "")+"'")
	}
	return "set timeout=5\nset default=0\n" +
		"menuentry \"Festplatten-Toolkit: automatisches Loeschen ALLER Laufwerke\" {\n" +
		"  echo \"Lade Festplatten-Toolkit ...\"\n" +
		"  linux /vmlinuz " + strings.Join(args, " ") + "\n" +
		"  initrd /initrd.img\n}\n"
}

// BootFile liefert eine Startdatei für TFTP/HTTP (vmlinuz, initrd.img, grub.cfg, Lader).
func (s *Server) BootFile(name string) ([]byte, bool) {
	name = strings.TrimPrefix(name, "/")
	switch {
	case name == "vmlinuz":
		return s.kernel, len(s.kernel) > 0
	case name == "initrd.img":
		return s.initrd, len(s.initrd) > 0
	case path.Base(name) == "grub.cfg" && len(s.grubCfg) > 0:
		return s.grubCfg, true // Netz-GRUB sucht unter seinem Präfix, z. B. /grub/grub.cfg
	}
	b, ok := s.netboot[strings.ToLower(path.Base(name))] // shim lädt GRUB aus seinem eigenen Ordner
	return b, ok && len(b) > 0
}

func (s *Server) logf(f string, a ...interface{}) {
	if s.Log != nil {
		s.Log(f, a...)
	}
}

const accessFile = "zugaenge.json"

var safeName = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,40}$`)

// Accesses liefert die benannten Zugänge (Name → Schlüssel); wird bei jeder Anfrage neu
// gelesen, damit neue oder widerrufene Zugänge ohne Neustart gelten.
func (s *Server) Accesses() map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(s.Dir, accessFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// AddAccess legt einen benannten Zugang an (bzw. liefert den vorhandenen).
func (s *Server) AddAccess(name string) (string, error) {
	if !safeName.MatchString(name) || name == "zentrale" {
		return "", errors.New("Name des Zugangs: 1–40 Buchstaben, Ziffern, Leerzeichen, . _ -")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.Accesses()
	if t, ok := m[name]; ok {
		return t, nil
	}
	r := make([]byte, 16)
	_, _ = rand.Read(r)
	m[name] = hex.EncodeToString(r)
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := atomicfile.Write(filepath.Join(s.Dir, accessFile), b, 0o600); err != nil {
		return "", err
	}
	s.audit("Kommandozeile", "zugang.angelegt", name, "", "")
	return m[name], nil
}

// RemoveAccess widerruft einen benannten Zugang.
func (s *Server) RemoveAccess(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.Accesses()
	if _, ok := m[name]; !ok {
		return fmt.Errorf("Zugang %q gibt es nicht", name)
	}
	delete(m, name)
	b, _ := json.MarshalIndent(m, "", "  ")
	s.audit("Kommandozeile", "zugang.entfernt", name, "", "")
	return atomicfile.Write(filepath.Join(s.Dir, accessFile), b, 0o600)
}

// Filter grenzt Übersicht, CSV-Export und Sammelbericht ein.
type Filter struct {
	Customer string    // Kunde/Auftrag (genau)
	From, To time.Time // Empfangsdatum (lokal, ganze Tage; Null = offen)
	Q        string    // Suchtext in Modell, Seriennummer, Rechner, Inventarnr., Bearbeiter
}

func parseFilter(r *http.Request) Filter {
	q := r.URL.Query()
	f := Filter{Customer: strings.TrimSpace(q.Get("kunde")), Q: strings.ToLower(strings.TrimSpace(q.Get("q")))}
	if t, err := time.ParseInLocation("2006-01-02", q.Get("von"), time.Local); err == nil {
		f.From = t
	}
	if t, err := time.ParseInLocation("2006-01-02", q.Get("bis"), time.Local); err == nil {
		f.To = t.AddDate(0, 0, 1)
	}
	return f
}

// Match meldet, ob ein Eintrag zum Filter passt.
func (f Filter) Match(r Record) bool {
	if f.Customer != "" && r.Customer != f.Customer {
		return false
	}
	if !f.From.IsZero() && r.Received.Before(f.From) {
		return false
	}
	if !f.To.IsZero() && !r.Received.Before(f.To) {
		return false
	}
	if f.Q != "" && !strings.Contains(strings.ToLower(strings.Join([]string{r.Model, r.Serial, r.Host, r.Asset, r.Operator, r.Customer, r.Via}, " ")), f.Q) {
		return false
	}
	return true
}

func withParam(q, p string) string {
	if q == "" {
		return "?" + p
	}
	return q + "&" + p
}

func (f Filter) query() string {
	v := url.Values{}
	if f.Customer != "" {
		v.Set("kunde", f.Customer)
	}
	if !f.From.IsZero() {
		v.Set("von", f.From.Format("2006-01-02"))
	}
	if !f.To.IsZero() {
		v.Set("bis", f.To.AddDate(0, 0, -1).Format("2006-01-02"))
	}
	if f.Q != "" {
		v.Set("q", f.Q)
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

// Filtered liefert die passenden Einträge, neueste zuerst.
func (s *Server) Filtered(f Filter) []Record {
	var out []Record
	for _, r := range s.Records() {
		if f.Match(r) {
			out = append(out, r)
		}
	}
	return out
}

var safeID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// Handler liefert die HTTPS-Seite: Übersicht, Annahme, Export, Zertifikate, Schnittstelle.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/report", s.handleReport)
	s.registerV2(mux)
	mux.HandleFunc("/export.csv", func(w http.ResponseWriter, r *http.Request) {
		p := s.need(w, r, "ansehen")
		if p == nil {
			return
		}
		recs := s.apiRecords(p, r)
		s.audit(p.Name, "export.csv", "", fmt.Sprintf("%d Einträge", len(recs)), clientIP(r))
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="fpt-loeschungen.csv"`)
		w.Write([]byte("\xef\xbb\xbf")) // BOM für Excel
		cw := csv.NewWriter(w)
		cw.Comma = ';'
		cw.Write([]string{"Empfangen", "Zertifikat", "Art", "Modell", "Seriennummer", "Größe (Byte)", "Ergebnis", "Verfahren", "Rechnername", "Bearbeiter", "Kunde", "Inventarnr.", "Absender", "Zugang", "Rechner-Hersteller", "Rechner-Modell", "Rechner-Seriennr.", "Auftrag"})
		for _, x := range recs {
			cw.Write(csvsafe.Row([]string{x.Received.Local().Format("2006-01-02 15:04:05"), x.ID, x.Kind, x.Model, x.Serial, fmt.Sprint(x.Size), x.Result, x.Standard, x.Host, x.Operator, x.Customer, x.Asset, x.From, x.Via, x.PCVendor, x.PCModel, x.PCSerial, x.Job}))
		}
		cw.Flush()
	})
	mux.HandleFunc("/etiketten.html", func(w http.ResponseWriter, r *http.Request) {
		p := s.need(w, r, "ansehen")
		if p == nil {
			return
		}
		var ps []*cert.Payload
		for _, x := range s.apiRecords(p, r) {
			if b, err := os.ReadFile(filepath.Join(s.Dir, "zertifikate", x.ID+".json")); err == nil {
				if pl, _, err := cert.VerifyBytes(b, ""); err == nil {
					ps = append(ps, pl)
				}
			}
		}
		format := "a4"
		if r.URL.Query().Get("format") == "62x29" {
			format = "62x29"
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(cert.RenderLabels(ps, format)))
	})
	mux.HandleFunc("/bericht.html", func(w http.ResponseWriter, r *http.Request) {
		p := s.need(w, r, "ansehen")
		if p == nil {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(s.report(p, r)))
	})
	mux.HandleFunc("/zertifikat/", func(w http.ResponseWriter, r *http.Request) {
		p := s.need(w, r, "ansehen")
		if p == nil {
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/zertifikat/"), ".html")
		ext := ".html"
		if strings.HasSuffix(r.URL.Path, ".json") {
			id, ext = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/zertifikat/"), ".json"), ".json"
		}
		rec, ok := s.record(id)
		if !safeID.MatchString(id) || !ok || !p.SeesCustomer(rec.Customer) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(s.Dir, "zertifikate", id+ext))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		p := s.principal(r)
		if p == nil {
			if len(s.Users()) > 0 {
				http.Redirect(w, r, "/anmelden", http.StatusSeeOther)
				return
			}
			http.Error(w, "Zugangsschlüssel fehlt – Adresse mit ?t=… aus der Ausgabe von „fpt fleet server“ öffnen", 401)
			return
		}
		if !p.Can("ansehen") {
			http.Error(w, "Dieser Schlüssel darf nur melden, nicht ansehen", 403)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" {
			http.SetCookie(w, &http.Cookie{Name: "fpt_zentrale", Value: t, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Path: "/"})
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", loginCSP)
		w.Write([]byte(s.dashboard(p, r)))
	})
	return mux
}

// Store prüft ein empfangenes Zertifikat und legt es ab (Zugang mit allen Rechten).
func (s *Server) Store(b []byte, from, via string) (*Record, error) {
	return s.StoreAs(b, from, &Principal{Name: via, Role: RoleTech, Kind: "zugang"}, "")
}

// StoreAs prüft ein Zertifikat, ordnet es dem Auftrag zu, prüft den Kunden gegen den Zugang
// und legt es ab. Neue Zertifikate gehen an die Webhooks und ins Protokoll.
func (s *Server) StoreAs(b []byte, from string, who *Principal, job string) (*Record, error) {
	p, env, err := cert.VerifyBytes(b, "")
	if err != nil {
		return nil, err
	}
	if !safeID.MatchString(p.CertificateID) {
		return nil, errors.New("ungültige Zertifikats-ID")
	}
	rec := &Record{Received: time.Now().UTC(), From: from, ID: p.CertificateID, Kind: p.Kind, Result: p.Result, Standard: p.Standard,
		Host: p.Host, Operator: p.Operator, Customer: p.Customer, Asset: p.AssetTag, KeyFP: cert.Fingerprint(mustHex(env.PublicKey)), Via: who.Name}
	if job != "" {
		j, ok := s.job(job)
		if !safeJob.MatchString(job) || !ok {
			return nil, fmt.Errorf("Auftrag %q gibt es nicht", clip(job, 20))
		}
		if rec.Customer == "" {
			rec.Customer = j.Customer
		} else if !strings.EqualFold(rec.Customer, j.Customer) {
			return nil, fmt.Errorf("Kunde im Zertifikat (%s) passt nicht zum Auftrag (%s)", rec.Customer, j.Customer)
		}
		rec.Job = j.ID
	}
	if !who.SeesCustomer(rec.Customer) {
		return nil, fmt.Errorf("%w: Kunde „%s“ gehört nicht zum Zugang %s", errForbidden, rec.Customer, who.Name)
	}
	if d := p.Device; d != nil {
		rec.Model, rec.Serial, rec.Size = d.Model, d.Serial, d.Size
	}
	if c := p.Computer; c != nil {
		rec.PCVendor, rec.PCModel, rec.PCSerial = c.Vendor, c.Model, c.Serial
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jp := filepath.Join(s.Dir, "zertifikate", p.CertificateID+".json")
	if _, err := os.Stat(jp); err == nil {
		return rec, nil // bereits vorhanden (erneute Zustellung)
	}
	if err := atomicfile.Write(jp, b, 0o644); err != nil {
		return nil, err
	}
	_ = atomicfile.Write(filepath.Join(s.Dir, "zertifikate", p.CertificateID+".html"), []byte(cert.RenderHTML(p, env)), 0o644)
	line, _ := json.Marshal(rec)
	if err := appendLine(filepath.Join(s.Dir, "index.jsonl"), line); err != nil {
		_ = os.Remove(jp) // sonst gälte es bei der nächsten Zustellung als vorhanden
		return nil, err
	}
	s.audit(who.Name, "zertifikat.empfangen", rec.ID, strings.TrimSpace(rec.Model+" "+rec.Serial+" – "+rec.Result+" · "+rec.Customer), from)
	s.fireHooks(rec, b)
	return rec, nil
}

func mustHex(s string) []byte { b, _ := hex.DecodeString(s); return b }

// Records liefert alle Einträge, neueste zuerst.
func (s *Server) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(filepath.Join(s.Dir, "index.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Received.After(out[j].Received) })
	return out
}

const pageCSS = `body{font:14px/1.4 system-ui,sans-serif;margin:24px;color:#1f2328;background:#f6f8fa}h1{margin:0}.k{display:inline-block;background:#fff;border:1px solid #d0d7de;border-radius:8px;padding:10px 16px;margin:12px 10px 12px 0}
.k b{font-size:22px;display:block}table{border-collapse:collapse;width:100%;background:#fff}td,th{border-bottom:1px solid #d0d7de;padding:6px 8px;text-align:left;vertical-align:top}th{background:#f6f8fa}
.ok{color:#1a7f37;font-weight:600}.bad{color:#cf222e;font-weight:600}input,select{padding:6px 10px;border:1px solid #d0d7de;border-radius:6px}.m{font-family:ui-monospace,monospace;font-size:12px}
form{background:#fff;border:1px solid #d0d7de;border-radius:8px;padding:10px 14px;margin:0 0 12px}form label{margin-right:12px}`

func countOK(recs []Record) (ok, bad int) {
	for _, r := range recs {
		if r.Result == "ERFOLGREICH" {
			ok++
		} else {
			bad++
		}
	}
	return
}

func (s *Server) dashboard(p *Principal, r *http.Request) string {
	f, job, res := apiFilter(r)
	recs := s.apiRecords(p, r)
	customers := map[string]bool{}
	for _, x := range s.visible(p, Filter{}) {
		if x.Customer != "" {
			customers[x.Customer] = true
		}
	}
	for _, c := range p.Customers {
		customers[c] = true
	}
	ok, bad := countOK(recs)
	e := html.EscapeString
	q := f.query()
	if job != "" {
		q = withParam(q, "auftrag="+url.QueryEscape(job))
	}
	if res != "" {
		q = withParam(q, "ergebnis="+url.QueryEscape(res))
	}
	var b strings.Builder
	who := e(p.Name) + " · Rolle " + e(p.Role)
	if !p.AllCustomers() {
		who += " · Kunden: " + e(strings.Join(p.Customers, ", "))
	}
	logout := ""
	if p.Kind == "sitzung" || len(s.Users()) > 0 {
		logout = `<form method="post" action="/abmelden" style="display:inline;border:0;padding:0;background:none;margin:0"><button>Abmelden</button></form>`
	}
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de-AT"><head><meta charset="utf-8"><title>fpt Zentrale</title><meta http-equiv="refresh" content="30">
<style>%s .bar{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap}.pb{background:#d0d7de;border-radius:4px;height:10px;min-width:120px}.pb i{display:block;height:10px;border-radius:4px;background:#0969da}</style></head><body>
<div class="bar"><h1>fpt Zentrale – Löschungen</h1><div>%s %s</div></div><div class="m" style="color:#57606a">Ordner %s · TLS-Fingerabdruck %s · Schnittstelle: <a href="/api/openapi.json">/api/openapi.json</a></div>
<div class="k"><b>%d</b>Zertifikate</div><div class="k"><b class="ok">%d</b>erfolgreich</div><div class="k"><b class="bad">%d</b>fehlgeschlagen</div>`,
		pageCSS, who, logout, e(s.Dir), s.Fingerprint[:16]+"…", len(recs), ok, bad)
	dashLive(&b, s.Live(p))
	s.dashJobs(&b, p)
	dashFilter(&b, f, job, res, q, customers)
	dashRecords(&b, recs)
	b.WriteString(`</table></body></html>`)
	return b.String()
}

// dashLive: Tabelle der gerade laufenden Löschungen.
func dashLive(b *strings.Builder, live []Progress) {
	if len(live) == 0 {
		return
	}
	e := html.EscapeString
	b.WriteString(`<h2>Laufende Löschungen</h2><table><tr><th>Station</th><th>Laufwerk</th><th>Kunde / Auftrag</th><th>Schritt</th><th>Fortschritt</th><th>Tempo</th><th>Rest</th><th>Stand</th></tr>`)
	for _, l := range live {
		pct := 0.0
		if l.Total > 0 {
			pct = float64(l.Done) * 100 / float64(l.Total)
		}
		state := e(l.Stage)
		switch l.State {
		case "fertig":
			state = `<span class="ok">fertig</span>`
		case "fehler":
			state = `<span class="bad">Fehler</span> ` + e(l.Stage)
		}
		rest := ""
		if l.ETA > 0 && l.State == "laeuft" {
			rest = (time.Duration(l.ETA) * time.Second).Round(time.Minute).String()
		}
		rate := ""
		if l.Rate > 0 {
			rate = human(int64(l.Rate)) + "/s"
		}
		fmt.Fprintf(b, `<tr><td>%s</td><td>%s<div class="m">%s</div></td><td>%s</td><td>%s</td><td><div class="pb"><i style="width:%.0f%%"></i></div>%.1f %%</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
			e(l.Station), e(strings.TrimSpace(l.Model+" "+l.Device)), e(l.Serial), e(strings.Trim(l.Customer+" / "+l.Job, " /")), state, pct, pct, rate, rest, l.Updated.Local().Format("15:04:05"))
	}
	b.WriteString(`</table>`)
}

// dashJobs: die neuesten Aufträge, die p sehen darf.
func (s *Server) dashJobs(b *strings.Builder, p *Principal) {
	e := html.EscapeString
	var jobs []Job
	for _, j := range s.Jobs() {
		if p.SeesCustomer(j.Customer) {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) > 0 {
		b.WriteString(`<h2>Aufträge</h2><table><tr><th>Nr.</th><th>Kunde</th><th>Bezeichnung</th><th>gemeldet</th><th>erfolgreich</th><th>angelegt</th><th></th></tr>`)
		for i, j := range jobs {
			if i == 20 {
				break
			}
			exp := ""
			if j.Expected > 0 {
				exp = fmt.Sprintf(" von %d", j.Expected)
			}
			fmt.Fprintf(b, `<tr><td class="m">%s</td><td>%s</td><td>%s</td><td>%d%s</td><td class="ok">%d</td><td>%s</td><td><a href="/?auftrag=%s">anzeigen</a> · <a href="/bericht.pdf?auftrag=%s">Sammel-PDF</a></td></tr>`,
				j.ID, e(j.Customer), e(j.Title), j.Done, exp, j.OK, j.Created.Local().Format("02.01.2006"), j.ID, j.ID)
		}
		b.WriteString(`</table>`)
	}
}

// dashFilter: Suchmaske, Exportverweise und Kopf der Zertifikatstabelle.
func dashFilter(b *strings.Builder, f Filter, job, res, q string, customers map[string]bool) {
	e := html.EscapeString
	fmt.Fprintf(b, `<h2>Zertifikate</h2><form method="get" action="/"><label>Kunde/Auftrag <select name="kunde"><option value="">alle</option>`)
	var cl []string
	for c := range customers {
		cl = append(cl, c)
	}
	sort.Strings(cl)
	for _, c := range cl {
		sel := ""
		if c == f.Customer {
			sel = " selected"
		}
		fmt.Fprintf(b, `<option%s>%s</option>`, sel, e(c))
	}
	day := func(t time.Time, back int) string {
		if t.IsZero() {
			return ""
		}
		return t.AddDate(0, 0, back).Format("2006-01-02")
	}
	selRes := func(v string) string {
		if v == res {
			return " selected"
		}
		return ""
	}
	fmt.Fprintf(b, `</select></label><label>Ergebnis <select name="ergebnis"><option value="">alle</option><option value="ERFOLGREICH"%s>erfolgreich</option><option value="FEHLGESCHLAGEN"%s>fehlgeschlagen</option></select></label>
<label>von <input type="date" name="von" value="%s"></label><label>bis <input type="date" name="bis" value="%s"></label>
<label><input name="q" value="%s" placeholder="Seriennummer, Inventarnr., Modell, Rechner …" style="width:260px"></label><input type="hidden" name="auftrag" value="%s"> <button>Anzeigen</button> <a href="/">zurücksetzen</a></form>
<p>Export: <a href="/export.csv%s">CSV</a> · <a href="/export.json%s">JSON</a> · <a href="/bericht.pdf%s">Sammel-PDF</a> · <a href="/bericht.html%s" target="_blank">Sammelbericht zum Drucken</a> · Etiketten: <a href="/etiketten.html%s" target="_blank">A4-Bogen</a>, <a href="/etiketten.html%s" target="_blank">62 × 29 mm</a> · aktualisiert sich alle 30 s</p>
<table><tr><th>Empfangen</th><th>Modell</th><th>Seriennummer</th><th>Größe</th><th>Ergebnis</th><th>Verfahren</th><th>Rechner</th><th>Kunde / Inventar</th><th>Zugang</th><th>Zertifikat</th></tr>`,
		selRes("ERFOLGREICH"), selRes("FEHLGESCHLAGEN"), day(f.From, 0), day(f.To, -1), e(f.Q), e(job), e(q), e(q), e(q), e(q), e(q), e(withParam(q, "format=62x29")))
}

// dashRecords: die Zeilen der Zertifikatstabelle.
func dashRecords(b *strings.Builder, recs []Record) {
	e := html.EscapeString
	for i, x := range recs {
		if i == 2000 {
			fmt.Fprintf(b, `<tr><td colspan="10">… %d weitere – Filter eingrenzen oder exportieren</td></tr>`, len(recs)-i)
			break
		}
		cls := "ok"
		if x.Result != "ERFOLGREICH" {
			cls = "bad"
		}
		fmt.Fprintf(b, `<tr><td>%s</td><td>%s</td><td class="m">%s</td><td>%s</td><td class="%s">%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td><a href="/zertifikat/%s.html">anzeigen</a> · <a href="/zertifikat/%s.json">JSON</a> · <a href="/api/v1/zertifikate/%s.pdf">PDF</a></td></tr>`,
			x.Received.Local().Format("02.01.2006 15:04"), e(x.Model), e(x.Serial), human(x.Size), cls, e(x.Result), e(x.Standard),
			e(strings.Trim(x.Host+" · "+x.PC(), " ·")), e(strings.Trim(x.Customer+" / "+x.Asset, " /")), e(x.Via), x.ID, x.ID, x.ID)
	}
}

// report erzeugt den Sammelbericht für den Zugang p mit den Filtern der Anfrage.
func (s *Server) report(p *Principal, r *http.Request) string {
	f, _, _ := apiFilter(r)
	return s.renderReport(f, s.apiRecords(p, r))
}

// Report erzeugt den Sammelbericht (Löschnachweis) für Kunde/Zeitraum – zum Drucken bzw. als PDF.
// Jede Zeile verweist auf das einzeln signierte Zertifikat; der Bericht selbst ist eine Übersicht.
func (s *Server) Report(f Filter) string { return s.renderReport(f, s.Filtered(f)) }

func (s *Server) renderReport(f Filter, recs []Record) string {
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].Received.Before(recs[j].Received) })
	ok, bad := countOK(recs)
	var total int64
	for _, r := range recs {
		total += r.Size
	}
	e := html.EscapeString
	period := "gesamter Zeitraum"
	switch {
	case !f.From.IsZero() && !f.To.IsZero():
		period = f.From.Format("02.01.2006") + " – " + f.To.AddDate(0, 0, -1).Format("02.01.2006")
	case !f.From.IsZero():
		period = "ab " + f.From.Format("02.01.2006")
	case !f.To.IsZero():
		period = "bis " + f.To.AddDate(0, 0, -1).Format("02.01.2006")
	}
	cust := f.Customer
	if cust == "" {
		cust = "alle Kunden/Aufträge"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de-AT"><head><meta charset="utf-8"><title>Löschnachweis %s</title>
<style>%s
body{background:#fff}@media print{a{color:inherit;text-decoration:none}.np{display:none}}td.m{word-break:break-all}.sig{margin-top:48px;display:flex;gap:60px}.sig div{border-top:1px solid #1f2328;padding-top:4px;min-width:240px}</style></head><body>
<p class="np"><button onclick="print()">Drucken / als PDF speichern</button></p>
<h1>Löschnachweis</h1>
<table style="width:auto;margin:12px 0"><tr><th>Kunde/Auftrag</th><td>%s</td></tr><tr><th>Zeitraum</th><td>%s</td></tr>
<tr><th>Erstellt</th><td>%s</td></tr><tr><th>Zentrale</th><td class="m">TLS-Fingerabdruck %s</td></tr>%s</table>
<div class="k"><b>%d</b>Laufwerke</div><div class="k"><b class="ok">%d</b>erfolgreich gelöscht</div><div class="k"><b class="bad">%d</b>nicht erfolgreich</div><div class="k"><b>%s</b>Kapazität gesamt</div>
<table><tr><th>#</th><th>Datum</th><th>Modell</th><th>Seriennummer</th><th>Größe</th><th>Verfahren</th><th>Ergebnis</th><th>Inventarnr. / Rechner</th><th>Zertifikat-ID</th></tr>`,
		e(cust), pageCSS, e(cust), e(period), time.Now().Format("02.01.2006 15:04"), s.Fingerprint,
		func() string {
			if f.Q == "" {
				return ""
			}
			return "<tr><th>Suche</th><td>" + e(f.Q) + "</td></tr>"
		}(), len(recs), ok, bad, human(total))
	for i, r := range recs {
		cls := "ok"
		if r.Result != "ERFOLGREICH" {
			cls = "bad"
		}
		fmt.Fprintf(&b, `<tr><td>%d</td><td>%s</td><td>%s</td><td class="m">%s</td><td>%s</td><td>%s</td><td class="%s">%s</td><td>%s</td><td class="m"><a href="/zertifikat/%s.html">%s</a></td></tr>`,
			i+1, r.Received.Local().Format("02.01.2006"), e(r.Model), e(r.Serial), human(r.Size), e(r.Standard), cls, e(r.Result), e(strings.Trim(r.Asset+" · "+r.PC(), " ·")), r.ID, r.ID)
	}
	b.WriteString(`</table>
<p style="margin-top:16px">Jedes aufgeführte Laufwerk hat ein eigenes, mit Ed25519 signiertes Löschzertifikat (Zertifikat-ID), das die
Zentrale beim Empfang geprüft hat. Echtheit eines Einzelzertifikats prüfen: <span class="m">fpt cert verify ZERTIFIKAT.json</span>.</p>
<div class="sig"><div>Ort, Datum</div><div>Unterschrift Bearbeiter</div><div>Unterschrift Kunde</div></div>
</body></html>`)
	return b.String()
}

func human(n int64) string {
	if n <= 0 {
		return ""
	}
	f, u := float64(n), []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1000 && i < len(u)-1 {
		f /= 1000
		i++
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// ServeTLS startet die HTTPS-Seite.
func (s *Server) ServeTLS(ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 20 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{s.tlsCert}, MinVersion: tls.VersionTLS12}}
	return srv.Serve(tls.NewListener(ln, srv.TLSConfig))
}

// BootHandler liefert per einfachem HTTP (iPXE kann keine festen Fingerabdrücke)
// das Startskript und die Startdateien des Live-Systems. Enthält bewusst nur das,
// was jeder Rechner im Netz zum Starten braucht.
func (s *Server) BootHandler(baseURL, cmdline string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/boot.ipxe", func(w http.ResponseWriter, r *http.Request) {
		s.logf("Netzwerkstart: %s holt boot.ipxe", r.RemoteAddr)
		fmt.Fprintf(w, "#!ipxe\necho Festplatten-Toolkit – automatisches Löschen\nkernel %s/vmlinuz %s initrd=initrd.img\ninitrd %s/initrd.img\nboot\n", baseURL, cmdline, baseURL)
	})
	serve := func(b *[]byte, name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if len(*b) == 0 {
				http.Error(w, "Startdateien fehlen (fpt fleet server --iso fpt-live.iso)", 404)
				return
			}
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(*b))
		}
	}
	mux.HandleFunc("/vmlinuz", serve(&s.kernel, "vmlinuz"))
	mux.HandleFunc("/initrd.img", serve(&s.initrd, "initrd.img"))
	// UEFI-HTTP-Boot mit Secure Boot: shim, GRUB und grub.cfg auch per HTTP
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.BootFile(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.logf("Netzwerkstart: %s holt %s", r.RemoteAddr, r.URL.Path)
		http.ServeContent(w, r, path.Base(r.URL.Path), time.Time{}, bytes.NewReader(b))
	})
	return mux
}

// ---------- Client ----------

// pinnedClient prüft die Melde-Adresse fpts://HOST:PORT/TOKEN[/AUFTRAG]?fp=… und liefert einen
// HTTP-Client, der nur mit genau diesem TLS-Fingerabdruck spricht.
func pinnedClient(reportURL string, timeout time.Duration) (*http.Client, string, string, string, error) {
	u, err := url.Parse(reportURL)
	if err != nil || u.Scheme != "fpts" || u.Host == "" {
		return nil, "", "", "", errors.New("Adresse der Zentrale muss fpts://HOST:PORT?fp=…&t=… lauten (zeigt „fpt fleet server“ an)")
	}
	fp := strings.ToLower(strings.ReplaceAll(u.Query().Get("fp"), ":", ""))
	tok, job := u.Query().Get("t"), u.Query().Get("a")
	if tok == "" {
		tok = strings.Trim(u.Path, "/")
		if i := strings.IndexByte(tok, '/'); i >= 0 { // fpts://HOST/TOKEN/AUFTRAG?fp=…
			tok, job = tok[:i], tok[i+1:]
		}
	}
	if fp == "" || tok == "" {
		return nil, "", "", "", errors.New("Fingerabdruck (fp=) und Zugangsschlüssel (t=) fehlen in der Adresse der Zentrale")
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("kein Zertifikat")
			}
			h := sha256.Sum256(raw[0])
			if hex.EncodeToString(h[:]) != fp {
				return errors.New("Fingerabdruck der Zentrale stimmt nicht – Verbindung abgebrochen")
			}
			return nil
		}}
	cl := &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	return cl, u.Host, tok, job, nil
}

// Upload sendet ein Zertifikat (JSON-Datei) an die Zentrale: fpts://HOST:PORT/TOKEN?fp=…[&a=AUFTRAG]
func Upload(reportURL string, certJSON []byte) error {
	cl, host, tok, job, err := pinnedClient(reportURL, 60*time.Second)
	if err != nil {
		return err
	}
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try*try) * 3 * time.Second)
		}
		req, _ := http.NewRequest("POST", "https://"+host+"/v1/report", bytes.NewReader(certJSON))
		req.Header.Set("X-FPT-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		if job != "" {
			req.Header.Set("X-FPT-Auftrag", job)
		}
		resp, err := cl.Do(req)
		if err != nil {
			last = err
			if strings.Contains(err.Error(), "Fingerabdruck") {
				break // falsche oder untergeschobene Zentrale: nicht wiederholen
			}
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == 200 {
			return nil
		}
		last = fmt.Errorf("Zentrale: %s", strings.TrimSpace(string(body)))
		if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 422 {
			break // nicht wiederholen
		}
	}
	return last
}

// appendLine hängt eine Zeile an. Klappt das nicht ganz, bleibt die Datei, wie sie war.
func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err == nil {
		if _, err = f.Write(append(line, '\n')); err == nil {
			err = f.Sync()
		}
		if err != nil && st.Mode().IsRegular() {
			_ = f.Truncate(st.Size())
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
