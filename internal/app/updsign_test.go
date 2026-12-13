package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/updsign"
)

// signedRelease: Veröffentlichung mit SHA256SUMS.txt.sig (sig: nil = keine Signaturdatei).
func signedRelease(t *testing.T, version string, bin []byte, sign func([]byte) []byte) string {
	asset := updateAssetName(runtime.GOOS, runtime.GOARCH, "/x/fpt", runtime.Version(), false)
	h := sha256.Sum256(bin)
	sums := []byte(hex.EncodeToString(h[:]) + "  " + asset + "\n")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			assets := []map[string]string{
				{"name": asset, "browser_download_url": srv.URL + "/dl/" + asset},
				{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/SHA256SUMS.txt"},
			}
			if sign != nil {
				assets = append(assets, map[string]string{"name": updsign.SigName, "browser_download_url": srv.URL + "/dl/sig"})
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"tag_name": "v" + version, "html_url": srv.URL + "/r", "assets": assets})
		case "/dl/" + asset:
			w.Write(bin)
		case "/dl/SHA256SUMS.txt":
			w.Write(sums)
		case "/dl/sig":
			w.Write(sign(sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/latest"
}

// Mit eingebautem Schlüssel aktualisiert fpt nur signierte Veröffentlichungen: fehlende oder fremde
// Signatur → nichts ersetzt; gültige Signatur → ersetzt. Gleiches gilt für fpt-live.iso.
func TestSelfUpdateSigned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Probestart per Shell-Skript")
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	defer updsign.UseTestKey(pub)()
	dir := t.TempDir()
	exe := filepath.Join(dir, "fpt")
	old := []byte("#!/bin/sh\necho 'Festplatten-Toolkit (fpt) 0.0.1 (alt)'\n")
	os.WriteFile(exe, old, 0o755)
	oldSelf := selfExe
	selfExe = func() (string, error) { return exe, nil }
	t.Cleanup(func() { selfExe = oldSelf })
	bin := []byte("#!/bin/sh\necho 'Festplatten-Toolkit (fpt) 99.0.0 (linux/amd64, go)'\n")
	unchanged := func(name string) {
		t.Helper()
		if b, _ := os.ReadFile(exe); string(b) != string(old) {
			t.Fatalf("%s: Programm wurde trotzdem ersetzt", name)
		}
	}

	unsigned, err := checkUpdate(signedRelease(t, "99.0.0", bin, nil))
	if err != nil || unsigned.Install || !strings.Contains(unsigned.InstallProblem, "nicht signiert") {
		t.Fatalf("ohne Signatur: %+v %v", unsigned, err)
	}
	if err := installUpdate(unsigned); err == nil {
		t.Fatal("ohne Signatur installiert")
	}
	unchanged("ohne Signatur")

	forged, _ := checkUpdate(signedRelease(t, "99.0.0", bin, func(b []byte) []byte { return updsign.Sign(other, b) }))
	if err := installUpdate(forged); err == nil || !strings.Contains(err.Error(), "ungültig") {
		t.Fatalf("fremde Signatur angenommen: %v", err)
	}
	unchanged("fremde Signatur")

	good, _ := checkUpdate(signedRelease(t, "99.0.0", bin, func(b []byte) []byte { return updsign.Sign(priv, b) }))
	if err := installUpdate(good); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(bin) {
		t.Fatal("Programm nicht ersetzt")
	}
}

func TestLiveISOSigned(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	defer updsign.UseTestKey(pub)()
	iso := []byte("ISO-Inhalt")
	h := sha256.Sum256(iso)
	sums := []byte(hex.EncodeToString(h[:]) + "  fpt-live.iso\n")
	sig := updsign.Sign(priv, sums)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			w.Write(sums)
		case "/" + updsign.SigName:
			if sig == nil {
				http.NotFound(w, r)
				return
			}
			w.Write(sig)
		case "/fpt-live.iso":
			w.Write(iso)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if s, err := fetchSums(srv.URL); err != nil || s["fpt-live.iso"] != hex.EncodeToString(h[:]) {
		t.Fatalf("gültig signiert: %v %v", s, err)
	}
	sig = nil
	if _, err := fetchSums(srv.URL); err == nil || !strings.Contains(err.Error(), "Signatur") {
		t.Fatalf("ohne Signatur angenommen: %v", err)
	}
	sig = []byte("AAAA")
	if _, err := fetchSums(srv.URL); err == nil {
		t.Fatal("kaputte Signatur angenommen")
	}
}
