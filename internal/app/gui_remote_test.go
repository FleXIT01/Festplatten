package app

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
)

// Fernbedienung ohne Netzwerkadresse beim Start (Live-System: Kabel oder USB-Tethering erst
// danach): früher stand dann https://127.0.0.1 im QR-Code – am Handy ist das das Handy selbst.
// Jetzt kommt 127.0.0.1 nie in einen Link fürs Handy; eine später auftauchende Adresse wird
// erkannt, erlaubt, ins Zertifikat aufgenommen und angezeigt.
func TestRemoteLateNetwork(t *testing.T) {
	var mu sync.Mutex
	var cur []net.IP
	old := lanIPsFn
	lanIPsFn = func() []net.IP { mu.Lock(); defer mu.Unlock(); return cur }
	defer func() { lanIPsFn = old }()

	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := &guiServer{token: "abc", quit: make(chan struct{})}
	defer close(s.quit)
	tl, first, err := s.startRemote(ln)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if !strings.Contains(first, "127.0.0.1") { // nur für diesen Rechner, nie im QR-Code
		t.Fatalf("Startlink ohne Netz: %s", first)
	}
	lan := net.JoinHostPort("192.168.42.17", port)
	if s.remoteHostOK(lan) {
		t.Fatal("unbekannte Adresse vorab erlaubt")
	}
	if urls, _ := s.remoteRefresh(lanIPsFn()); len(urls) != 0 {
		t.Fatalf("ohne Netz Links erzeugt: %v", urls)
	}

	mu.Lock()
	cur = []net.IP{net.IPv4(192, 168, 42, 17).To4()} // Handy per USB-Tethering angesteckt
	mu.Unlock()
	urls, err := s.remoteRefresh(lanIPsFn())
	if err != nil {
		t.Fatal(err)
	}
	pin := s.remote.pin
	if len(pin) != 22 || len(urls) != 1 || urls[0] != "https://"+lan+"/?t=abc&k="+pin {
		t.Fatalf("Links nach Netzwerkverbindung: %v", urls)
	}
	if !s.remoteHostOK(lan) || !s.remoteHostOK(net.JoinHostPort("127.0.0.1", port)) {
		t.Fatal("neue Adresse oder 127.0.0.1 nicht erlaubt")
	}
	if again, _ := s.remoteRefresh(lanIPsFn()); len(again) != 0 {
		t.Fatalf("gleiche Adresse erneut gemeldet: %v", again)
	}
	// Das Zertifikat, das der Server ausliefert, enthält jetzt die neue Adresse.
	go func() {
		if c, err := tl.Accept(); err == nil {
			_ = c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	conn, err := tls.Dial("tcp", net.JoinHostPort("127.0.0.1", port), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	leaf := conn.ConnectionState().PeerCertificates[0]
	if err := leaf.VerifyHostname("192.168.42.17"); err != nil {
		t.Fatalf("Zertifikat ohne neue Adresse: %v", err)
	}
	if err := leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Fatalf("Zertifikat ohne 127.0.0.1: %v", err)
	}
	// Das Kennwort k im QR-Code passt zum ausgelieferten Schlüssel (Android-App prüft so) und bleibt
	// gleich, obwohl das Zertifikat für die neue Adresse neu ausgestellt wurde.
	h := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	if got := base64.RawURLEncoding.EncodeToString(h[:16]); got != pin {
		t.Fatalf("Kennwort k %s passt nicht zum Schlüssel des Servers (%s)", pin, got)
	}
}
