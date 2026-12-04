package tsa_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/tsa"
	"github.com/flexit01/festplatten/internal/tsa/tsatest"
)

func TestStampAndVerify(t *testing.T) {
	a := tsatest.New()
	defer a.Close()
	fixed := time.Now().UTC().Truncate(time.Second)
	a.Now = func() time.Time { return fixed }
	data := []byte(`{"payload":"Löschzertifikat"}`)
	resp, inf, err := tsa.Stamp(a.URL(), data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !inf.Time.Equal(fixed) || !strings.Contains(inf.Signer, "fpt Test-Zeitstempel") {
		t.Fatalf("Inhalt: %+v", inf)
	}
	if inf.Trusted { // Test-Stammstelle ist nicht im Systemspeicher
		t.Error("unbekannte Stammstelle als vertrauenswürdig gemeldet")
	}
	// Später prüfen: gegen die Stammstelle vertrauenswürdig, gegen veränderte Daten ungültig.
	inf2, err := tsa.Verify(resp, data, a.Roots())
	if err != nil || !inf2.Trusted || !inf2.Time.Equal(fixed) {
		t.Fatalf("Prüfung mit Stammstelle: %+v %v", inf2, err)
	}
	changed := bytes.Replace(data, []byte("Lösch"), []byte("Losch"), 1)
	if _, err := tsa.Verify(resp, changed, nil); !errors.Is(err, tsa.ErrMismatch) {
		t.Fatalf("veränderte Datei nicht erkannt: %v", err)
	}
}

// Ein Dienst, der die TSTInfo nach dem Signieren ändert (z. B. die Zeit), oder dessen Antwort zu einer
// anderen Anfrage gehört, wird abgelehnt.
func TestRejectsTamperedAndReplayed(t *testing.T) {
	data := []byte("zertifikat")
	a := tsatest.New()
	defer a.Close()
	a.Tamper = func(tst []byte) []byte {
		// Jahr 2026 → 2025 in der GeneralizedTime
		return bytes.Replace(tst, []byte("2026"), []byte("2025"), 1)
	}
	a.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	if _, _, err := tsa.Stamp(a.URL(), data, nil); err == nil || !strings.Contains(err.Error(), "manipuliert") {
		t.Fatalf("manipulierte Zeit angenommen: %v", err)
	}
	b := tsatest.New()
	defer b.Close()
	b.BadNonce = true
	if _, _, err := tsa.Stamp(b.URL(), data, nil); !errors.Is(err, tsa.ErrMismatch) {
		t.Fatalf("fremde Antwort (Zufallszahl) angenommen: %v", err)
	}
	if _, err := tsa.Verify([]byte("kein asn1"), data, nil); err == nil {
		t.Fatal("Unsinn angenommen")
	}
}

// Gegenprobe mit einem echten Werkzeug: OpenSSL ist Zeitstempeldienst, fpt prüft die Antwort –
// und OpenSSL prüft eine von fpt geholte Antwort.
func TestOpenSSLInterop(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl nicht installiert")
	}
	dir := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("openssl", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("openssl %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	// Stammstelle und TSA-Zertifikat (RSA, damit auch dieser Signaturweg geprüft ist)
	os.WriteFile(filepath.Join(dir, "ext.cnf"), []byte("[tsa]\nextendedKeyUsage=critical,timeStamping\nkeyUsage=critical,digitalSignature\n"), 0o644)
	run("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", "ca.key", "-out", "ca.pem", "-days", "2", "-subj", "/CN=Interop-CA")
	run("req", "-newkey", "rsa:2048", "-nodes", "-keyout", "tsa.key", "-out", "tsa.csr", "-subj", "/CN=Interop-TSA")
	run("x509", "-req", "-in", "tsa.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-out", "tsa.pem", "-days", "2", "-extfile", "ext.cnf", "-extensions", "tsa")
	os.WriteFile(filepath.Join(dir, "ts.cnf"), []byte(`[ tsa ]
default_tsa = tsa_config1
[ tsa_config1 ]
dir = .
serial = ./serial
signer_cert = ./tsa.pem
certs = ./ca.pem
signer_key = ./tsa.key
signer_digest = sha256
default_policy = 1.2.3.4.1
digests = sha256
accuracy = secs:1
ess_cert_id_alg = sha256
`), 0o644)
	os.WriteFile(filepath.Join(dir, "serial"), []byte("01\n"), 0o644)
	data := []byte("fpt-Zertifikat für die Gegenprobe")
	os.WriteFile(filepath.Join(dir, "data.json"), data, 0o644)
	sum := sha256.Sum256(data)
	req, _, err := tsa.Request(sum[:])
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "req.tsq"), req, 0o644)
	run("ts", "-query", "-in", "req.tsq", "-text") // OpenSSL versteht unsere Anfrage
	run("ts", "-reply", "-config", "ts.cnf", "-queryfile", "req.tsq", "-out", "resp.tsr")
	resp, _ := os.ReadFile(filepath.Join(dir, "resp.tsr"))
	ca, _ := os.ReadFile(filepath.Join(dir, "ca.pem"))
	roots := x509Pool(t, ca)
	inf, err := tsa.Verify(resp, data, roots)
	if err != nil {
		t.Fatalf("fpt lehnt OpenSSL-Zeitstempel ab: %v", err)
	}
	if !inf.Trusted || inf.Accuracy != time.Second || inf.Policy != "1.2.3.4.1" {
		t.Fatalf("Inhalt: %+v", inf)
	}
	if _, err := tsa.Verify(resp, append(data, '!'), roots); !errors.Is(err, tsa.ErrMismatch) {
		t.Fatalf("veränderte Daten: %v", err)
	}
	// Umgekehrt: Antwort des fpt-Testdienstes mit OpenSSL prüfen.
	a := tsatest.New()
	defer a.Close()
	fresp, _, err := tsa.Stamp(a.URL(), data, nil)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "fpt.tsr"), fresp, 0o644)
	os.WriteFile(filepath.Join(dir, "fptroot.pem"), pemCert(a.Root.Raw), 0o644)
	out := run("ts", "-verify", "-in", "fpt.tsr", "-data", "data.json", "-CAfile", "fptroot.pem")
	if !strings.Contains(string(out), "Verification: OK") {
		t.Fatalf("OpenSSL: %s", out)
	}
}
