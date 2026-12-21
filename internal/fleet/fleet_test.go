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
	if err := Upload(strings.Replace(url, "/"+s.ReportToken, "/falsch", 1), signedCert(t, "SN-4", "ERFOLGREICH")); err == nil {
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
	// Melde-Adresse (steht auch in boot.ipxe/grub.cfg): nur Melden, keine Übersicht/Export/Zertifikate.
	if strings.Contains(url, s.Token) || s.ReportToken == s.Token {
		t.Fatal("Hauptschlüssel steht in der Melde-Adresse")
	}
	for _, p := range []string{"/", "/export.csv", "/bericht.html", "/etiketten.html", "/zertifikat/" + recs[2].ID + ".json"} {
		if c, _ := get(p + "?t=" + s.ReportToken); c != 401 && c != 403 {
			t.Errorf("Melde-Schlüssel öffnet %s (Code %d)", p, c)
		}
	}
	// Schlüssel und Fingerabdruck bleiben nach Neustart gleich
	s2, err := Open(s.Dir)
	if err != nil || s2.Fingerprint != s.Fingerprint || s2.Token != s.Token || s2.ReportToken != s.ReportToken {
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

func signedCertFor(t *testing.T, serial, customer string) []byte {
	t.Helper()
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	p := cert.NewPayload("disk-wipe", "fpt", "test")
	p.Device = &cert.DeviceSection{Model: "Testplatte", Serial: serial, Size: 5e11}
	p.Standard, p.Result, p.Customer, p.AssetTag = "NIST", "ERFOLGREICH", customer, "INV-"+serial
	p.Computer = &cert.ComputerSection{Vendor: "LENOVO", Model: "ThinkPad T14", Serial: "PC-" + serial}
	files, err := cert.Write(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(files[0])
	return b
}

func TestAccessesFilterAndReport(t *testing.T) {
	s, addr, _ := startServer(t)
	tokA, err := s.AddAccess("Lager Wien")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := s.AddAccess("Lager Wien"); again != tokA {
		t.Fatal("vorhandener Zugang neu erzeugt")
	}
	if _, err := s.AddAccess("../böse<script>"); err == nil {
		t.Fatal("unsicherer Name angenommen")
	}
	urlA := fmt.Sprintf("fpts://%s/%s?fp=%s", addr, tokA, s.Fingerprint)
	if err := Upload(urlA, signedCertFor(t, "A-1", "Firma Huber")); err != nil {
		t.Fatal(err)
	}
	if err := Upload(s.ReportURL(addr), signedCertFor(t, "B-1", "Gemeinde Linz")); err != nil {
		t.Fatal(err)
	}
	if err := Upload(urlA, signedCertFor(t, "A-2", "Firma Huber")); err != nil {
		t.Fatal(err)
	}
	recs := s.Records()
	if len(recs) != 3 || recs[0].Via != "Lager Wien" || recs[1].Via != "zentrale" || recs[0].PC() != "LENOVO ThinkPad T14 SN PC-A-2" {
		t.Fatalf("Zugang nicht vermerkt: %+v", recs)
	}
	// Filter
	if n := len(s.Filtered(Filter{Customer: "Firma Huber"})); n != 2 {
		t.Fatalf("Kundenfilter: %d", n)
	}
	if n := len(s.Filtered(Filter{Q: "b-1"})); n != 1 {
		t.Fatalf("Suche: %d", n)
	}
	tomorrow := time.Now().AddDate(0, 0, 1)
	if n := len(s.Filtered(Filter{From: tomorrow})); n != 0 {
		t.Fatalf("Zeitraum: %d", n)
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
	// Sammelbericht je Kunde, auch über einen benannten Zugang abrufbar
	c, b := get("/bericht.html?t=" + tokA + "&kunde=Firma+Huber")
	if c != 200 || !strings.Contains(b, "Löschnachweis") || !strings.Contains(b, "A-1") || !strings.Contains(b, "A-2") || strings.Contains(b, "B-1") {
		t.Fatalf("Sammelbericht %d:\n%s", c, b)
	}
	if _, b := get("/etiketten.html?t=" + s.Token + "&kunde=Firma+Huber&format=62x29"); strings.Count(b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 45`) != 2 || strings.Count(b, `class="b"`) != 2 || !strings.Contains(b, "A-2") {
		t.Fatalf("Etiketten:\n%s", b)
	}
	if _, b := get("/export.csv?t=" + s.Token + "&kunde=Gemeinde+Linz"); !strings.Contains(b, "B-1") || strings.Contains(b, "A-1") {
		t.Fatalf("CSV gefiltert:\n%s", b)
	}
	if _, b := get("/?t=" + s.Token + "&q=a-2"); !strings.Contains(b, "A-2") || strings.Contains(b, ">A-1<") {
		t.Fatal("Übersicht gefiltert")
	}
	// Widerruf gilt sofort
	if err := s.RemoveAccess("Lager Wien"); err != nil {
		t.Fatal(err)
	}
	if err := Upload(urlA, signedCertFor(t, "A-3", "Firma Huber")); err == nil {
		t.Fatal("widerrufener Zugang angenommen")
	}
	if c, _ := get("/?t=" + tokA); c != 401 {
		t.Fatalf("widerrufener Zugang sieht Übersicht: %d", c)
	}
}
