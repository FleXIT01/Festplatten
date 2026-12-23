package app

import (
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

func TestUpdateAssetName(t *testing.T) {
	for _, c := range []struct {
		goos, arch, exe, gover string
		gui                    bool
		want                   string
	}{
		{"windows", "amd64", `C:\fpt\Festplatten-Toolkit.exe`, "go1.26.8", true, "fpt-gui-windows-amd64.exe"},
		{"windows", "amd64", `C:\fpt\fpt.exe`, "go1.26.8", false, "fpt-windows-amd64.exe"},
		{"windows", "386", `C:\fpt\fpt.exe`, "go1.20.14", false, "fpt-windows-legacy-386.exe"},
		{"windows", "amd64", `C:\fpt\fpt.exe`, "go1.20.14", true, "fpt-gui-windows-legacy-amd64.exe"},
		{"windows", "arm64", `C:\fpt\fpt.exe`, "go1.26.8", true, "fpt-gui-windows-arm64.exe"},
		{"linux", "amd64", "/usr/local/bin/fpt", "go1.26.8", false, "fpt-linux-amd64"},
		{"linux", "arm", "/usr/local/bin/fpt", "go1.26.8", false, "fpt-linux-armv7"},
		{"linux", "386", "/opt/fpt", "go1.21.13", false, "fpt-linux-legacy-386"},
		{"darwin", "arm64", "/Applications/Festplatten-Toolkit.app/Contents/MacOS/fpt", "go1.26.8", false, "fpt-macos-universal"},
		{"darwin", "arm64", "/usr/local/bin/fpt", "go1.26.8", false, "fpt-macos-arm64"},
		{"darwin", "amd64", "/usr/local/bin/fpt", "go1.20.14", false, "fpt-macos-legacy-amd64"},
	} {
		if got := updateAssetName(c.goos, c.arch, c.exe, c.gover, c.gui); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// fakeUpdateRelease: Veröffentlichung wie bei GitHub (latest-JSON, Datei, SHA256SUMS.txt).
func fakeUpdateRelease(t *testing.T, version string, bin []byte, sum string) string {
	asset := updateAssetName(runtime.GOOS, runtime.GOARCH, "/x/fpt", runtime.Version(), false)
	if sum == "" {
		h := sha256.Sum256(bin)
		sum = hex.EncodeToString(h[:])
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			json.NewEncoder(w).Encode(map[string]interface{}{
				"tag_name": "v" + version,
				"url":      srv.URL + "/api/releases/1",
				"html_url": srv.URL + "/releases/tag/v" + version,
				"assets": []map[string]string{
					{"name": asset, "browser_download_url": srv.URL + "/dl/" + asset},
					{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/SHA256SUMS.txt"},
					{"name": updsign.SigName, "browser_download_url": srv.URL + "/dl/" + updsign.SigName},
				},
			})
		case "/dl/" + asset:
			w.Write(bin)
		case "/dl/SHA256SUMS.txt":
			w.Write([]byte(sum + "  " + asset + "\n"))
		case "/dl/" + updsign.SigName:
			w.Write(testRelSign([]byte(sum + "  " + asset + "\n")))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/latest"
}

func TestSelfUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Probestart per Shell-Skript")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "fpt")
	old := []byte("#!/bin/sh\necho 'Festplatten-Toolkit (fpt) 0.0.1 (alt)'\n")
	os.WriteFile(exe, old, 0o755)
	oldSelf := selfExe
	selfExe = func() (string, error) { return exe, nil }
	t.Cleanup(func() { selfExe = oldSelf })
	script := func(v string) []byte {
		return []byte("#!/bin/sh\necho 'Festplatten-Toolkit (fpt) " + v + " (linux/amd64, go)'\n")
	}
	unchanged := func(name string) {
		t.Helper()
		if b, _ := os.ReadFile(exe); string(b) != string(old) {
			t.Fatalf("%s: Programm wurde trotzdem ersetzt", name)
		}
		if _, err := os.Stat(exe + ".neu"); !os.IsNotExist(err) {
			t.Fatalf("%s: Zwischendatei liegt noch da", name)
		}
	}

	// Seite zum Herunterladen statt API-Adresse (so öffnete sich vorher das JSON-Fenster)
	info, err := checkUpdate(fakeUpdateRelease(t, "99.0.0", script("99.0.0"), ""))
	if err != nil || !info.Newer || !strings.Contains(info.URL, "/releases/tag/v99.0.0") || !info.Install {
		t.Fatalf("%+v %v", info, err)
	}

	// falsche Prüfsumme: nichts ersetzt
	bad, _ := checkUpdate(fakeUpdateRelease(t, "99.0.0", script("99.0.0"), strings.Repeat("0", 64)))
	if err := installUpdate(bad); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("falsche Prüfsumme angenommen: %v", err)
	}
	unchanged("Prüfsumme")

	// Datei meldet beim Probestart eine andere Version: nichts ersetzt
	wrong, _ := checkUpdate(fakeUpdateRelease(t, "99.0.0", script("98.0.0"), ""))
	if err := installUpdate(wrong); err == nil || !strings.Contains(err.Error(), "unverändert") {
		t.Fatalf("falsche Version angenommen: %v", err)
	}
	unchanged("Version")

	// richtig: ersetzt, ausführbar, meldet die neue Version
	if err := installUpdate(info); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(script("99.0.0")) {
		t.Fatal("Programm nicht ersetzt")
	}
	if err := verifyNewBinary(exe, "99.0.0"); err != nil {
		t.Fatal(err)
	}

	// kein Schreibrecht im Programmordner: sagt es vorher, statt halb zu aktualisieren
	if os.Geteuid() != 0 {
		os.Chmod(dir, 0o555)
		defer os.Chmod(dir, 0o755)
		ro, _ := checkUpdate(fakeUpdateRelease(t, "99.0.1", script("99.0.1"), ""))
		if ro.Install || !strings.Contains(ro.InstallProblem, "Schreibrechte") {
			t.Fatalf("%+v", ro)
		}
	}
}

func TestSelfUpdateNoAsset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v99.0.0","html_url":"https://example.invalid/r","assets":[{"name":"fpt-plan9-mips","browser_download_url":"https://example.invalid/a"}]}`))
	}))
	defer srv.Close()
	info, err := checkUpdate(srv.URL)
	if err != nil || info.Install || !strings.Contains(info.InstallProblem, "keine passende Datei") {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestInstalledBy(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	none := env(nil)
	noFile := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	marker := func(v string) func(string) ([]byte, error) {
		return func(p string) ([]byte, error) {
			if p == packageMarker {
				return []byte(v + "\n"), nil
			}
			return nil, os.ErrNotExist
		}
	}
	for _, c := range []struct {
		exe  string
		env  func(string) string
		read func(string) ([]byte, error)
		want string
	}{
		{"/usr/bin/fpt", none, marker("deb"), "apt"},
		{"/usr/bin/fpt", none, marker("rpm"), "dnf/zypper"},
		{"/usr/bin/fpt", none, marker("archlinux"), "pacman/AUR"},
		{"/usr/bin/fpt", none, noFile, ""}, // selbst nach /usr/bin kopiert: selbst aktualisieren
		{"/home/a/fpt", none, marker("deb"), ""},
		{"/opt/homebrew/Cellar/fpt/2.9.0/bin/fpt", none, noFile, "Homebrew"},
		{`C:\Users\a\scoop\apps\fpt\current\fpt.exe`, none, noFile, "Scoop"},
		{`C:\ProgramData\chocolatey\lib\festplatten-toolkit\tools\fpt.exe`, none, noFile, "Chocolatey"},
		{`C:\Users\a\AppData\Local\Microsoft\WinGet\Packages\FleXIT01\fpt.exe`, none, noFile, "winget"},
		{"/snap/fpt/12/bin/fpt", env(map[string]string{"SNAP_NAME": "fpt"}), noFile, "Snap"},
		{`C:\Tools\Festplatten-Toolkit.exe`, none, noFile, ""},
	} {
		if got, _ := installedBy(c.exe, c.env, c.read); got != c.want {
			t.Errorf("%s: %q, erwartet %q", c.exe, got, c.want)
		}
	}
}
