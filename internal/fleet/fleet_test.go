package fleet

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/cert"
)

func startServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	go s.ServeTLS(ln)
	t.Cleanup(func() { ln.Close() })
	return s, ln.Addr().String(), dir
}

func signedCert(t *testing.T, serial, result string) []byte {
	t.Helper()
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	p := cert.NewPayload("disk-wipe", "fpt", "test")
	p.Device = &cert.DeviceSection{Model: "Testplatte", Serial: serial, Size: 1e12}
	p.Standard, p.Result = "NIST", result
	files, err := cert.Write(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(files[0])
	return b
}

func TestServerStoresVerifiedCertificates(t *testing.T) {
	s, addr, _ := startServer(t)
	url := s.ReportURL(addr)
	if err := Upload(url, signedCert(t, "SN-1", "ERFOLGREICH")); err != nil {
		t.Fatal(err)
	}
	if err := Upload(url, signedCert(t, "SN-2", "FEHLGESCHLAGEN")); err != nil {
		t.Fatal(err)
	}
	// manipuliertes Zertifikat wird abgewiesen
	bad := strings.Replace(string(signedCert(t, "SN-3", "ERFOLGREICH")), "SN-3", "SN-X", 1)
	if err := Upload(url, []byte(bad)); err == nil {
		t.Fatal("manipuliertes Zertifikat angenommen")
	}
	// falscher Zugangsschlüssel / falscher Fingerabdruck
	if err := Upload(strings.Replace(url, "/"+s.Token, "/falsch", 1), signedCert(t, "SN-4", "ERFOLGREICH")); err == nil {
		t.Fatal("falscher Zugangsschlüssel angenommen")
	}
	if err := Upload(strings.Replace(url, "fp="+s.Fingerprint, "fp="+strings.Repeat("0", 64), 1), signedCert(t, "SN-5", "ERFOLGREICH")); err == nil {
		t.Fatal("falscher Fingerabdruck akzeptiert")
	}
	// alte Form mit &t= funktioniert weiterhin
	if err := Upload(fmt.Sprintf("fpts://%s?fp=%s&t=%s", addr, s.Fingerprint, s.Token), signedCert(t, "SN-6", "ERFOLGREICH")); err != nil {
		t.Fatal(err)
	}
	recs := s.Records()
	if len(recs) != 3 || recs[0].Serial != "SN-6" {
		t.Fatalf("Einträge: %+v", recs)
	}
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	get := func(p string) (int, string) {
		r, err := cl.Get("https://" + addr + p)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if c, _ := get("/"); c != 401 {
		t.Fatalf("Übersicht ohne Schlüssel: %d", c)
	}
	if c, b := get("/?t=" + s.Token); c != 200 || !strings.Contains(b, "SN-1") || !strings.Contains(b, "SN-2") {
		t.Fatalf("Übersicht: %d", c)
	}
	if _, b := get("/export.csv?t=" + s.Token); !strings.Contains(b, "SN-1") || !strings.Contains(b, "FEHLGESCHLAGEN") {
		t.Fatalf("CSV:\n%s", b)
	}
	if c, b := get("/zertifikat/" + recs[2].ID + ".html?t=" + s.Token); c != 200 || !strings.Contains(b, "SN-1") {
		t.Fatalf("Zertifikat: %d", c)
	}
	if c, _ := get("/zertifikat/..%2f..%2fzentrale-tls.pem?t=" + s.Token); c == 200 {
		t.Fatal("Pfad-Ausbruch möglich")
	}
	// Schlüssel und Fingerabdruck bleiben nach Neustart gleich
	s2, err := Open(s.Dir)
	if err != nil || s2.Fingerprint != s.Fingerprint || s2.Token != s.Token {
		t.Fatal("Zentrale-Schlüssel nicht dauerhaft")
	}
}

func TestBootHandler(t *testing.T) {
	s, _, _ := startServer(t)
	s.SetBootFiles([]byte("KERNEL"), []byte("INITRD"))
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go http.Serve(ln, s.BootHandler("http://"+ln.Addr().String(), "fpt.auto=wipe fpt.report=fpts://x"))
	r, err := http.Get("http://" + ln.Addr().String() + "/boot.ipxe")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.HasPrefix(string(b), "#!ipxe") || !strings.Contains(string(b), "fpt.auto=wipe") || !strings.Contains(string(b), "/vmlinuz") {
		t.Fatalf("boot.ipxe:\n%s", b)
	}
	r, _ = http.Get("http://" + ln.Addr().String() + "/initrd.img")
	b, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if string(b) != "INITRD" {
		t.Fatalf("initrd %q", b)
	}
}
