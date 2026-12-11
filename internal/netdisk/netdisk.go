// Package netdisk stellt Laufwerke über das Netzwerk bereit (fpt serve) und
// greift entfernt darauf zu (fpt://…). Transport: TLS mit Zertifikats-Pinning
// und Zugangsschlüssel; ausschließlich lesend.
package netdisk

import (
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// DevInfo beschreibt ein freigegebenes Laufwerk.
type DevInfo struct {
	Index  int    `json:"index"`
	Path   string `json:"path"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Size   int64  `json:"size"`
	Sector int    `json:"sector"`
}

// Server gibt Laufwerke frei.
type Server struct {
	Devices     []disk.Device
	Infos       []DevInfo
	Token       string
	Fingerprint string
	Log         func(string, ...interface{})
	cert        tls.Certificate
	mu          sync.Mutex
	bytes       int64
}

func selfSigned() (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "fpt serve " + host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	fp := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, hex.EncodeToString(fp[:]), nil
}

// NewServer erzeugt Zertifikat und Zugangsschlüssel.
func NewServer(devs []disk.Device, infos []DevInfo) (*Server, error) {
	c, fp, err := selfSigned()
	if err != nil {
		return nil, err
	}
	tok := make([]byte, 16)
	_, _ = rand.Read(tok)
	return &Server{Devices: devs, Infos: infos, Token: hex.EncodeToString(tok), Fingerprint: fp, cert: c}, nil
}

func (s *Server) auth(w http.ResponseWriter, r *http.Request) bool {
	t := r.Header.Get("X-FPT-Token")
	if subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) != 1 {
		http.Error(w, "Zugangsschlüssel falsch", http.StatusUnauthorized)
		if s.Log != nil {
			s.Log("abgewiesener Zugriff von %s", r.RemoteAddr)
		}
		return false
	}
	return true
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/devices", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Infos)
	})
	mux.HandleFunc("/v1/read", func(w http.ResponseWriter, r *http.Request) {
		if !s.auth(w, r) {
			return
		}
		q := r.URL.Query()
		idx, _ := strconv.Atoi(q.Get("dev"))
		off, err1 := strconv.ParseInt(q.Get("off"), 10, 64)
		n, err2 := strconv.Atoi(q.Get("len"))
		if idx < 0 || idx >= len(s.Devices) || err1 != nil || err2 != nil || n <= 0 || n > 16<<20 || off < 0 {
			http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
			return
		}
		d := s.Devices[idx]
		if off >= d.Size() {
			http.Error(w, "hinter Laufwerksende", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		if off+int64(n) > d.Size() {
			n = int(d.Size() - off)
		}
		buf := disk.AlignedBuf(n)
		if err := disk.ReadFull(d, buf, off); err != nil {
			// E/A-Fehler (defekter Sektor) an den Client melden – dieser behandelt ihn wie lokal
			w.Header().Set("X-FPT-IOError", "1")
			http.Error(w, "E/A-Fehler: "+err.Error(), http.StatusBadGateway)
			return
		}
		s.mu.Lock()
		s.bytes += int64(n)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && q.Get("z") == "1" {
			w.Header().Set("Content-Encoding", "gzip")
			zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
			zw.Write(buf)
			zw.Close()
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(n))
		w.Write(buf)
	})
	return mux
}

// Serve lauscht auf addr (z. B. ":7777").
func (s *Server) Serve(addr string, stop <-chan struct{}) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.ServeListener(ln, stop)
}

// ServeListener nutzt einen vorhandenen Listener.
func (s *Server) ServeListener(ln net.Listener, stop <-chan struct{}) error {
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 15 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12}}
	if stop != nil {
		go func() { <-stop; srv.Close() }()
	}
	err := srv.ServeTLS(ln, "", "")
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

// BytesServed liefert die übertragene Datenmenge.
func (s *Server) BytesServed() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes
}

// ---------- Client ----------

// ErrIO kennzeichnet entfernte Lesefehler (defekte Sektoren).
var ErrIO = errors.New("entfernter E/A-Fehler")

// Remote ist ein entferntes Laufwerk.
type Remote struct {
	base     string
	token    string
	info     DevInfo
	client   *http.Client
	compress bool
	mu       sync.Mutex
	cache    map[int64][]byte
	order    []int64
}

const chunk = 1 << 20

// Dial verbindet sich: spec = fpt://HOST:PORT/INDEX?fp=FINGERABDRUCK[&token=…][&z=1]
func Dial(spec string) (*Remote, error) {
	return DialWithToken(spec, os.Getenv("FPT_TOKEN"))
}

// DialWithToken hält Anmeldedaten bei parallelen Verbindungen getrennt.
func DialWithToken(spec, token string) (*Remote, error) {
	u, err := url.Parse(spec)
	if err != nil || u.Scheme != "fpt" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("Adresse muss fpt://HOST:PORT/NR?fp=FINGERABDRUCK lauten")
	}
	q := u.Query()
	fp := strings.ToLower(strings.ReplaceAll(q.Get("fp"), ":", ""))
	tok := q.Get("token")
	if tok == "" {
		tok = token
	}
	if fp == "" || tok == "" {
		return nil, fmt.Errorf("Fingerabdruck (fp=…) und Zugangsschlüssel (token=… oder FPT_TOKEN) erforderlich – beide zeigt 'fpt serve' an")
	}
	idx := 0
	if path := strings.Trim(u.Path, "/"); path != "" {
		var err error
		idx, err = strconv.Atoi(path)
		if err != nil || idx < 0 {
			return nil, fmt.Errorf("Ungültige Laufwerksnummer in der Rettungsadresse")
		}
	}
	tlsCfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("kein Zertifikat")
			}
			h := sha256.Sum256(raw[0])
			if hex.EncodeToString(h[:]) != fp {
				return errors.New("Zertifikats-Fingerabdruck stimmt nicht – möglicher Abhörversuch, Verbindung abgebrochen")
			}
			return nil
		}}
	r := &Remote{base: "https://" + u.Host, token: tok, compress: q.Get("z") == "1", cache: map[int64][]byte{},
		client: &http.Client{Timeout: 5 * time.Minute, Transport: &http.Transport{TLSClientConfig: tlsCfg, MaxIdleConnsPerHost: 4}}}
	req, err := http.NewRequest("GET", r.base+"/v1/devices", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-FPT-Token", tok)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Verbindung zu %s: %v", u.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("Server: %s", strings.TrimSpace(string(b)))
	}
	var infos []DevInfo
	if err := json.NewDecoder(resp.Body).Decode(&infos); err != nil {
		return nil, err
	}
	if idx < 0 || idx >= len(infos) {
		return nil, fmt.Errorf("Laufwerk %d nicht freigegeben (verfügbar: 0–%d)", idx, len(infos)-1)
	}
	r.info = infos[idx]
	if r.info.Size < 0 || r.info.Sector < 512 || r.info.Sector > 65536 || r.info.Sector&(r.info.Sector-1) != 0 {
		return nil, fmt.Errorf("Server meldet ungültige Laufwerksdaten (Größe %d, Sektor %d)", r.info.Size, r.info.Sector)
	}
	return r, nil
}

func (r *Remote) fetch(off int64, n int) ([]byte, error) {
	u := fmt.Sprintf("%s/v1/read?dev=%d&off=%d&len=%d", r.base, r.info.Index, off, n)
	if r.compress {
		u += "&z=1"
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("X-FPT-Token", r.token)
		resp, err := r.client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue // Netzwerkfehler: erneut versuchen
		}
		// höchstens n+1 Bytes lesen: ein fehlerhafter Server kann so keinen Speicher fluten
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(n)+1))
		resp.Body.Close()
		if resp.Header.Get("X-FPT-IOError") != "" {
			return nil, fmt.Errorf("%w: %s", ErrIO, strings.TrimSpace(string(b)))
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("Server %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
		}
		if err == nil && len(b) != n {
			// abgerissene oder fehlerhafte Antwort: nie als vollständig gelesen ausgeben
			err = fmt.Errorf("unvollständige Antwort (%d statt %d Bytes)", len(b), n)
		}
		if err != nil {
			lastErr = err
			continue
		}
		return b, nil
	}
	return nil, fmt.Errorf("Netzwerkfehler nach mehreren Versuchen: %v", lastErr)
}

// ReadAt liest mit Vorauslese-Puffer (1 MiB-Blöcke); bei Lesefehlern exakt.
func (r *Remote) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negativer Offset")
	}
	if off >= r.info.Size {
		return 0, io.EOF
	}
	n := len(p)
	var eof error
	if off+int64(n) > r.info.Size {
		n = int(r.info.Size - off)
		eof = io.EOF
	}
	if n > chunk {
		b, err := r.fetch(off, n)
		if err != nil {
			return 0, err
		}
		return copy(p, b), eof
	}
	done := 0
	for done < n {
		c := (off + int64(done)) / chunk * chunk
		r.mu.Lock()
		blk, ok := r.cache[c]
		r.mu.Unlock()
		if !ok {
			ln := int64(chunk)
			if c+ln > r.info.Size {
				ln = r.info.Size - c
			}
			b, err := r.fetch(c, int(ln))
			if err != nil {
				// Vorauslesen scheiterte (z. B. defekter Sektor) → genau den Bereich anfordern
				b2, err2 := r.fetch(off+int64(done), n-done)
				if err2 != nil {
					return done, err2
				}
				copy(p[done:n], b2)
				return n, eof
			}
			blk = b
			r.mu.Lock()
			if len(r.order) >= 16 {
				delete(r.cache, r.order[0])
				r.order = r.order[1:]
			}
			r.cache[c] = blk
			r.order = append(r.order, c)
			r.mu.Unlock()
		}
		from := off + int64(done) - c
		if from >= int64(len(blk)) {
			break
		}
		done += copy(p[done:n], blk[from:])
	}
	return n, eof
}

func (r *Remote) WriteAt(p []byte, off int64) (int, error) {
	return 0, errors.New("entfernte Laufwerke sind nur lesbar")
}
func (r *Remote) Size() int64             { return r.info.Size }
func (r *Remote) SectorSize() int         { return r.info.Sector }
func (r *Remote) PhysicalSectorSize() int { return r.info.Sector }
func (r *Remote) Sync() error             { return nil }
func (r *Remote) Close() error            { return nil }
func (r *Remote) Path() string {
	return "fpt://" + strings.TrimPrefix(r.base, "https://") + "/" + strconv.Itoa(r.info.Index)
}
func (r *Remote) IsFile() bool { return true }
func (r *Remote) Direct() bool { return false }
func (r *Remote) Fd() uintptr  { return 0 }

// Info liefert die Laufwerksdaten des Servers.
func (r *Remote) Info() DevInfo { return r.info }

func init() {
	disk.RegisterScheme("fpt://", func(spec string, o disk.OpenOptions) (disk.Device, error) { return Dial(spec) })
}
