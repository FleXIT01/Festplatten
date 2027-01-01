// Package distro kennt offizielle Download-Quellen gängiger Linux-Distributionen (PC/x86-64
// und ARM) und ermittelt jeweils die aktuelle Version samt offizieller SHA-256-Prüfsumme –
// ohne feste Versionsnummern im Programm: gelesen werden die Prüfsummenlisten,
// Verzeichnisse bzw. Versionslisten der Projekte selbst.
package distro

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Release ist eine konkret aufgelöste Version.
type Release struct {
	URL     string // Download-Adresse
	File    string // Dateiname
	Version string
	SHA256  string // Prüfsumme der herunterzuladenden Datei
	SHA512  string // gilt statt SHA256, falls angegeben (Paketlisten von openSUSE)
	// ExtractSHA256: Prüfsumme des entpackten Abbilds (falls die Quelle sie nennt).
	ExtractSHA256 string
	Size          int64 // Downloadgröße, falls bekannt
	ExtractSize   int64 // entpackte Größe, falls bekannt
}

// Entry ist ein Katalogeintrag.
type Entry struct {
	ID      string // z. B. "ubuntu"
	Arch    string // "amd64", "arm64", "armhf"
	Name    string
	Note    string // Zielgeräte/Hinweis
	Kind    string // "iso" (Hybrid-ISO), "img" (Datenträgerabbild), "tar" (Dateien auf FAT32)
	Source  string // Herkunft (für die Anzeige)
	resolve func(c *Client) (Release, error)
}

// Client lädt die Listen. Rewrite (nur Tests) lenkt Adressen um.
type Client struct {
	HTTP    *http.Client
	Rewrite func(string) string
	UA      string
	Stop    func() bool // Anhalten; nil: nicht möglich
}

// NewClient liefert einen Client mit vernünftigen Zeitgrenzen (ohne Gesamtzeitgrenze –
// große Downloads dauern; Hänger erkennt der Download selbst).
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 30 * time.Second, TLSHandshakeTimeout: 20 * time.Second}}, UA: "fpt-download"}
}

func (c *Client) u(s string) string {
	if c.Rewrite != nil {
		return c.Rewrite(s)
	}
	return s
}

// get lädt eine (kleine) Liste (höchstens eine Minute je Versuch). Bei Netzwerkfehlern (Zeitüberschreitung,
// abgebrochene Verbindung) wird bis zu dreimal versucht – Spiegelserver hängen gelegentlich; eine Antwort
// mit Fehlercode (404 …) gilt sofort.
func (c *Client) get(url string) ([]byte, error) {
	var lastErr error
	for i := 0; i < 3; i++ {
		b, err, retry := c.getOnce(url)
		if err == nil || !retry {
			return b, err
		}
		if c.stopped() {
			return nil, ErrStopped
		}
		lastErr = err
		time.Sleep(time.Duration(i+1) * retryPause)
	}
	return nil, lastErr
}

// Get lädt eine Liste bis 32 MiB in den Speicher, bei Netzwerkfehlern mit neuen Versuchen.
func (c *Client) Get(url string) ([]byte, error) { return c.get(url) }

// Reachable versucht einmal kurz, einen Server zu erreichen. Jede Antwort zählt, auch eine Absage.
func (c *Client) Reachable(url string) error {
	_, err := c.ServerTime(url)
	return err
}

// ServerTime fragt einen Server kurz nach seiner Uhrzeit. Nennt er keine, ist sie leer.
func (c *Client) ServerTime(url string) (time.Time, error) {
	parent, end := c.context()
	defer end()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "HEAD", c.u(url), nil)
	if err != nil {
		return time.Time{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	t, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil {
		t = time.Time{}
	}
	return t, resp.Body.Close()
}

var retryPause = 2 * time.Second

func (c *Client) getOnce(url string) ([]byte, error, bool) {
	parent, end := c.context()
	defer end()
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", c.u(url), nil)
	if err != nil {
		return nil, err, false
	}
	if c.UA != "" {
		req.Header.Set("User-Agent", c.UA)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err, true
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: Antwort %d", url, resp.StatusCode), resp.StatusCode >= 500
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return b, err, err != nil
}

// Resolve ermittelt die aktuelle Version eines Eintrags.
func (e *Entry) Resolve(c *Client) (Release, error) {
	r, err := e.resolve(c)
	if err != nil {
		return r, fmt.Errorf("%s (%s): aktuelle Version nicht ermittelbar: %v", e.Name, e.Arch, err)
	}
	if !isHex64(r.SHA256) {
		return r, fmt.Errorf("%s (%s): keine gültige Prüfsumme gefunden", e.Name, e.Arch)
	}
	if r.File == "" {
		r.File = r.URL[strings.LastIndex(r.URL, "/")+1:]
	}
	// Dateiname kommt vom Server und landet im Cache-Ordner: nur ein schlichter Name, kein Pfad
	if r.File == "" || r.File == "." || r.File == ".." || strings.ContainsAny(r.File, "/\\:\x00") {
		return r, fmt.Errorf("%s (%s): unzulässiger Dateiname %q vom Server", e.Name, e.Arch, r.File)
	}
	r.SHA256 = strings.ToLower(r.SHA256)
	r.ExtractSHA256 = strings.ToLower(r.ExtractSHA256)
	return r, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// ---------- Prüfsummenlisten ----------

var bsdSum = regexp.MustCompile(`^SHA256 \((.+)\) = ([0-9a-fA-F]{64})$`)

// ParseSums liest GNU- („HASH  datei“, „HASH *datei“) und BSD-Format („SHA256 (datei) = HASH“).
// Kommentar- und Signaturzeilen (z. B. in Fedoras CHECKSUM) werden übersprungen.
func ParseSums(b []byte) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if g := bsdSum.FindStringSubmatch(l); g != nil {
			m[g[1]] = strings.ToLower(g[2])
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 2 && isHex64(f[0]) {
			name := strings.TrimPrefix(strings.TrimSpace(l[64:]), "*")
			name = strings.TrimPrefix(name, "./")
			m[name] = strings.ToLower(f[0])
		}
	}
	return m
}

// CompareVersions vergleicht Versionsangaben ziffernweise („26.04.1“ > „26.04“, „10“ > „9“).
func CompareVersions(a, b string) int {
	pa, pb := splitNum(a), splitNum(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, y := pa[i], pb[i]
		nx, ex := strconv.ParseUint(x, 10, 64)
		ny, ey := strconv.ParseUint(y, 10, 64)
		switch {
		case ex == nil && ey == nil:
			if nx != ny {
				if nx < ny {
					return -1
				}
				return 1
			}
		case x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}

var numRe = regexp.MustCompile(`\d+|[^\d.\-_]+`)

func splitNum(s string) []string { return numRe.FindAllString(s, -1) }

// pick wählt aus Namen den mit der höchsten Version (erste Gruppe im Muster; ohne Gruppe
// der lexikalisch größte Name).
func pick(names []string, re *regexp.Regexp) (string, string, bool) {
	best, bestV := "", ""
	for _, n := range names {
		g := re.FindStringSubmatch(n)
		if g == nil {
			continue
		}
		v := n
		if len(g) > 1 {
			v = g[1]
		}
		if best == "" || CompareVersions(v, bestV) > 0 {
			best, bestV = n, v
		}
	}
	return best, bestV, best != ""
}

// fromSums: Prüfsummenliste dir+sums laden, passende Datei mit höchster Version wählen.
func fromSums(c *Client, dir, sums string, re *regexp.Regexp) (Release, error) {
	b, err := c.get(dir + sums)
	if err != nil {
		return Release{}, err
	}
	m := ParseSums(b)
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	n, v, ok := pick(names, re)
	if !ok {
		return Release{}, fmt.Errorf("keine passende Datei in %s%s", dir, sums)
	}
	return Release{URL: dir + n, File: n, Version: v, SHA256: m[n]}, nil
}

var hrefRe = regexp.MustCompile(`(?i)href="([^"?#]+)"`)

// listDir liest die Einträge einer Verzeichnisseite (Apache/nginx/MirrorCache).
func listDir(c *Client, url string) ([]string, error) {
	b, err := c.get(url)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, g := range hrefRe.FindAllStringSubmatch(string(b), -1) {
		n := g[1]
		if strings.HasPrefix(n, "/") || strings.Contains(n, "://") || strings.HasPrefix(n, "..") {
			if i := strings.LastIndex(strings.TrimSuffix(n, "/"), "/"); i >= 0 && strings.HasPrefix(n, "/") {
				n = n[i+1:] // absolute Links auf Unterordner (MirrorCache)
			} else {
				continue
			}
		}
		n = strings.TrimPrefix(n, "./")
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

// versionsDesc: Unterordner, die dem Muster entsprechen, absteigend nach Version.
func versionsDesc(c *Client, url string, re *regexp.Regexp) ([]string, error) {
	names, err := listDir(c, url)
	if err != nil {
		return nil, err
	}
	var vs []string
	for _, n := range names {
		n = strings.TrimSuffix(n, "/")
		if re.MatchString(n) {
			vs = append(vs, n)
		}
	}
	sort.Slice(vs, func(i, j int) bool { return CompareVersions(vs[i], vs[j]) > 0 })
	if len(vs) == 0 {
		return nil, fmt.Errorf("keine Versionen unter %s", url)
	}
	return vs, nil
}

// ---------- Alpine (latest-releases.yaml) ----------

// alpine liest die Versionsliste und wählt die Variante flavor.
func alpine(c *Client, arch, flavor string) (Release, error) {
	dir := "https://dl-cdn.alpinelinux.org/alpine/latest-stable/releases/" + arch + "/"
	b, err := c.get(dir + "latest-releases.yaml")
	if err != nil {
		return Release{}, err
	}
	for _, it := range parseYAMLList(b) {
		if it["flavor"] == flavor && it["file"] != "" {
			return Release{URL: dir + it["file"], File: it["file"], Version: it["version"], SHA256: it["sha256"]}, nil
		}
	}
	return Release{}, fmt.Errorf("Variante %s nicht in latest-releases.yaml", flavor)
}

// parseYAMLList: einfache Liste von Abbildungen („-“ beginnt einen Eintrag, „schlüssel: wert“).
func parseYAMLList(b []byte) []map[string]string {
	var out []map[string]string
	var cur map[string]string
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || t == "---" {
			continue
		}
		if strings.HasPrefix(t, "-") {
			cur = map[string]string{}
			out = append(out, cur)
			t = strings.TrimSpace(t[1:])
			if t == "" {
				continue
			}
		}
		if cur == nil {
			continue
		}
		if i := strings.Index(t, ":"); i > 0 {
			k := strings.TrimSpace(t[:i])
			v := strings.Trim(strings.TrimSpace(t[i+1:]), `"'`)
			if _, ok := cur[k]; !ok {
				cur[k] = v
			}
		}
	}
	return out
}

// ---------- Raspberry Pi OS (Imager-Liste) ----------

type rpiItem struct {
	Name          string    `json:"name"`
	URL           string    `json:"url"`
	ExtractSize   int64     `json:"extract_size"`
	ExtractSHA256 string    `json:"extract_sha256"`
	DownloadSize  int64     `json:"image_download_size"`
	DownloadSHA   string    `json:"image_download_sha256"`
	ReleaseDate   string    `json:"release_date"`
	Subitems      []rpiItem `json:"subitems"`
}

func raspios(c *Client, name string) (Release, error) {
	b, err := c.get("https://downloads.raspberrypi.com/os_list_imagingutility_v4.json")
	if err != nil {
		return Release{}, err
	}
	var doc struct {
		OSList []rpiItem `json:"os_list"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return Release{}, fmt.Errorf("Imager-Liste unlesbar: %v", err)
	}
	var find func([]rpiItem) *rpiItem
	find = func(items []rpiItem) *rpiItem {
		for i := range items {
			if items[i].Name == name && items[i].URL != "" {
				return &items[i]
			}
			if f := find(items[i].Subitems); f != nil {
				return f
			}
		}
		return nil
	}
	it := find(doc.OSList)
	if it == nil {
		return Release{}, fmt.Errorf("%q nicht in der Raspberry-Pi-Imager-Liste", name)
	}
	r := Release{URL: it.URL, Version: it.ReleaseDate, SHA256: it.DownloadSHA, ExtractSHA256: it.ExtractSHA256, Size: it.DownloadSize, ExtractSize: it.ExtractSize}
	if r.SHA256 == "" { // ältere Listen: nur die Prüfsumme des entpackten Abbilds
		sb, err := c.get(it.URL + ".sha256")
		if err == nil {
			for _, v := range ParseSums(sb) {
				r.SHA256 = v
			}
		}
	}
	return r, nil
}

// ---------- einzelne Quellen ----------

// ubuntuLTS: neueste LTS (gerades Jahr, .04) mit veröffentlichter Prüfsummenliste.
func ubuntuLTS(c *Client, base string, sumsPath func(v string) string, re func(v string) *regexp.Regexp) (Release, error) {
	vs, err := versionsDesc(c, base, regexp.MustCompile(`^\d\d\.04$`))
	if err != nil {
		return Release{}, err
	}
	var lastErr error
	for _, v := range vs {
		if y, _ := strconv.Atoi(v[:2]); y%2 != 0 {
			continue
		}
		dir := sumsPath(v)
		r, err := fromSums(c, dir, "SHA256SUMS", re(v))
		if err == nil {
			return r, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("keine LTS-Version gefunden")
	}
	return Release{}, lastErr
}

func ubuntuRe(v, mid string) *regexp.Regexp {
	return regexp.MustCompile(`^ubuntu-(` + regexp.QuoteMeta(v) + `(?:\.\d+)*)-` + regexp.QuoteMeta(mid) + `$`)
}

func ubuntuRelease(mid string) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) {
		return ubuntuLTS(c, "https://releases.ubuntu.com/", func(v string) string { return "https://releases.ubuntu.com/" + v + "/" },
			func(v string) *regexp.Regexp { return ubuntuRe(v, mid) })
	}
}

func ubuntuCdimage(flavour, mid string) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) {
		base := "https://cdimage.ubuntu.com/" + flavour + "releases/"
		return ubuntuLTS(c, base, func(v string) string { return base + v + "/release/" },
			func(v string) *regexp.Regexp {
				if flavour != "" {
					return regexp.MustCompile(`^` + strings.TrimSuffix(flavour, "/") + `-(` + regexp.QuoteMeta(v) + `(?:\.\d+)*)-` + regexp.QuoteMeta(mid) + `$`)
				}
				return ubuntuRe(v, mid)
			})
	}
}

func sums(dir, file string, re string) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) { return fromSums(c, dir, file, regexp.MustCompile(re)) }
}

func mint(edition string) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) {
		base := "https://mirrors.edge.kernel.org/linuxmint/stable/"
		vs, err := versionsDesc(c, base, regexp.MustCompile(`^\d+(\.\d+)?$`))
		if err != nil {
			return Release{}, err
		}
		var lastErr error
		for _, v := range vs {
			r, err := fromSums(c, base+v+"/", "sha256sum.txt", regexp.MustCompile(`^linuxmint-(`+regexp.QuoteMeta(v)+`)-`+edition+`-64bit\.iso$`))
			if err == nil {
				return r, nil
			}
			lastErr = err
		}
		return Release{}, lastErr
	}
}

// fedora: neueste Version mit vorhandener Edition; die CHECKSUM-Datei wird im Verzeichnis gesucht.
func fedora(sub string, file *regexp.Regexp) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) {
		base := "https://dl.fedoraproject.org/pub/fedora/linux/releases/"
		vs, err := versionsDesc(c, base, regexp.MustCompile(`^\d+$`))
		if err != nil {
			return Release{}, err
		}
		var lastErr error
		for _, v := range vs {
			dir := base + v + "/" + sub
			names, err := listDir(c, dir)
			if err != nil {
				lastErr = err
				continue
			}
			for _, n := range names {
				if strings.HasSuffix(n, "CHECKSUM") {
					r, err := fromSums(c, dir, n, file)
					if err == nil {
						return r, nil
					}
					lastErr = err
				}
			}
			if lastErr == nil {
				lastErr = fmt.Errorf("keine CHECKSUM-Datei in %s", dir)
			}
		}
		return Release{}, lastErr
	}
}

// fixed: feste „Current“-Adresse mit danebenliegender .sha256-Datei (openSUSE).
func fixed(url string) func(c *Client) (Release, error) {
	return func(c *Client) (Release, error) {
		b, err := c.get(url + ".sha256")
		if err != nil {
			return Release{}, err
		}
		for name, h := range ParseSums(b) {
			// Die Prüfsummenliste nennt die Datei mit Datumsstempel (…-Snapshot20261206-Media.iso). Diese
			// wird geladen, nicht der Verweis „Current“: Der zeigt nach dem nächsten Snapshot auf eine neue
			// Datei, und die Prüfsumme passte dann nicht mehr zum Download.
			r := Release{URL: url, File: url[strings.LastIndex(url, "/")+1:], Version: name, SHA256: h}
			if m := regexp.MustCompile(`Snapshot(\d{8})`).FindStringSubmatch(name); m != nil && !strings.ContainsAny(name, "/\\") {
				r.URL, r.File, r.Version = url[:strings.LastIndex(url, "/")+1]+name, name, m[1]
			}
			return r, nil
		}
		return Release{}, fmt.Errorf("keine Prüfsumme in %s.sha256", url)
	}
}

// Catalog liefert alle Einträge (Reihenfolge = Anzeige).
func Catalog() []*Entry {
	re := regexp.MustCompile
	return []*Entry{
		// ---- PC (x86-64) ----
		{ID: "ubuntu", Arch: "amd64", Name: "Ubuntu Desktop (LTS)", Kind: "iso", Note: "PC/Laptop", Source: "releases.ubuntu.com", resolve: ubuntuRelease("desktop-amd64.iso")},
		{ID: "ubuntu-server", Arch: "amd64", Name: "Ubuntu Server (LTS)", Kind: "iso", Note: "PC/Server", Source: "releases.ubuntu.com", resolve: ubuntuRelease("live-server-amd64.iso")},
		{ID: "kubuntu", Arch: "amd64", Name: "Kubuntu (LTS, KDE)", Kind: "iso", Note: "PC/Laptop", Source: "cdimage.ubuntu.com", resolve: ubuntuCdimage("kubuntu/", "desktop-amd64.iso")},
		{ID: "xubuntu", Arch: "amd64", Name: "Xubuntu (LTS, Xfce)", Kind: "iso", Note: "ältere PCs", Source: "cdimage.ubuntu.com", resolve: ubuntuCdimage("xubuntu/", "desktop-amd64.iso")},
		{ID: "mint", Arch: "amd64", Name: "Linux Mint Cinnamon", Kind: "iso", Note: "PC/Laptop, Umstieg von Windows", Source: "mirrors.edge.kernel.org", resolve: mint("cinnamon")},
		{ID: "mint-xfce", Arch: "amd64", Name: "Linux Mint Xfce", Kind: "iso", Note: "ältere PCs", Source: "mirrors.edge.kernel.org", resolve: mint("xfce")},
		{ID: "debian", Arch: "amd64", Name: "Debian (Netzinstallation)", Kind: "iso", Note: "PC/Server, lädt Pakete aus dem Netz", Source: "cdimage.debian.org",
			resolve: sums("https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/", "SHA256SUMS", `^debian-(\d+\.\d+(?:\.\d+)?)-amd64-netinst\.iso$`)},
		{ID: "debian-live", Arch: "amd64", Name: "Debian Live (GNOME)", Kind: "iso", Note: "PC/Laptop, ausprobieren + installieren", Source: "cdimage.debian.org",
			resolve: sums("https://cdimage.debian.org/debian-cd/current-live/amd64/iso-hybrid/", "SHA256SUMS", `^debian-live-(\d+\.\d+(?:\.\d+)?)-amd64-gnome\.iso$`)},
		{ID: "debian-live-kde", Arch: "amd64", Name: "Debian Live (KDE)", Kind: "iso", Note: "PC/Laptop", Source: "cdimage.debian.org",
			resolve: sums("https://cdimage.debian.org/debian-cd/current-live/amd64/iso-hybrid/", "SHA256SUMS", `^debian-live-(\d+\.\d+(?:\.\d+)?)-amd64-kde\.iso$`)},
		{ID: "fedora", Arch: "amd64", Name: "Fedora Workstation", Kind: "iso", Note: "PC/Laptop", Source: "dl.fedoraproject.org",
			resolve: fedora("Workstation/x86_64/iso/", re(`^Fedora-Workstation-Live-(?:x86_64-)?(\d+-[\d.]+)(?:\.x86_64)?\.iso$`))},
		{ID: "opensuse", Arch: "amd64", Name: "openSUSE Tumbleweed", Kind: "iso", Note: "PC/Laptop, immer aktuell", Source: "download.opensuse.org",
			resolve: fixed("https://download.opensuse.org/tumbleweed/iso/openSUSE-Tumbleweed-DVD-x86_64-Current.iso")},
		{ID: "arch", Arch: "amd64", Name: "Arch Linux", Kind: "iso", Note: "für Fortgeschrittene", Source: "geo.mirror.pkgbuild.com",
			resolve: sums("https://geo.mirror.pkgbuild.com/iso/latest/", "sha256sums.txt", `^archlinux-(\d{4}\.\d{2}\.\d{2})-x86_64\.iso$`)},
		{ID: "alpine", Arch: "amd64", Name: "Alpine Linux (Standard)", Kind: "iso", Note: "klein, Server/Router", Source: "dl-cdn.alpinelinux.org",
			resolve: func(c *Client) (Release, error) { return alpine(c, "x86_64", "alpine-standard") }},
		{ID: "kali", Arch: "amd64", Name: "Kali Linux (Installer)", Kind: "iso", Note: "Sicherheitstests", Source: "cdimage.kali.org",
			resolve: sums("https://cdimage.kali.org/current/", "SHA256SUMS", `^kali-linux-(\d{4}\.\d+[a-z]?)-installer-amd64\.iso$`)},

		// ---- ARM (64 Bit) ----
		{ID: "raspios", Arch: "arm64", Name: "Raspberry Pi OS (64 Bit, Desktop)", Kind: "img", Note: "Raspberry Pi 3/4/5, Zero 2", Source: "downloads.raspberrypi.com",
			resolve: func(c *Client) (Release, error) { return raspios(c, "Raspberry Pi OS (64-bit)") }},
		{ID: "raspios-lite", Arch: "arm64", Name: "Raspberry Pi OS Lite (64 Bit)", Kind: "img", Note: "Raspberry Pi 3/4/5, Zero 2 – ohne Desktop", Source: "downloads.raspberrypi.com",
			resolve: func(c *Client) (Release, error) { return raspios(c, "Raspberry Pi OS Lite (64-bit)") }},
		{ID: "ubuntu-rpi", Arch: "arm64", Name: "Ubuntu Desktop für Raspberry Pi (LTS)", Kind: "img", Note: "Raspberry Pi 4/5", Source: "cdimage.ubuntu.com",
			resolve: ubuntuCdimage("", "preinstalled-desktop-arm64+raspi.img.xz")},
		{ID: "ubuntu-server-rpi", Arch: "arm64", Name: "Ubuntu Server für Raspberry Pi (LTS)", Kind: "img", Note: "Raspberry Pi 3/4/5", Source: "cdimage.ubuntu.com",
			resolve: ubuntuCdimage("", "preinstalled-server-arm64+raspi.img.xz")},
		{ID: "ubuntu", Arch: "arm64", Name: "Ubuntu Desktop (LTS, ARM)", Kind: "iso", Note: "ARM-Rechner mit UEFI (z. B. Snapdragon-Laptops, Ampere, VMs)", Source: "cdimage.ubuntu.com",
			resolve: ubuntuCdimage("", "desktop-arm64.iso")},
		{ID: "ubuntu-server", Arch: "arm64", Name: "Ubuntu Server (LTS, ARM)", Kind: "iso", Note: "ARM-Server mit UEFI", Source: "cdimage.ubuntu.com",
			resolve: ubuntuCdimage("", "live-server-arm64.iso")},
		{ID: "debian", Arch: "arm64", Name: "Debian (Netzinstallation, ARM)", Kind: "iso", Note: "ARM-Rechner mit UEFI", Source: "cdimage.debian.org",
			resolve: sums("https://cdimage.debian.org/debian-cd/current/arm64/iso-cd/", "SHA256SUMS", `^debian-(\d+\.\d+(?:\.\d+)?)-arm64-netinst\.iso$`)},
		{ID: "fedora", Arch: "arm64", Name: "Fedora Workstation (ARM)", Kind: "img", Note: "Raspberry Pi 4, ARM-Rechner mit UEFI", Source: "dl.fedoraproject.org",
			resolve: fedora("Workstation/aarch64/images/", re(`^Fedora-Workstation-(?:Disk-)?(\d+-[\d.]+)\.aarch64\.raw\.xz$`))},
		{ID: "opensuse", Arch: "arm64", Name: "openSUSE Tumbleweed (ARM)", Kind: "iso", Note: "ARM-Rechner mit UEFI", Source: "download.opensuse.org",
			resolve: fixed("https://download.opensuse.org/ports/aarch64/tumbleweed/iso/openSUSE-Tumbleweed-DVD-aarch64-Current.iso")},
		{ID: "alpine", Arch: "arm64", Name: "Alpine Linux (Standard, ARM)", Kind: "iso", Note: "ARM-Rechner mit UEFI", Source: "dl-cdn.alpinelinux.org",
			resolve: func(c *Client) (Release, error) { return alpine(c, "aarch64", "alpine-standard") }},
		{ID: "alpine-rpi", Arch: "arm64", Name: "Alpine Linux für Raspberry Pi", Kind: "tar", Note: "Raspberry Pi 3/4/5 – Dateien auf FAT32", Source: "dl-cdn.alpinelinux.org",
			resolve: func(c *Client) (Release, error) { return alpine(c, "aarch64", "alpine-rpi") }},
		{ID: "kali", Arch: "arm64", Name: "Kali Linux (Installer, ARM)", Kind: "iso", Note: "ARM-Rechner mit UEFI", Source: "cdimage.kali.org",
			resolve: sums("https://cdimage.kali.org/current/", "SHA256SUMS", `^kali-linux-(\d{4}\.\d+[a-z]?)-installer-arm64\.iso$`)},

		// ---- ARM (32 Bit) ----
		{ID: "raspios-lite", Arch: "armhf", Name: "Raspberry Pi OS Lite (32 Bit)", Kind: "img", Note: "ältere Raspberry Pi (1, 2, Zero)", Source: "downloads.raspberrypi.com",
			resolve: func(c *Client) (Release, error) { return raspios(c, "Raspberry Pi OS Lite (32-bit)") }},
		{ID: "raspios", Arch: "armhf", Name: "Raspberry Pi OS (32 Bit, Desktop)", Kind: "img", Note: "ältere Raspberry Pi (2, 3)", Source: "downloads.raspberrypi.com",
			resolve: func(c *Client) (Release, error) { return raspios(c, "Raspberry Pi OS (32-bit)") }},
	}
}

// Archs: gültige Architekturen mit Erklärung.
var Archs = map[string]string{"amd64": "PC/Laptop (x86-64, Intel/AMD)", "arm64": "ARM 64 Bit (Raspberry Pi 3/4/5, ARM-Laptops/-Server)", "armhf": "ARM 32 Bit (ältere Raspberry Pi)"}

// NormArch vereinheitlicht Architekturnamen (x86_64 → amd64, aarch64 → arm64, …).
func NormArch(a string) string {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "", "amd64", "x86_64", "x64", "x86-64", "pc", "intel", "amd":
		return "amd64"
	case "arm64", "aarch64", "arm":
		return "arm64"
	case "armhf", "armv7", "armv7l", "arm32", "armel", "armv6":
		return "armhf"
	}
	return strings.ToLower(a)
}

// Find sucht id (auch „id:arch“) für arch. Gibt es den Eintrag nur für eine Architektur und
// wurde keine verlangt, wird diese genommen (z. B. „raspios-lite“ → arm64 vor armhf).
func Find(id, arch string) (*Entry, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndex(id, ":"); i > 0 {
		id, arch = id[:i], id[i+1:]
	}
	var cands []*Entry
	for _, e := range Catalog() {
		if e.ID == id {
			cands = append(cands, e)
		}
	}
	if len(cands) == 0 {
		return nil, fmt.Errorf("unbekannte Distribution %q – Liste: fpt usb linux liste", id)
	}
	if strings.TrimSpace(arch) == "" {
		for _, e := range cands {
			if e.Arch == "amd64" {
				return e, nil
			}
		}
		return cands[0], nil
	}
	a := NormArch(arch)
	for _, e := range cands {
		if e.Arch == a {
			return e, nil
		}
	}
	var have []string
	for _, e := range cands {
		have = append(have, e.Arch)
	}
	return nil, fmt.Errorf("%s gibt es nicht für %s (nur %s)", id, a, strings.Join(have, ", "))
}
