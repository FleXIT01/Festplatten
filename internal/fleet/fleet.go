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
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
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
}

// Server ist die Zentrale.
type Server struct {
	Dir         string
	Token       string
	Fingerprint string
	Log         func(string, ...interface{})
	tlsCert     tls.Certificate
	mu          sync.Mutex
	kernel      []byte
	initrd      []byte
	netboot     map[string][]byte // bootx64.efi, grubx64.efi, … für den Start mit Secure Boot
	grubCfg     []byte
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
		if err := os.WriteFile(kp, b, 0o600); err != nil {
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
	tp := filepath.Join(dir, "zentrale-token.txt")
	if t, err := os.ReadFile(tp); err == nil && len(bytes.TrimSpace(t)) >= 16 {
		s.Token = string(bytes.TrimSpace(t))
	} else {
		r := make([]byte, 16)
		_, _ = rand.Read(r)
		s.Token = hex.EncodeToString(r)
		if err := os.WriteFile(tp, []byte(s.Token+"\n"), 0o600); err != nil {
			return nil, err
		}
	}
	return s, nil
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
	return fmt.Sprintf("fpts://%s/%s?fp=%s", hostport, s.Token, s.Fingerprint)
}

// SetBootFiles legt Kernel und Initrd des Live-Systems für den Netzwerkstart fest.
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

func (s *Server) authOK(r *http.Request) bool {
	t := r.Header.Get("X-FPT-Token")
	if t == "" {
		t = r.URL.Query().Get("t")
	}
	if t == "" {
		if c, err := r.Cookie("fpt_zentrale"); err == nil {
			t = c.Value
		}
	}
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1
}

var safeID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// Handler liefert die HTTPS-Seite: Übersicht, Annahme, Export, Zertifikate.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/report", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST erwartet", 405)
			return
		}
		if !s.authOK(r) {
			s.logf("abgewiesen (Zugangsschlüssel) von %s", r.RemoteAddr)
			http.Error(w, "Zugangsschlüssel falsch", 401)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		rec, err := s.Store(b, r.RemoteAddr)
		if err != nil {
			s.logf("Zertifikat von %s abgewiesen: %v", r.RemoteAddr, err)
			http.Error(w, err.Error(), 422)
			return
		}
		s.logf("Zertifikat %s von %s: %s %s – %s", rec.ID[:8], r.RemoteAddr, rec.Model, rec.Serial, rec.Result)
		writeJSON(w, map[string]string{"id": rec.ID, "status": "gespeichert"})
	})
	mux.HandleFunc("/export.csv", func(w http.ResponseWriter, r *http.Request) {
		if !s.authOK(r) {
			http.Error(w, "Zugangsschlüssel fehlt", 401)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="fpt-loeschungen.csv"`)
		w.Write([]byte("\xef\xbb\xbf")) // BOM für Excel
		cw := csv.NewWriter(w)
		cw.Comma = ';'
		cw.Write([]string{"Empfangen", "Zertifikat", "Art", "Modell", "Seriennummer", "Größe (Byte)", "Ergebnis", "Verfahren", "Rechner", "Bearbeiter", "Kunde", "Inventarnr.", "Absender"})
		for _, x := range s.Records() {
			cw.Write([]string{x.Received.Local().Format("2006-01-02 15:04:05"), x.ID, x.Kind, x.Model, x.Serial, fmt.Sprint(x.Size), x.Result, x.Standard, x.Host, x.Operator, x.Customer, x.Asset, x.From})
		}
		cw.Flush()
	})
	mux.HandleFunc("/zertifikat/", func(w http.ResponseWriter, r *http.Request) {
		if !s.authOK(r) {
			http.Error(w, "Zugangsschlüssel fehlt", 401)
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/zertifikat/"), ".html")
		ext := ".html"
		if strings.HasSuffix(r.URL.Path, ".json") {
			id, ext = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/zertifikat/"), ".json"), ".json"
		}
		if !safeID.MatchString(id) {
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
		if !s.authOK(r) {
			http.Error(w, "Zugangsschlüssel fehlt – Adresse mit ?t=… aus der Ausgabe von „fpt fleet server“ öffnen", 401)
			return
		}
		if t := r.URL.Query().Get("t"); t != "" {
			http.SetCookie(w, &http.Cookie{Name: "fpt_zentrale", Value: t, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Path: "/"})
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(s.dashboard()))
	})
	return mux
}

// Store prüft ein empfangenes Zertifikat und legt es ab.
func (s *Server) Store(b []byte, from string) (*Record, error) {
	p, env, err := cert.VerifyBytes(b, "")
	if err != nil {
		return nil, err
	}
	if !safeID.MatchString(p.CertificateID) {
		return nil, errors.New("ungültige Zertifikats-ID")
	}
	rec := &Record{Received: time.Now().UTC(), From: from, ID: p.CertificateID, Kind: p.Kind, Result: p.Result, Standard: p.Standard,
		Host: p.Host, Operator: p.Operator, Customer: p.Customer, Asset: p.AssetTag, KeyFP: cert.Fingerprint(mustHex(env.PublicKey))}
	if d := p.Device; d != nil {
		rec.Model, rec.Serial, rec.Size = d.Model, d.Serial, d.Size
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jp := filepath.Join(s.Dir, "zertifikate", p.CertificateID+".json")
	if _, err := os.Stat(jp); err == nil {
		return rec, nil // bereits vorhanden (erneute Zustellung)
	}
	if err := os.WriteFile(jp, b, 0o644); err != nil {
		return nil, err
	}
	_ = os.WriteFile(filepath.Join(s.Dir, "zertifikate", p.CertificateID+".html"), []byte(cert.RenderHTML(p, env)), 0o644)
	line, _ := json.Marshal(rec)
	f, err := os.OpenFile(filepath.Join(s.Dir, "index.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return rec, err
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

func (s *Server) dashboard() string {
	recs := s.Records()
	ok, bad := 0, 0
	for _, r := range recs {
		if r.Result == "ERFOLGREICH" {
			ok++
		} else {
			bad++
		}
	}
	e := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html><html lang="de-AT"><head><meta charset="utf-8"><title>fpt Zentrale</title><meta http-equiv="refresh" content="30">
<style>body{font:14px/1.4 system-ui,sans-serif;margin:24px;color:#1f2328;background:#f6f8fa}h1{margin:0}.k{display:inline-block;background:#fff;border:1px solid #d0d7de;border-radius:8px;padding:10px 16px;margin:12px 10px 12px 0}
.k b{font-size:22px;display:block}table{border-collapse:collapse;width:100%%;background:#fff}td,th{border-bottom:1px solid #d0d7de;padding:6px 8px;text-align:left}th{background:#f6f8fa}
.ok{color:#1a7f37;font-weight:600}.bad{color:#cf222e;font-weight:600}input{padding:6px 10px;width:320px;border:1px solid #d0d7de;border-radius:6px}.m{font-family:ui-monospace,monospace;font-size:12px}</style></head><body>
<h1>fpt Zentrale – Löschungen</h1><div class="m" style="color:#57606a">Ordner %s · TLS-Fingerabdruck %s</div>
<div class="k"><b>%d</b>Zertifikate</div><div class="k"><b class="ok">%d</b>erfolgreich</div><div class="k"><b class="bad">%d</b>fehlgeschlagen</div>
<p><input id="q" placeholder="Suchen (Seriennummer, Modell, Kunde …)" oninput="f()"> &nbsp; <a href="/export.csv">CSV-Export</a> · aktualisiert sich alle 30 s</p>
<table id="t"><tr><th>Empfangen</th><th>Modell</th><th>Seriennummer</th><th>Größe</th><th>Ergebnis</th><th>Verfahren</th><th>Rechner</th><th>Kunde / Inventar</th><th>Zertifikat</th></tr>`,
		e(s.Dir), s.Fingerprint[:16]+"…", len(recs), ok, bad)
	for _, r := range recs {
		cls := "ok"
		if r.Result != "ERFOLGREICH" {
			cls = "bad"
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td class="m">%s</td><td>%s</td><td class="%s">%s</td><td>%s</td><td>%s</td><td>%s</td><td><a href="/zertifikat/%s.html">anzeigen</a> · <a href="/zertifikat/%s.json">JSON</a></td></tr>`,
			r.Received.Local().Format("02.01.2006 15:04"), e(r.Model), e(r.Serial), human(r.Size), cls, e(r.Result), e(r.Standard), e(r.Host),
			e(strings.Trim(r.Customer+" / "+r.Asset, " /")), r.ID, r.ID)
	}
	b.WriteString(`</table><script>function f(){const q=document.getElementById('q').value.toLowerCase();for(const tr of document.querySelectorAll('#t tr:not(:first-child)'))tr.style.display=tr.textContent.toLowerCase().includes(q)?'':'none'}</script></body></html>`)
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

// Upload sendet ein Zertifikat (JSON-Datei) an die Zentrale: fpts://HOST:PORT?fp=…&t=…
func Upload(reportURL string, certJSON []byte) error {
	u, err := url.Parse(reportURL)
	if err != nil || u.Scheme != "fpts" || u.Host == "" {
		return errors.New("Adresse der Zentrale muss fpts://HOST:PORT?fp=…&t=… lauten (zeigt „fpt fleet server“ an)")
	}
	fp := strings.ToLower(strings.ReplaceAll(u.Query().Get("fp"), ":", ""))
	tok := u.Query().Get("t")
	if tok == "" {
		tok = strings.Trim(u.Path, "/")
	}
	if fp == "" || tok == "" {
		return errors.New("Fingerabdruck (fp=) und Zugangsschlüssel (t=) fehlen in der Adresse der Zentrale")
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
	cl := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try*try) * 3 * time.Second)
		}
		req, _ := http.NewRequest("POST", "https://"+u.Host+"/v1/report", bytes.NewReader(certJSON))
		req.Header.Set("X-FPT-Token", tok)
		req.Header.Set("Content-Type", "application/json")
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
		if resp.StatusCode == 401 || resp.StatusCode == 422 {
			break // nicht wiederholen
		}
	}
	return last
}
