package app

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/updsign"
)

// Fehlende fpt-live.iso und GRUB-Bootbausteine bezieht fpt selbst aus der Veröffentlichung
// seiner eigenen Version (sonst der neuesten) und prüft sie gegen SHA256SUMS.txt derselben
// Veröffentlichung. Selbst bauen (scripts/build-live.sh) braucht Debian/Ubuntu, Root und
// Dutzende Pakete samt Linux-Kernel – unter Windows und macOS geht das gar nicht.

const releasesURL = "https://github.com/flexit01/festplatten/releases"

// releaseBaseOverride ersetzt die Download-Quelle (Tests, eigener Spiegel per FPT_RELEASE_URL).
var releaseBaseOverride string

func releaseBases() []string {
	if releaseBaseOverride != "" {
		return []string{releaseBaseOverride}
	}
	if u := strings.TrimRight(os.Getenv("FPT_RELEASE_URL"), "/"); u != "" {
		return []string{u}
	}
	return []string{releasesURL + "/download/v" + fpt.Version, releasesURL + "/latest/download"}
}

// fptCacheDir: Ablage für heruntergeladene Bausteine (Windows %LocalAppData%\fpt, Linux ~/.cache/fpt).
func fptCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil || d == "" {
		d = os.TempDir()
	}
	return filepath.Join(d, "fpt")
}

var dlClient = &http.Client{
	Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 30 * time.Second, TLSHandshakeTimeout: 20 * time.Second},
	// Auch Weiterleitungen (GitHub → Speicher) nur über https – sonst könnte ein Netz dazwischen
	// Programm UND Prüfsummen austauschen.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("zu viele Weiterleitungen")
		}
		return secureURL(req.URL.String())
	},
}

// secureURL: Programme, Prüfsummen und Update-Abfragen nur über https. Unverschlüsseltes http ist
// nur für den eigenen Rechner (127.0.0.1/localhost, etwa eine Testquelle) erlaubt.
func secureURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("ungültige Adresse %q", raw)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if h == "localhost" || h == "::1" || strings.HasPrefix(h, "127.") {
			return nil
		}
	}
	return fmt.Errorf("unsichere Adresse %s – Downloads und Updates nur über https://", raw)
}

func httpGet(url string) (*http.Response, error) {
	if err := secureURL(url); err != nil {
		return nil, err
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "fpt-download") // neutral, ohne Benutzer-/Projektdaten
	resp, err := dlClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: Antwort %d", url, resp.StatusCode)
	}
	return resp, nil
}

// fetchSums lädt SHA256SUMS.txt einer Veröffentlichung samt Signatur (SHA256SUMS.txt.sig).
func fetchSums(base string) (map[string]string, error) {
	return fetchSignedSums(base+"/SHA256SUMS.txt", base+"/"+updsign.SigName)
}

// fetchSignedSums lädt SHA256SUMS.txt und prüft – sobald fpt einen Signaturschlüssel eingebaut hat –
// die Signatur. Ohne gültige Signatur gibt es keine Prüfsummen und damit keinen Download.
func fetchSignedSums(sumsURL, sigURL string) (map[string]string, error) {
	b, err := fetchSmall(sumsURL, 1<<20)
	if err != nil {
		return nil, err
	}
	if updsign.Required() {
		if sigURL == "" {
			return nil, fmt.Errorf("Die Veröffentlichung ist nicht signiert (SHA256SUMS.txt.sig fehlt) – ohne gültige Signatur lädt fpt nichts")
		}
		sig, err := fetchSmall(sigURL, 4<<10)
		if err != nil {
			return nil, fmt.Errorf("Signatur der Veröffentlichung nicht abrufbar (%v) – ohne gültige Signatur lädt fpt nichts", err)
		}
		if err := updsign.Verify(b, sig); err != nil {
			return nil, err
		}
		ui.Info("Signatur der Veröffentlichung geprüft.")
	}
	return parseSums(b), nil
}

func fetchSmall(url string, max int64) ([]byte, error) {
	resp, err := httpGet(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// parseSums liest „SHA256  Datei“-Zeilen.
func parseSums(b []byte) map[string]string {
	sums := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 || len(f[0]) != 64 {
			continue
		}
		if _, err := hex.DecodeString(f[0]); err != nil {
			continue
		}
		sums[path.Base(strings.TrimPrefix(f[1], "*"))] = strings.ToLower(f[0])
	}
	return sums
}

func fileSHA256(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// fetchReleaseFile lädt name nach dest, sofern dort nicht schon genau diese Datei liegt, und
// prüft die Prüfsumme. Liefert die SHA-256 der Datei.
func fetchReleaseFile(name, dest string) (string, error) {
	var lastErr error
	for _, base := range releaseBases() {
		sums, err := fetchSums(base)
		if err != nil {
			lastErr = err
			continue
		}
		want := sums[name]
		if want == "" {
			lastErr = fmt.Errorf("%s ist in der Veröffentlichung nicht enthalten", name)
			continue
		}
		if fileSHA256(dest) == want {
			ui.OK("%s ist aktuell (%s)", name, dest)
			return want, nil
		}
		if err := download(base+"/"+name, dest, want); err != nil {
			lastErr = err
			continue
		}
		return want, nil
	}
	return "", lastErr
}

func download(url, dest, want string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	resp, err := httpGet(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	p := ui.NewProgress("Herunterladen", resp.ContentLength)
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			p.Add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return fmt.Errorf("Download abgebrochen: %v", rerr)
		}
	}
	p.Finish()
	if err := f.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("Prüfsumme von %s stimmt nicht (erwartet %s, erhalten %s) – Datei verworfen", filepath.Base(dest), want, got)
	}
	_ = os.Remove(dest) // Windows: Rename überschreibt keine vorhandene Datei
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	ui.OK("%s geladen und geprüft (SHA-256 %s)", filepath.Base(dest), want)
	return nil
}

func fetchHint(what string, err error) error {
	return fmt.Errorf("%s konnte nicht heruntergeladen werden: %v\n  Ohne Internet: die Datei auf einem anderen Rechner von %s laden (Veröffentlichung v%s) und auswählen bzw. neben fpt legen.\n  Unter Debian/Ubuntu lässt sie sich auch selbst bauen: sudo scripts/build-live.sh (siehe HANDBUCH.md, „Live-System“).",
		what, err, releasesURL, fpt.Version)
}

// ensureLiveISO liefert eine fpt-live.iso: vorhanden (neben fpt, Downloads …) oder heruntergeladen.
func ensureLiveISO() (string, error) {
	if p := findLiveISO(); p != "" {
		ui.Info("fpt-live.iso gefunden: %s", p)
		return p, nil
	}
	dest := filepath.Join(fptCacheDir(), "fpt-live.iso")
	if fileExistsApp(dest) {
		ui.Info("Prüfe die früher geladene fpt-live.iso gegen die Veröffentlichung …")
	} else {
		ui.Info("Keine fpt-live.iso gefunden – lade sie aus der Veröffentlichung (ca. 65 MB, Prüfsumme wird geprüft) …")
	}
	if _, err := fetchReleaseFile("fpt-live.iso", dest); err != nil {
		if st, serr := os.Stat(dest); serr == nil && st.Size() > 0 {
			ui.Warn("Konnte nicht prüfen, ob es eine neuere gibt (%v) – verwende die früher geladene %s", err, dest)
			return dest, nil
		}
		return "", fetchHint("fpt-live.iso", err)
	}
	return dest, nil
}

// ensureAssets liefert den Ordner mit den GRUB-Bootbausteinen: vorhanden oder heruntergeladen
// (boot-assets.tar.gz, entpackt in den Zwischenspeicher).
func ensureAssets(a string) (string, error) {
	if a = findAssets(a); a != "" {
		return a, nil
	}
	cache := fptCacheDir()
	dir := filepath.Join(cache, "boot-assets")
	tgz := filepath.Join(cache, "boot-assets.tar.gz")
	if fileExistsApp(tgz) {
		ui.Info("Prüfe die früher geladenen Bootbausteine gegen die Veröffentlichung …")
	} else {
		ui.Info("Bootbausteine (GRUB) nicht gefunden – lade sie aus der Veröffentlichung (ca. 6 MB, Prüfsumme wird geprüft) …")
	}
	sum, err := fetchReleaseFile("boot-assets.tar.gz", tgz)
	if err != nil {
		if fileExistsApp(filepath.Join(dir, "core.img")) {
			ui.Warn("Konnte nicht prüfen, ob es neuere gibt (%v) – verwende die früher geladenen in %s", err, dir)
			return dir, nil
		}
		return "", fetchHint("Bootbausteine (boot-assets.tar.gz)", err)
	}
	stamp := filepath.Join(dir, ".sha256")
	if b, _ := os.ReadFile(stamp); strings.TrimSpace(string(b)) == sum && fileExistsApp(filepath.Join(dir, "core.img")) {
		return dir, nil
	}
	tmp := dir + ".neu"
	_ = os.RemoveAll(tmp)
	if err := extractAssets(tgz, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if !fileExistsApp(filepath.Join(tmp, "core.img")) {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("boot-assets.tar.gz enthält kein core.img")
	}
	_ = os.WriteFile(filepath.Join(tmp, ".sha256"), []byte(sum+"\n"), 0o644)
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	ui.OK("Bootbausteine bereit: %s", dir)
	return dir, nil
}

// extractAssets entpackt boot-assets.tar.gz (Einträge unter boot-assets/) nach dir. Nur normale
// Dateien und Ordner, keine Pfade außerhalb von dir, höchstens 256 MiB.
func extractAssets(tgz, dir string) error {
	f, err := os.Open(tgz)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("boot-assets.tar.gz: %v", err)
	}
	tr := tar.NewReader(zr)
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("boot-assets.tar.gz: %v", err)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == "boot-assets" {
			continue
		}
		// nur Einträge unter boot-assets/ (nach dem Bereinigen: kein „..“, kein absoluter Pfad)
		if !strings.HasPrefix(name, "boot-assets/") || strings.Contains(name, "\\") {
			return fmt.Errorf("boot-assets.tar.gz: unzulässiger Pfad %q", h.Name)
		}
		name = strings.TrimPrefix(name, "boot-assets/")
		out := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(out, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if total > 256<<20 {
				return fmt.Errorf("boot-assets.tar.gz: unplausibel groß")
			}
			if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
				return err
			}
			w, err := os.Create(out)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(w, io.LimitReader(tr, h.Size))
			if err := w.Close(); cerr == nil {
				cerr = err
			}
			if cerr != nil {
				return cerr
			}
		}
	}
}
