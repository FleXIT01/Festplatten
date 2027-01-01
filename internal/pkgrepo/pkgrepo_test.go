package pkgrepo

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/distro"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAptSources(t *testing.T) {
	r := t.TempDir()
	write(t, r+"/usr/lib/os-release", "ID=ubuntu\nVERSION_CODENAME=noble\n")
	os.MkdirAll(r+"/etc", 0o755)
	os.Symlink("/usr/lib/os-release", r+"/etc/os-release")
	s, err := AptSources(r)
	if err != nil || len(s) != 3 || s[1].Suite != "noble-updates" {
		t.Fatalf("ohne Einträge: %+v %v", s, err)
	}
	write(t, r+"/etc/apt/sources.list", "# deb http://x y z\ndeb [arch=amd64,i386 signed-by=/k.gpg] http://a.example/u noble main extra # x\ndeb-src http://a b c\ndeb http://flach ./\ndeb kaputt\n")
	write(t, r+"/etc/apt/sources.list.d/u.sources", "Types: deb deb-src\nURIs: http://b.example/u\nSuites: noble-updates noble-security\nComponents: main\nSigned-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n abc\n\nEnabled: no\nTypes: deb\nURIs: http://aus\nSuites: x\nComponents: y\n")
	write(t, r+"/etc/apt/sources.list.d/kaputt.list", "deb http://x y z\x00\x00")
	s, err = AptSources(r)
	if err != nil || len(s) != 4 {
		t.Fatalf("%+v %v", s, err)
	}
	if s[0].SignedBy != "/k.gpg" || len(s[0].Archs) != 2 || len(s[0].Components) != 2 || s[1].Suite != "./" || !strings.Contains(s[2].SignedBy, "BLOCK-----\n\nabc") {
		t.Errorf("%+v", s)
	}
}

// TestRooted: Verknüpfungen dürfen nie aus dem reparierten System hinausführen.
func TestRooted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("gebraucht wird es nur für Linux-Systeme")
	}
	r := t.TempDir()
	os.MkdirAll(r+"/usr/lib", 0o755)
	os.Symlink("usr/lib", r+"/lib")
	os.Symlink("/etc/passwd", r+"/usr/lib/abs")
	os.Symlink("../../../../../../etc/passwd", r+"/usr/lib/rel")
	os.Symlink("kreis", r+"/kreis")
	for in, want := range map[string]string{"/lib/abs": "/etc/passwd", "/lib/rel": "/etc/passwd", "/lib/neu/x": "/usr/lib/neu/x", "../../x": "/x"} {
		if got, err := Rooted(r, in); err != nil || got != r+want {
			t.Errorf("%s: %s %v, erwartet %s", in, got, err, want)
		}
	}
	if _, err := Rooted(r, "/kreis"); err == nil {
		t.Error("Kreis nicht bemerkt")
	}
}

// TestCompareDeb vergleicht mit dem echten dpkg.
func TestCompareDeb(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skip("dpkg fehlt")
	}
	rnd := rand.New(rand.NewSource(1))
	parts := []string{"1", "0", "10", "09", ".", "~", "+", "a", "rc", "ubuntu", "-", "2"}
	mk := func() string {
		s := "1"
		if rnd.Intn(4) == 0 {
			s = "2:1"
		}
		for i := rnd.Intn(5); i >= 0; i-- {
			s += parts[rnd.Intn(len(parts))]
		}
		return s + "1"
	}
	for i := 0; i < 400; i++ {
		a, b := mk(), mk()
		c := CompareDeb(a, b)
		op := map[int]string{-1: "lt", 0: "eq", 1: "gt"}[c]
		if exec.Command("dpkg", "--compare-versions", a, op, b).Run() != nil {
			t.Fatalf("%s und %s: dpkg sagt nicht %s", a, b, op)
		}
	}
}

// aptServer stellt eine kleine, mit echtem GnuPG signierte Paketquelle bereit.
func aptServer(t *testing.T) (root string, files map[string][]byte, c *distro.Client) {
	t.Helper()
	if _, err := exec.LookPath("gpg"); err != nil || runtime.GOOS == "windows" { // das gpg von Git versteht keine Windows-Pfade
		t.Skip("gpg fehlt")
	}
	home, err := os.MkdirTemp("", "repo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run(); os.RemoveAll(home) })
	gpg := func(a ...string) []byte {
		out, err := exec.Command("gpg", append([]string{"--homedir", home, "--batch", "--yes", "--passphrase", ""}, a...)...).Output()
		if err != nil {
			t.Fatalf("gpg %v: %v", a, err)
		}
		return out
	}
	gpg("--quick-gen-key", "Test", "ed25519", "sign", "never")
	deb := []byte("paketinhalt")
	list := fmt.Sprintf("Package: kern\nVersion: 1.0-1\nArchitecture: amd64\nFilename: pool/kern_1.deb\nSize: 11\nSHA256: %x\nDepends: libc6 (>= 2), a | b, c:any\n\nPackage: kern\nVersion: 1.0-2\nArchitecture: amd64\nFilename: pool/kern_2.deb\nSHA256: %x\n\nPackage: boese\nVersion: 1\nArchitecture: all\nFilename: ../../x\nSHA256: %x\n", sha256.Sum256(deb), sha256.Sum256(deb), sha256.Sum256(deb))
	rel := fmt.Sprintf("Origin: Test\nSHA256:\n %x %d main/binary-amd64/Packages\n", sha256.Sum256([]byte(list)), len(list))
	write(t, home+"/Release", rel)
	files = map[string][]byte{"/dists/test/InRelease": gpg("-o", "-", "--clear-sign", home+"/Release"), "/dists/test/main/binary-amd64/Packages": []byte(list),
		"/pool/kern_1.deb": deb, "/pool/kern_2.deb": []byte("verändert!!")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	root = t.TempDir()
	write(t, root+"/usr/share/keyrings/test.gpg", string(gpg("--export")))
	write(t, root+"/etc/apt/sources.list", "deb [signed-by=/usr/share/keyrings/test.gpg] "+srv.URL+" test main\n")
	return root, files, distro.NewClient()
}

func TestAptSigned(t *testing.T) {
	root, files, c := aptServer(t)
	a, err := OpenApt(c, root, "amd64", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Find("kern", "1.0-1")
	if err != nil || p.Version != "1.0-1" || strings.Join(p.Depends, " ") != "libc6 a c" {
		t.Fatalf("%+v %v", p, err)
	}
	f, err := p.Fetch(c, t.TempDir())
	if b, _ := os.ReadFile(f); err != nil || string(b) != "paketinhalt" {
		t.Fatalf("%v %q", err, b)
	}
	if p, _ = a.Find("kern", "0.9"); p.Version != "1.0-2" {
		t.Errorf("neueste Version: %+v", p)
	}
	dir := t.TempDir()
	if _, err := p.Fetch(c, dir); err == nil {
		t.Error("verändertes Paket angenommen")
	}
	if l, _ := os.ReadDir(dir); len(l) != 0 {
		t.Errorf("verändertes Paket liegt noch da: %v", l)
	}
	if _, err := a.Find("boese", ""); err == nil {
		t.Error("Pfad aus der Quelle hinaus angenommen")
	}
	if a, err := OpenApt(c, root, "amd64", func(n string) bool { return n == "anders" }, nil); err != nil || len(a.Packages) != 0 {
		t.Errorf("Auswahl: %v %v", a, err)
	}
	good := files["/dists/test/InRelease"]
	files["/dists/test/InRelease"] = []byte(strings.Replace(string(good), "Origin: Test", "Origin: Best", 1))
	if _, err := OpenApt(c, root, "amd64", nil, nil); err == nil {
		t.Error("veränderte Übersicht angenommen")
	}
	files["/dists/test/InRelease"] = good
	files["/dists/test/main/binary-amd64/Packages"] = append(files["/dists/test/main/binary-amd64/Packages"], '\n')
	if _, err := OpenApt(c, root, "amd64", nil, nil); err == nil {
		t.Error("veränderte Paketliste angenommen")
	}
	os.Remove(root + "/usr/share/keyrings/test.gpg")
	if _, err := OpenApt(c, root, "amd64", nil, nil); err == nil {
		t.Error("ohne Schlüssel angenommen")
	}
}

// TestAptReal prüft die echten Quellen (FPT_NETZ=1): nur os-release vorhanden, alles andere zerstört.
func TestAptReal(t *testing.T) {
	if os.Getenv("FPT_NETZ") == "" {
		t.Skip("FPT_NETZ nicht gesetzt")
	}
	for _, o := range []string{"ID=ubuntu\nVERSION_CODENAME=noble\n", "ID=ubuntu\nVERSION_CODENAME=trusty\n", "ID=debian\nVERSION_CODENAME=bookworm\n"} {
		o := o
		t.Run(strings.Fields(o)[1], func(t *testing.T) {
			t.Parallel()
			r := t.TempDir()
			write(t, r+"/etc/os-release", o)
			c := distro.NewClient()
			a, err := OpenApt(c, r, "amd64", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			p, err := a.Find("libc6", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Fetch(c, t.TempDir()); err != nil {
				t.Error(err)
			}
			t.Log(len(a.Packages), p.Name, p.Version, a.Problems)
		})
	}
}
