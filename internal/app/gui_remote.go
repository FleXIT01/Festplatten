package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// Fernbedienung der Oberfläche (z. B. Live-System ohne Bildschirmbrowser): HTTPS mit eigenem,
// selbstsigniertem Zertifikat auf allen Netzwerkschnittstellen, Zugangsschlüssel im Link,
// QR-Code im Terminal zum Öffnen am Handy oder Laptop.

// remoteTLS erzeugt ein kurzlebiges Zertifikat für die angegebenen Adressen. Der Schlüssel bleibt
// für die ganze Sitzung derselbe (auch wenn neue Adressen ein neues Zertifikat verlangen): Die
// Android-App prüft ihn anhand des Kennworts „k“ im QR-Code (remotePin) und braucht so keine Warnung.
func remoteTLS(ips []net.IP, key *ecdsa.PrivateKey) (tls.Certificate, string, error) {
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "fpt " + host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 1, 0), IPAddresses: ips, DNSNames: []string{host},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	fp := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, hex.EncodeToString(fp[:]), nil
}

// remotePin: erste 16 Bytes des SHA-256 über den öffentlichen Schlüssel (SubjectPublicKeyInfo),
// Base64url ohne Auffüllung – 22 Zeichen, damit der QR-Code klein bleibt.
func remotePin(key *ecdsa.PrivateKey) (string, error) {
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(spki)
	return base64.RawURLEncoding.EncodeToString(h[:16]), nil
}

// lanIPs liefert die IPv4-Adressen dieses Rechners im Netz (ohne Loopback).
func lanIPs() []net.IP {
	var out []net.IP
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n.IP.To4())
			}
		}
	}
	return out
}

// lanIPsFn ist im Test austauschbar.
var lanIPsFn = lanIPs

// remoteState: Die Fernbedienung startet im Live-System oft, bevor der Rechner eine Adresse hat
// (Netzwerkkabel später angesteckt, USB-Tethering am Handy erst danach eingeschaltet, DHCP langsam).
// Ein QR-Code mit 127.0.0.1 führte das Handy dann zu sich selbst („nicht erreichbar“). Deshalb
// beobachtet fpt die Adressen: Neue Adressen werden erlaubt, ins Zertifikat aufgenommen und mit
// eigenem QR-Code angezeigt.
type remoteState struct {
	mu    sync.RWMutex
	port  string
	fixed bool            // fest angegebene Adresse (--listen IP:PORT): nicht beobachten
	known map[string]bool // bereits angezeigte Adressen
	ips   []net.IP        // Adressen im Zertifikat (127.0.0.1 zuerst)
	cert  *tls.Certificate
	fp    string
	key   *ecdsa.PrivateKey // bleibt für die Sitzung gleich
	pin   string            // Kennwort des Schlüssels für die Android-App (Parameter k)
}

// remoteRefresh nimmt neu aufgetauchte Adressen auf und liefert deren Links (leer: nichts Neues).
func (s *guiServer) remoteRefresh(ips []net.IP) ([]string, error) {
	rs := s.remote
	rs.mu.Lock()
	defer rs.mu.Unlock()
	var fresh []net.IP
	for _, ip := range ips {
		if !rs.known[ip.String()] {
			fresh = append(fresh, ip)
		}
	}
	if len(fresh) == 0 && rs.cert != nil {
		return nil, nil
	}
	all := append(append([]net.IP{}, rs.ips...), fresh...)
	if len(all) == 0 {
		all = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	if rs.key == nil {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		pin, err := remotePin(key)
		if err != nil {
			return nil, err
		}
		rs.key, rs.pin = key, pin
	}
	cert, fp, err := remoteTLS(all, rs.key)
	if err != nil {
		return nil, err
	}
	rs.cert, rs.fp, rs.ips = &cert, fp, all
	var urls []string
	for _, ip := range fresh {
		rs.known[ip.String()] = true
		s.allowed[net.JoinHostPort(ip.String(), rs.port)] = true
		urls = append(urls, "https://"+net.JoinHostPort(ip.String(), rs.port)+"/?t="+s.token+"&k="+rs.pin)
	}
	return urls, nil
}

// showRemote gibt QR-Code und Links für neue Adressen aus.
func (s *guiServer) showRemote(urls []string) {
	if len(urls) == 0 {
		return
	}
	if c, err := qr.Encode(urls[0]); err == nil {
		ui.Printf("%s\n", c.Terminal())
	}
	for _, u := range urls {
		ui.OK("Oberfläche: %s", u)
	}
	s.remote.mu.RLock()
	fp := s.remote.fp
	s.remote.mu.RUnlock()
	ui.Info("QR-Code mit dem Handy scannen. Der Browser warnt einmal vor dem eigenen Zertifikat (Fingerabdruck %s…) – „Trotzdem fortfahren“.", fp[:16])
}

// noNetworkHint erklärt, warum (noch) kein QR-Code erscheint.
func noNetworkHint() {
	ui.Warn("Dieser Rechner hat noch keine Netzwerkadresse – deshalb noch kein QR-Code.")
	showNetDiagnosis()
	ui.Info("Netzwerkkabel anstecken (gleiches Netz wie das Handy) oder das Handy per USB-Kabel anschließen und dort „USB-Tethering“ einschalten (iPhone: „Persönlicher Hotspot“ einschalten und „Vertrauen“ tippen). Der QR-Code erscheint dann hier von selbst.")
}

// startRemote richtet die Fernbedienung ein: TLS-Listener, erlaubte Host-Angaben, Ausgabe mit QR-Code.
func (s *guiServer) startRemote(ln net.Listener) (net.Listener, string, error) {
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	s.allowed = map[string]bool{}
	s.remote = &remoteState{port: port, known: map[string]bool{}}
	loop := net.IPv4(127, 0, 0, 1)
	s.allowed[net.JoinHostPort(loop.String(), port)] = true
	s.remote.known[loop.String()] = true // nur für diesen Rechner selbst – nie im QR-Code
	s.remote.ips = []net.IP{loop}
	if h, err := os.Hostname(); err == nil {
		s.allowed[net.JoinHostPort(h, port)] = true
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		ips = []net.IP{ip} // fest angegebene Adresse
		s.remote.fixed = true
	} else {
		ips = lanIPsFn()
	}
	urls, err := s.remoteRefresh(ips)
	if err != nil {
		return nil, "", err
	}
	ui.Header("Fernbedienung")
	ui.Warn("Wer diesen Link kennt, kann alle Laufwerke dieses Rechners bedienen – nur in vertrauenswürdigen Netzen verwenden.")
	first := "https://" + net.JoinHostPort(loop.String(), port) + "/?t=" + s.token
	if s.remote.fixed && len(urls) == 0 { // ausdrücklich gewählte Adresse (auch 127.0.0.1) wird angezeigt
		urls = []string{"https://" + net.JoinHostPort(ips[0].String(), port) + "/?t=" + s.token + "&k=" + s.remote.pin}
	}
	if len(urls) > 0 {
		first = urls[0]
		s.showRemote(urls)
	} else {
		noNetworkHint()
	}
	ui.Info("Beenden mit Strg+C oder „Beenden“ in der Oberfläche.")
	if !s.remote.fixed {
		go s.watchRemote()
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		s.remote.mu.RLock()
		defer s.remote.mu.RUnlock()
		return s.remote.cert, nil
	}}
	return tls.NewListener(ln, cfg), first, nil
}

// watchRemote zeigt Adressen an, die nach dem Start dazukommen (Kabel, USB-Tethering, WLAN-Stick).
func (s *guiServer) watchRemote() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-t.C:
		}
		urls, err := s.remoteRefresh(lanIPsFn())
		if err != nil || len(urls) == 0 {
			continue
		}
		ui.Println("")
		ui.OK("Netzwerkverbindung erkannt.")
		s.showRemote(urls)
	}
}

// remoteHostOK: bei Fernbedienung nur die eigenen Adressen (Schutz vor DNS-Rebinding).
func (s *guiServer) remoteHostOK(h string) bool {
	if s.remote != nil {
		s.remote.mu.RLock()
		defer s.remote.mu.RUnlock()
	}
	return s.allowed[h] || s.allowed[strings.ToLower(h)]
}
