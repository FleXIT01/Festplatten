package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/updsign"

	"github.com/flexit01/festplatten/internal/distro"
)

type fakeRelease struct {
	files map[string][]byte
	sums  map[string]string // überschreibt die echte Prüfsumme (Manipulation)
	hits  map[string]*int32
}

func (f *fakeRelease) serve(t *testing.T) *httptest.Server {
	f.hits = map[string]*int32{}
	for n := range f.files {
		f.hits[n] = new(int32)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "SHA256SUMS.txt" || name == updsign.SigName {
			names := make([]string, 0, len(f.files))
			for n := range f.files {
				names = append(names, n)
			}
			sort.Strings(names)
			var body bytes.Buffer
			for _, n := range names {
				s := sha256.Sum256(f.files[n])
				h := hex.EncodeToString(s[:])
				if o := f.sums[n]; o != "" {
					h = o
				}
				fmt.Fprintf(&body, "%s  %s\n", h, n)
			}
			if name == updsign.SigName {
				w.Write(testRelSign(body.Bytes()))
				return
			}
			w.Write(body.Bytes())
			return
		}
		b, ok := f.files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		atomic.AddInt32(f.hits[name], 1)
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	releaseBaseOverride = srv.URL
	t.Cleanup(func() { releaseBaseOverride = "" })
	// eigener Zwischenspeicher/Home: nichts Vorhandenes finden, nichts außerhalb schreiben
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	return srv
}

func assetsTarGz(t *testing.T, extra ...string) []byte {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	tw.WriteHeader(&tar.Header{Name: "boot-assets/", Typeflag: tar.TypeDir, Mode: 0o755})
	files := map[string]string{"boot-assets/boot.img": "B", "boot-assets/core.img": "C", "boot-assets/BOOTX64.EFI": "E", "boot-assets/x86_64-efi/part_gpt.mod": "M"}
	for _, e := range extra {
		files[e] = "X"
	}
	for n, c := range files {
		tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(c))})
		tw.Write([]byte(c))
	}
	tw.Close()
	zw.Close()
	return b.Bytes()
}

// Live-Stick ohne vorhandene ISO: fpt lädt sie, prüft die Prüfsumme und schreibt sie auf den Stick;
// beim zweiten Mal wird nichts erneut geladen.
func TestUSBLiveDownloadsISO(t *testing.T) {
	img, raw := fat16Image(t)
	_ = img
	rel := &fakeRelease{files: map[string][]byte{"fpt-live.iso": raw, "boot-assets.tar.gz": assetsTarGz(t)}}
	rel.serve(t)
	dir := t.TempDir()
	stick := filepath.Join(dir, "stick.img")
	os.WriteFile(stick, make([]byte, len(raw)+(4<<20)), 0o644)
	out := mustOK(t, "usb", "live", stick)
	if !strings.Contains(out, "geladen und geprüft") || !strings.Contains(out, "Verifikation erfolgreich") {
		t.Fatalf("usb live:\n%s", out)
	}
	got, _ := os.ReadFile(stick)
	if !bytes.Equal(got[:len(raw)], raw) {
		t.Fatal("Stick-Inhalt weicht von der geladenen ISO ab")
	}
	out = mustOK(t, "usb", "live", stick)
	if n := atomic.LoadInt32(rel.hits["fpt-live.iso"]); n != 1 || !strings.Contains(out, "ist aktuell") {
		t.Fatalf("ISO %d-mal geladen (erwartet 1):\n%s", n, out)
	}
	// ohne Netz: früher geladene ISO weiterverwenden
	releaseBaseOverride = "http://127.0.0.1:1"
	if out := mustOK(t, "usb", "live", stick); !strings.Contains(out, "früher geladene") {
		t.Fatalf("offline:\n%s", out)
	}
}

// Manipulierte oder beschädigte Datei: verwerfen, nichts schreiben, verständlicher Fehler.
func TestUSBLiveRejectsBadChecksum(t *testing.T) {
	_, raw := fat16Image(t)
	rel := &fakeRelease{files: map[string][]byte{"fpt-live.iso": raw}, sums: map[string]string{"fpt-live.iso": strings.Repeat("ab", 32)}}
	rel.serve(t)
	stick := filepath.Join(t.TempDir(), "stick.img")
	os.WriteFile(stick, make([]byte, len(raw)+(4<<20)), 0o644)
	code, out := runFpt(t, "usb", "live", stick)
	if code == 0 || !strings.Contains(out, "Prüfsumme") || !strings.Contains(out, "scripts/build-live.sh") {
		t.Fatalf("Exit %d:\n%s", code, out)
	}
	if fileExistsApp(filepath.Join(fptCacheDir(), "fpt-live.iso")) || fileExistsApp(filepath.Join(fptCacheDir(), "fpt-live.iso.part")) {
		t.Fatal("verworfene Datei liegt noch im Zwischenspeicher")
	}
	if b, _ := os.ReadFile(stick); !bytes.Equal(b, make([]byte, len(b))) {
		t.Fatal("Stick wurde trotz falscher Prüfsumme beschrieben")
	}
}

func TestEnsureAssetsDownloads(t *testing.T) {
	rel := &fakeRelease{files: map[string][]byte{"boot-assets.tar.gz": assetsTarGz(t)}}
	rel.serve(t)
	if findAssets("") != "" {
		t.Skip("Bootbausteine liegen schon neben dem Testprogramm")
	}
	a, err := ensureAssets("")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"boot.img", "core.img", "BOOTX64.EFI", "x86_64-efi/part_gpt.mod"} {
		if !fileExistsApp(filepath.Join(a, n)) {
			t.Fatalf("%s fehlt in %s", n, a)
		}
	}
	if findAssets("") != a {
		t.Fatalf("findAssets findet die geladenen Bausteine nicht (%q)", findAssets(""))
	}
	// Assistent „Multiboot“ ohne --assets findet sie jetzt von selbst
	if _, err := ensureAssets(""); err != nil || atomic.LoadInt32(rel.hits["boot-assets.tar.gz"]) != 1 {
		t.Fatalf("erneut geladen: %v", err)
	}
}

func TestExtractAssetsRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"boot-assets/../../boese", "../boese", "/etc/boese"} {
		dir := t.TempDir()
		tgz := filepath.Join(dir, "a.tar.gz")
		os.WriteFile(tgz, assetsTarGz(t, bad), 0o644)
		out := filepath.Join(dir, "x", "y")
		if err := extractAssets(tgz, out); err == nil {
			t.Errorf("%q: angenommen", bad)
		}
		if fileExistsApp(filepath.Join(dir, "boese")) || fileExistsApp(filepath.Join(dir, "x", "boese")) {
			t.Errorf("%q: Datei außerhalb geschrieben", bad)
		}
	}
}

// Angehalten heißt: nichts auf den Stick schreiben – auch nicht die früher geladene ISO.
func TestUSBLiveDownloadAnhalten(t *testing.T) {
	_, raw := fat16Image(t)
	rel := &fakeRelease{files: map[string][]byte{"fpt-live.iso": raw}}
	rel.serve(t)
	dest := filepath.Join(fptCacheDir(), "fpt-live.iso")
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest, []byte("alt"), 0o644)
	atomic.StoreInt32(&Stop, 1)
	defer atomic.StoreInt32(&Stop, 0)
	for name, f := range map[string]func(string) (string, error){"ensureLiveISO": ensureLiveISO, "latestLiveISO": latestLiveISO} {
		if p, err := f("amd64"); err != distro.ErrStopped {
			t.Fatalf("%s: %q, %v", name, p, err)
		}
	}
}
