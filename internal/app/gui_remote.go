package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"net"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

// Fernbedienung der Oberfläche (z. B. Live-System ohne Bildschirmbrowser): HTTPS mit eigenem,
// selbstsigniertem Zertifikat auf allen Netzwerkschnittstellen, Zugangsschlüssel im Link,
// QR-Code im Terminal zum Öffnen am Handy oder Laptop.

// remoteTLS erzeugt ein kurzlebiges Zertifikat für die angegebenen Adressen.
func remoteTLS(ips []net.IP) (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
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

// startRemote richtet die Fernbedienung ein: TLS-Listener, erlaubte Host-Angaben, Ausgabe mit QR-Code.
func (s *guiServer) startRemote(ln net.Listener) (net.Listener, string, error) {
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	ips := lanIPs()
	host, _, _ := net.SplitHostPort(ln.Addr().String())
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		ips = []net.IP{ip} // fest angegebene Adresse
	}
	all := append([]net.IP{net.IPv4(127, 0, 0, 1)}, ips...)
	cert, fp, err := remoteTLS(all)
	if err != nil {
		return nil, "", err
	}
	s.allowed = map[string]bool{}
	for _, ip := range all {
		s.allowed[net.JoinHostPort(ip.String(), port)] = true
	}
	if h, err := os.Hostname(); err == nil {
		s.allowed[net.JoinHostPort(h, port)] = true
	}
	var urls []string
	for _, ip := range ips {
		urls = append(urls, "https://"+net.JoinHostPort(ip.String(), port)+"/?t="+s.token)
	}
	if len(urls) == 0 {
		urls = []string{"https://" + net.JoinHostPort("127.0.0.1", port) + "/?t=" + s.token}
	}
	ui.Header("Fernbedienung")
	ui.Warn("Wer diesen Link kennt, kann alle Laufwerke dieses Rechners bedienen – nur in vertrauenswürdigen Netzen verwenden.")
	if c, err := qr.Encode(urls[0]); err == nil {
		ui.Printf("%s\n", c.Terminal())
	}
	for _, u := range urls {
		ui.OK("Oberfläche: %s", u)
	}
	ui.Info("QR-Code mit dem Handy scannen. Der Browser warnt einmal vor dem eigenen Zertifikat (Fingerabdruck %s…) – „Trotzdem fortfahren“.", fp[:16])
	ui.Info("Beenden mit Strg+C oder „Beenden“ in der Oberfläche.")
	return tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}), urls[0], nil
}

// remoteHostOK: bei Fernbedienung nur die eigenen Adressen (Schutz vor DNS-Rebinding).
func (s *guiServer) remoteHostOK(h string) bool {
	return s.allowed[h] || s.allowed[strings.ToLower(h)]
}
