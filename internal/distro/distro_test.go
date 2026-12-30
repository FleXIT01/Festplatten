package distro

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fixtures: Pfad (Host + Pfad) → Inhalt. Verzeichnisse enden auf „/“ und werden als
// Apache-artige Liste ausgeliefert.
func fixtures(t *testing.T) map[string]string {
	rd := func(n string) string {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	dir := func(names ...string) string {
		var b strings.Builder
		b.WriteString(`<html><body><a href="?C=N;O=D">Name</a> <a href="/">Parent Directory</a>`)
		for _, n := range names {
			b.WriteString(`<a href="` + n + `">` + n + `</a>`)
		}
		return b.String()
	}
	ub := rd("ubuntu-releases-26.04-SHA256SUMS")
	cd := rd("ubuntu-cdimage-26.04-SHA256SUMS")
	return map[string]string{
		// echte Verzeichnisstruktur von releases.ubuntu.com (gekürzt); 26.10/27.04 sind keine LTS,
		// 28.04 als künftige LTS ohne Prüfsummen (noch nicht erschienen)
		"releases.ubuntu.com/":                                 dir("24.04.5.1/", "24.04/", "25.10/", "26.04.1/", "26.04/", "26.10/", "28.04/", "noble/", "resolute/"),
		"releases.ubuntu.com/26.04/SHA256SUMS":                 ub,
		"releases.ubuntu.com/24.04/SHA256SUMS":                 "1234567812345678123456781234567812345678123456781234567812345678 *ubuntu-24.04.3-desktop-amd64.iso\n",
		"cdimage.ubuntu.com/releases/":                         dir("24.04/", "26.04.1/", "26.04/", "27.04/"),
		"cdimage.ubuntu.com/releases/26.04/release/SHA256SUMS": cd,
		"cdimage.ubuntu.com/kubuntu/releases/":                 dir("/kubuntu/", "24.04/", "26.04/"),
		"cdimage.ubuntu.com/kubuntu/releases/26.04/release/SHA256SUMS": "95ce9cf68f13015b9a88bd1ef86fcf7eda77c99979fda48c69e28aa0a84f88ac *kubuntu-26.04-desktop-amd64.iso\n" +
			"831e4d4bb85098339ba43d3502cd6619b27e76daf37246a084cd68a6413090b8 *kubuntu-26.04.1-desktop-amd64.iso\n",
		"cdimage.debian.org/debian-cd/current/amd64/iso-cd/SHA256SUMS": rd("debian-amd64-SHA256SUMS"),
		"mirrors.edge.kernel.org/linuxmint/stable/":                    dir("21.3/", "22.1/", "22.2/", "9/"),
		"mirrors.edge.kernel.org/linuxmint/stable/22.2/sha256sum.txt": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd *linuxmint-22.2-cinnamon-64bit.iso\n" +
			"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee *linuxmint-22.2-xfce-64bit.iso\n",
		"dl.fedoraproject.org/pub/fedora/linux/releases/":                                                                    dir("41/", "42/", "43/", "test/"),
		"dl.fedoraproject.org/pub/fedora/linux/releases/43/Workstation/x86_64/iso/":                                          dir("Fedora-Workstation-43-1.6-x86_64-CHECKSUM", "Fedora-Workstation-Live-43-1.6.x86_64.iso"),
		"dl.fedoraproject.org/pub/fedora/linux/releases/43/Workstation/x86_64/iso/Fedora-Workstation-43-1.6-x86_64-CHECKSUM": rd("fedora-CHECKSUM"),
		"download.opensuse.org/tumbleweed/iso/openSUSE-Tumbleweed-DVD-x86_64-Current.iso.sha256":                             "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff  openSUSE-Tumbleweed-DVD-x86_64-Snapshot20261205-Media.iso\n",
		"geo.mirror.pkgbuild.com/iso/latest/sha256sums.txt": "0101010101010101010101010101010101010101010101010101010101010101  archlinux-2026.12.01-x86_64.iso\n" +
			"0202020202020202020202020202020202020202020202020202020202020202  archlinux-bootstrap-2026.12.01-x86_64.tar.zst\n" +
			"0303030303030303030303030303030303030303030303030303030303030303  archlinux-x86_64.iso\n",
		"dl-cdn.alpinelinux.org/alpine/latest-stable/releases/aarch64/latest-releases.yaml": rd("alpine-aarch64.yaml"),
		"cdimage.kali.org/current/SHA256SUMS": "0404040404040404040404040404040404040404040404040404040404040404  kali-linux-2026.4-installer-amd64.iso\n" +
			"0505050505050505050505050505050505050505050505050505050505050505  kali-linux-2026.4-installer-arm64.iso\n" +
			"0606060606060606060606060606060606060606060606060606060606060606  kali-linux-2026.4-live-amd64.iso\n",
		"downloads.raspberrypi.com/os_list_imagingutility_v4.json": rd("rpi.json"),
	}
}

func fixtureClient(t *testing.T, files map[string]string) (*Client, *httptest.Server) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		c, ok := files[p]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(c))
	}))
	t.Cleanup(srv.Close)
	c := NewClient()
	c.Rewrite = func(u string) string { return srv.URL + "/" + strings.TrimPrefix(u, "https://") }
	return c, srv
}

func TestResolveFixtures(t *testing.T) {
	c, _ := fixtureClient(t, fixtures(t))
	cases := []struct{ id, arch, url, sha, ver string }{
		{"ubuntu", "", "https://releases.ubuntu.com/26.04/ubuntu-26.04.1-desktop-amd64.iso", "601e30fbf5d97759367c632e2c33630665039b7e2158fd068403da3ccf1bda1f", "26.04.1"},
		{"ubuntu-server", "amd64", "https://releases.ubuntu.com/26.04/ubuntu-26.04.1-live-server-amd64.iso", "cc8a95cde20f6ced61a322420de00f10cc3c90ced545daa46cb9c1a117f1d927", "26.04.1"},
		{"ubuntu", "arm64", "https://cdimage.ubuntu.com/releases/26.04/release/ubuntu-26.04.1-desktop-arm64.iso", "c54d196489d3c867975fb3bbb72ca52ec2e137456e305481f81096304e4d2517", "26.04.1"},
		{"ubuntu-server", "aarch64", "https://cdimage.ubuntu.com/releases/26.04/release/ubuntu-26.04.1-live-server-arm64.iso", "af78753c94b924c85c4964c670692a853f7c80299a4064e317edad95462e3168", "26.04.1"},
		{"ubuntu-rpi", "", "https://cdimage.ubuntu.com/releases/26.04/release/ubuntu-26.04.1-preinstalled-desktop-arm64+raspi.img.xz", "8216f54cc1df2fcf7de37530a7edccdd200abd7dcfbc5d4f0407df7513544d6a", "26.04.1"},
		{"ubuntu-server-rpi", "", "https://cdimage.ubuntu.com/releases/26.04/release/ubuntu-26.04.1-preinstalled-server-arm64+raspi.img.xz", "d59ef9c6e85b906995501f166d00726ab80b59be7b65cdeac0fa31b996053e13", "26.04.1"},
		{"kubuntu", "", "https://cdimage.ubuntu.com/kubuntu/releases/26.04/release/kubuntu-26.04.1-desktop-amd64.iso", "831e4d4bb85098339ba43d3502cd6619b27e76daf37246a084cd68a6413090b8", "26.04.1"},
		{"debian", "", "https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/debian-13.2.0-amd64-netinst.iso", strings.Repeat("1", 64), "13.2.0"},
		{"mint", "", "https://mirrors.edge.kernel.org/linuxmint/stable/22.2/linuxmint-22.2-cinnamon-64bit.iso", strings.Repeat("d", 64), "22.2"},
		{"mint-xfce", "", "https://mirrors.edge.kernel.org/linuxmint/stable/22.2/linuxmint-22.2-xfce-64bit.iso", strings.Repeat("e", 64), "22.2"},
		{"fedora", "", "https://dl.fedoraproject.org/pub/fedora/linux/releases/43/Workstation/x86_64/iso/Fedora-Workstation-Live-43-1.6.x86_64.iso", strings.Repeat("4", 64), "43-1.6"},
		{"opensuse", "x86_64", "https://download.opensuse.org/tumbleweed/iso/openSUSE-Tumbleweed-DVD-x86_64-Snapshot20261205-Media.iso", strings.Repeat("f", 64), "20261205"},
		{"arch", "", "https://geo.mirror.pkgbuild.com/iso/latest/archlinux-2026.12.01-x86_64.iso", strings.Repeat("01", 32), "2026.12.01"},
		{"alpine-rpi", "", "https://dl-cdn.alpinelinux.org/alpine/latest-stable/releases/aarch64/alpine-rpi-3.23.1-aarch64.tar.gz", strings.Repeat("6", 64), "3.23.1"},
		{"alpine", "arm64", "https://dl-cdn.alpinelinux.org/alpine/latest-stable/releases/aarch64/alpine-standard-3.23.1-aarch64.iso", strings.Repeat("7", 64), "3.23.1"},
		{"kali", "", "https://cdimage.kali.org/current/kali-linux-2026.4-installer-amd64.iso", strings.Repeat("04", 32), "2026.4"},
		{"kali", "arm64", "https://cdimage.kali.org/current/kali-linux-2026.4-installer-arm64.iso", strings.Repeat("05", 32), "2026.4"},
		{"raspios", "", "https://downloads.raspberrypi.com/raspios_arm64/images/raspios_arm64-2026-10-01/2026-10-01-raspios-trixie-arm64.img.xz", strings.Repeat("9", 64), "2026-10-01"},
		{"raspios-lite", "arm64", "https://downloads.raspberrypi.com/raspios_lite_arm64/images/x/2026-10-01-raspios-trixie-arm64-lite.img.xz", strings.Repeat("b", 64), "2026-10-01"},
	}
	for _, tc := range cases {
		e, err := Find(tc.id, tc.arch)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.id, tc.arch, err)
		}
		r, err := e.Resolve(c)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.id, tc.arch, err)
		}
		if r.URL != tc.url || r.SHA256 != tc.sha || r.Version != tc.ver {
			t.Fatalf("%s/%s:\n URL %s\n SHA %s\n Ver %s", tc.id, tc.arch, r.URL, r.SHA256, r.Version)
		}
	}
	// Raspberry Pi OS: Prüfsumme des entpackten Abbilds wird mitgeliefert.
	e, _ := Find("raspios", "arm64")
	r, _ := e.Resolve(c)
	if r.ExtractSHA256 != strings.Repeat("8", 64) || r.ExtractSize != 6400000000 {
		t.Fatalf("raspios Extract: %+v", r)
	}
	// Eintrag ohne Download-Prüfsumme und ohne .sha256-Datei: Fehler statt ungeprüftem Download.
	e, _ = Find("raspios-lite", "armhf")
	if _, err := e.Resolve(c); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("ohne Prüfsumme: %v", err)
	}
	// Nicht erreichbare Quelle: verständlicher Fehler mit Distributionsnamen.
	e, _ = Find("debian-live", "")
	if _, err := e.Resolve(c); err == nil || !strings.Contains(err.Error(), "Debian Live") {
		t.Fatalf("fehlende Quelle: %v", err)
	}
}

func TestFindAndArch(t *testing.T) {
	if e, err := Find("raspios-lite", ""); err != nil || e.Arch != "arm64" {
		t.Fatalf("raspios-lite ohne Arch: %v %v", e, err)
	}
	if e, err := Find("raspios-lite:armv7", ""); err != nil || e.Arch != "armhf" {
		t.Fatalf("id:arch: %v %v", e, err)
	}
	if _, err := Find("mint", "arm64"); err == nil || !strings.Contains(err.Error(), "nur amd64") {
		t.Fatalf("mint arm64: %v", err)
	}
	if _, err := Find("gibtsnicht", ""); err == nil {
		t.Fatal("unbekannt nicht erkannt")
	}
	seen := map[string]bool{}
	for _, e := range Catalog() {
		k := e.ID + "/" + e.Arch
		if seen[k] {
			t.Fatalf("doppelt: %s", k)
		}
		seen[k] = true
		if Archs[e.Arch] == "" || e.Name == "" || e.Note == "" || e.resolve == nil || (e.Kind != "iso" && e.Kind != "img" && e.Kind != "tar") {
			t.Fatalf("unvollständig: %+v", e)
		}
	}
}

func TestCompareVersionsAndSums(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"26.04.1", "26.04", 1}, {"26.04", "26.04.1", -1}, {"10", "9", 1}, {"22.2", "22.10", -1}, {"2026.12.01", "2026.11.30", 1}, {"43-1.6", "43-1.10", -1}, {"3.23.1", "3.23.1", 0}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Fatalf("%s vs %s = %d", c.a, c.b, got)
		}
	}
	m := ParseSums([]byte("# Kommentar\n" + strings.Repeat("a", 64) + " *x.iso\n" + strings.Repeat("B", 64) + "  ./y name.iso\nSHA256 (z.raw.xz) = " + strings.Repeat("c", 64) + "\nMüll\n"))
	if m["x.iso"] != strings.Repeat("a", 64) || m["y name.iso"] != strings.Repeat("b", 64) || m["z.raw.xz"] != strings.Repeat("c", 64) || len(m) != 3 {
		t.Fatalf("ParseSums: %v", m)
	}
}

func TestDownloadResumeAndVerify(t *testing.T) {
	data := bytes.Repeat([]byte("fpt-linux-stick-"), 200000)
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	var ranges []string
	cut := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if cut && r.Header.Get("Range") == "" { // erster Versuch bricht nach 1 MB ab
			cut = false
			w.Header().Set("Content-Length", "3200000")
			w.WriteHeader(200)
			w.Write(data[:1000000])
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, _ := hj.Hijack()
				conn.Close()
			}
			return
		}
		http.ServeContent(w, r, "x.img", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	c := NewClient()
	dir := t.TempDir()
	dest := filepath.Join(dir, "x.img")
	rel := Release{URL: srv.URL + "/x.img", File: "x.img", SHA256: want}
	if err := c.Download(rel, dest); err == nil {
		t.Fatal("abgebrochener Download nicht gemeldet")
	}
	if st, err := os.Stat(dest + ".part"); err != nil || st.Size() != 1000000 {
		t.Fatalf("Teildatei: %v", err)
	}
	if err := c.Download(rel, dest); err != nil {
		t.Fatal(err)
	}
	if ranges[len(ranges)-1] != "bytes=1000000-" {
		t.Fatalf("nicht fortgesetzt: %v", ranges)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatal("Inhalt falsch")
	}
	// vorhandene, korrekte Datei: kein neuer Download
	n := len(ranges)
	if err := c.Download(rel, dest); err != nil || len(ranges) != n {
		t.Fatalf("erneuter Download: %v (%d Anfragen)", err, len(ranges)-n)
	}
	// falsche Prüfsumme: Fehler, keine Datei
	bad := rel
	bad.SHA256 = strings.Repeat("0", 64)
	dest2 := filepath.Join(dir, "y.img")
	if err := c.Download(bad, dest2); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("falsche Prüfsumme: %v", err)
	}
	if _, err := os.Stat(dest2); err == nil {
		t.Fatal("Datei mit falscher Prüfsumme behalten")
	}
	if _, err := os.Stat(dest2 + ".part"); err == nil {
		t.Fatal("Teildatei mit falscher Prüfsumme behalten")
	}
	// Datenstrom: Prüfsumme nach dem Lesen
	s, err := c.Stream(rel)
	if err != nil {
		t.Fatal(err)
	}
	io.CopyN(io.Discard, s, 1234)
	if err := s.Verify(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, _ = c.Stream(bad)
	if err := s.Verify(); err == nil {
		t.Fatal("Stream: falsche Prüfsumme nicht erkannt")
	}
	s.Close()
}

func TestDownloadStall(t *testing.T) {
	old := stallTimeout
	stallTimeout = 300 * time.Millisecond
	defer func() { stallTimeout = old }()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.WriteHeader(200)
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer srv.Close()
	defer close(release)
	c := NewClient()
	start := time.Now()
	err := c.Download(Release{URL: srv.URL + "/x", File: "x", SHA256: strings.Repeat("0", 64)}, filepath.Join(t.TempDir(), "x"))
	if err == nil || !strings.Contains(err.Error(), "still") || time.Since(start) > 10*time.Second {
		t.Fatalf("Hänger nicht erkannt: %v nach %v", err, time.Since(start))
	}
}

// Anhalten wirkt auch, wenn gerade nichts über die Leitung kommt. Danach geht es an derselben Stelle weiter.
func TestDownloadAnhalten(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 10000)
	sum := sha256.Sum256(data)
	hang := make(chan struct{})
	first := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first {
			first = false
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Write(data[:50000])
			w.(http.Flusher).Flush()
			<-hang
			return
		}
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	defer close(hang)
	dest := filepath.Join(t.TempDir(), "x")
	c := NewClient()
	stop := time.Now().Add(400 * time.Millisecond)
	c.Stop = func() bool { return time.Now().After(stop) }
	rel := Release{URL: srv.URL + "/x", File: "x", SHA256: hex.EncodeToString(sum[:])}
	start := time.Now()
	if err := c.Download(rel, dest); err != ErrStopped || time.Since(start) > 5*time.Second {
		t.Fatalf("Anhalten: %v nach %v", err, time.Since(start))
	}
	if st, err := os.Stat(dest + ".part"); err != nil || st.Size() != 50000 {
		t.Fatalf("Teildatei fehlt: %v", err)
	}
	c.Stop = nil
	if err := c.Download(rel, dest); err != nil {
		t.Fatal(err)
	}
}

// Eine Teildatei kann zu einer anderen Fassung gehören, zu lang oder schon vollständig sein. Die vorhandene Datei
// verschwindet erst, wenn die neue geprüft ist.
func TestDownloadTeildatei(t *testing.T) {
	data := bytes.Repeat([]byte("neue fassung "), 10000)
	sum := sha256.Sum256(data)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	rel := Release{URL: srv.URL + "/x", File: "x", SHA256: hex.EncodeToString(sum[:])}
	for name, tc := range map[string]struct {
		part []byte
		hits int
	}{
		"andere Fassung": {bytes.Repeat([]byte("alte"), 1000), 2},
		"zu lang":        {make([]byte, len(data)+100), 2},
		"vollständig":    {data, 0},
	} {
		dest := filepath.Join(t.TempDir(), "x")
		os.WriteFile(dest, []byte("alt"), 0o644)
		os.WriteFile(dest+".part", tc.part, 0o644)
		hits = 0
		if err := NewClient().Download(rel, dest); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := os.ReadFile(dest); !bytes.Equal(got, data) || hits != tc.hits {
			t.Fatalf("%s: Inhalt falsch oder %d Anfragen", name, hits)
		}
	}
	dest := filepath.Join(t.TempDir(), "x")
	os.WriteFile(dest, []byte("alt"), 0o644)
	bad := rel
	bad.URL = "http://127.0.0.1:1/x"
	if err := NewClient().Download(bad, dest); err == nil {
		t.Fatal("kein Fehler ohne Verbindung")
	}
	if b, _ := os.ReadFile(dest); string(b) != "alt" {
		t.Fatal("vorhandene Datei ist weg, obwohl nichts Neues geladen wurde")
	}
}

// Echte Quellen (nur mit FPT_ONLINE=1, z. B. in der CI): jede Distribution muss sich auflösen
// lassen, die Datei muss existieren (HEAD/Range-Anfrage).
func TestOnlineCatalog(t *testing.T) {
	if os.Getenv("FPT_ONLINE") == "" {
		t.Skip("nur mit FPT_ONLINE=1")
	}
	only := os.Getenv("FPT_ONLINE_ONLY") // z. B. „ubuntu“ für nur Ubuntu-Einträge
	c := NewClient()
	var failed []string
	for _, e := range Catalog() {
		if only != "" && !strings.Contains(e.ID, only) {
			continue
		}
		r, err := e.Resolve(c)
		if err != nil {
			failed = append(failed, err.Error())
			continue
		}
		resp, done, err := c.open(r.URL, 0)
		if err != nil {
			failed = append(failed, e.ID+"/"+e.Arch+": "+err.Error())
			continue
		}
		size := resp.ContentLength
		resp.Body.Close()
		done()
		t.Logf("OK %-18s %-5s %-12s %6.2f GB  %s", e.ID, e.Arch, r.Version, float64(size)/1e9, r.URL)
	}
	if len(failed) > 0 {
		t.Fatalf("%d Quellen fehlerhaft:\n%s", len(failed), strings.Join(failed, "\n"))
	}
}

// Ein Spiegelserver, der die erste Verbindung abbricht, verhindert die Auflösung nicht.
func TestGetRetriesAfterDroppedConnection(t *testing.T) {
	old := retryPause
	retryPause = 0
	defer func() { retryPause = old }()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
			return
		}
		if r.URL.Path == "/404" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte("liste"))
	}))
	defer srv.Close()
	c := NewClient()
	b, err := c.get(srv.URL + "/x")
	if err != nil || string(b) != "liste" || n != 2 {
		t.Fatalf("b=%q err=%v Versuche=%d", b, err, n)
	}
	n = 1
	if _, err := c.get(srv.URL + "/404"); err == nil || n != 2 {
		t.Fatalf("404 wurde wiederholt oder nicht gemeldet: err=%v Versuche=%d", err, n-1)
	}
}

// TestRetry: Störungen werden überbrückt, klare Absagen nicht wiederholt.
func TestRetry(t *testing.T) {
	old := retryPause
	retryPause = time.Millisecond
	defer func() { retryPause = old }()
	c := &Client{}
	for name, x := range map[string]struct {
		errs []error
		want int
		ok   bool
	}{
		"Leitung":         {[]error{io.ErrUnexpectedEOF, errors.New("http2: timeout"), nil}, 3, true},
		"überlastet":      {[]error{errStatus{errors.New("x"), 503}, nil}, 2, true},
		"gibt es nicht":   {[]error{errStatus{errors.New("x"), 404}, nil}, 1, false},
		"falscher Inhalt": {[]error{errMismatch{errors.New("x")}, nil}, 1, false},
		"Laufwerk voll":   {[]error{&os.PathError{Op: "write", Err: errors.New("voll")}, nil}, 1, false},
		"angehalten":      {[]error{ErrStopped, nil}, 1, false},
		"dauernd weg":     {[]error{io.EOF, io.EOF, io.EOF, io.EOF, io.EOF, nil}, 5, false},
	} {
		n := 0
		err := c.Retry(func() error { n++; return x.errs[n-1] })
		if n != x.want || (err == nil) != x.ok {
			t.Errorf("%s: %d Versuche, %v", name, n, err)
		}
	}
}
