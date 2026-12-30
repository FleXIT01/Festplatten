package pkgrepo

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/distro"
)

func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, n := range tools {
		if _, err := exec.LookPath(n); err != nil {
			t.Skip(n + " fehlt")
		}
	}
}

func sh(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	c := exec.Command(name, args...)
	var e bytes.Buffer
	c.Stderr = &e
	out, err := c.Output()
	if err != nil {
		t.Fatalf("%s %v: %v %s", name, args, err, e.String())
	}
	return out
}

func testKey(t *testing.T) (home string) {
	t.Helper()
	home, err := os.MkdirTemp("", "repo") // kurzer Pfad: gpg-agent legt dort einen Socket an
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run(); os.RemoveAll(home) })
	sh(t, "gpg", "--homedir", home, "--batch", "--passphrase", "", "--quick-gen-key", "Test", "rsa2048", "sign", "never")
	return home
}

func buildRPM(t *testing.T, top, home, name, version string) string {
	t.Helper()
	spec := filepath.Join(top, name+".spec")
	write(t, spec, fmt.Sprintf("Name: %s\nVersion: %s\nRelease: 1\nEpoch: 2\nSummary: x\nLicense: x\nBuildArch: noarch\n%%description\nx\n%%install\nmkdir -p %%{buildroot}/usr/bin\necho %s > %%{buildroot}/usr/bin/%s\n%%files\n/usr/bin/%s\n", name, version, version, name, name))
	sh(t, "rpmbuild", "-bb", "--define", "_topdir "+top, spec)
	f := top + "/RPMS/noarch/" + name + "-" + version + "-1.noarch.rpm"
	if home != "" {
		sh(t, "rpmsign", "--define", "_gpg_name Test", "--define", "_gpg_path "+home, "--addsign", f)
	}
	return f
}

func TestRPMRepo(t *testing.T) {
	need(t, "rpmbuild", "rpmsign", "createrepo_c", "gpg")
	for _, sum := range []string{"sha256", "sha512"} { // openSUSE nimmt SHA-512
		t.Run(sum, func(t *testing.T) { testRPMRepo(t, sum) })
	}
}

func TestXMLSum(t *testing.T) {
	for _, c := range []xmlSum{{"sha", strings.Repeat("a", 40)}, {"sha512", strings.Repeat("a", 64)}, {"sha256", strings.Repeat("g", 64)}, {"sha256", ""}} {
		if a, b := c.hex(); a+b != "" {
			t.Errorf("%+v angenommen", c)
		}
	}
}

func testRPMRepo(t *testing.T, sum string) {
	home, top := testKey(t), t.TempDir()
	buildRPM(t, top, home, "kern", "1.2")
	buildRPM(t, top, home, "kern", "1.10")
	buildRPM(t, top, "", "offen", "1")
	repo := top + "/RPMS/noarch"
	sh(t, "createrepo_c", "--checksum", sum, repo)
	srv := httptest.NewServer(http.StripPrefix("/41/x86_64", http.FileServer(http.Dir(repo))))
	defer srv.Close()
	md, err := os.ReadFile(repo + "/repodata/repomd.xml")
	if err != nil {
		t.Fatal(err)
	}
	link := func(sum string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `<metalink xmlns="http://www.metalinker.org/"><files><file name="repomd.xml"><verification><hash type="sha256">%s</hash></verification><resources><url protocol="http">%s/repodata/repomd.xml</url></resources></file></files></metalink>`, sum, srv.URL+"/41/x86_64")
		}))
		t.Cleanup(s.Close)
		return s
	}
	root := t.TempDir()
	write(t, root+"/etc/os-release", "ID=fedora\nVERSION_ID=41\n")
	write(t, root+"/etc/pki/rpm-gpg/RPM-GPG-KEY-test", string(sh(t, "gpg", "--homedir", home, "--export", "--armor")))
	conf := func(body string) {
		write(t, root+"/etc/yum.repos.d/test.repo", "[aus]\nenabled=0\nbaseurl=http://127.0.0.1:1/\n[test]\nname=x\n"+body+"\n")
	}
	c := distro.NewClient()
	for _, b := range []string{"baseurl=" + srv.URL + "/$releasever/$basearch/", "metalink=" + link(fmt.Sprintf("%x", sha256.Sum256(md))).URL + "/?repo=$releasever"} {
		conf(b)
		r, err := OpenRPM(c, root, "x86_64", nil)
		if err != nil {
			t.Fatal(err)
		}
		p, err := r.Find("kern", "2:1.2-1")
		if err != nil || p.Version != "2:1.2-1" {
			t.Fatalf("%+v %v", p, err)
		}
		if _, err := p.Fetch(c, t.TempDir()); err != nil {
			t.Error(err)
		}
		if p, _ = r.Find("kern", "2:1.1-1"); p.Version != "2:1.10-1" {
			t.Errorf("neueste: %s", p.Version)
		}
		p, err = r.Find("offen", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Fetch(c, t.TempDir()); err == nil {
			t.Error("Paket ohne Signatur angenommen")
		}
	}
	conf("metalink=" + link(strings.Repeat("0", 64)).URL)
	if _, err := OpenRPM(c, root, "x86_64", nil); err == nil {
		t.Error("fremde Übersicht angenommen")
	}
	conf("baseurl=" + srv.URL + "/$releasever/$basearch/")
	write(t, root+"/etc/pki/rpm-gpg/RPM-GPG-KEY-test", string(sh(t, "gpg", "--homedir", testKey(t), "--export", "--armor")))
	r, err := OpenRPM(c, root, "x86_64", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Find("kern", "")
	if _, err := p.Fetch(c, t.TempDir()); err == nil {
		t.Error("Paket mit fremdem Schlüssel angenommen")
	}
}

func TestPacmanRepo(t *testing.T) {
	need(t, "gpg", "bsdtar")
	home, dir := testKey(t), t.TempDir()
	write(t, dir+"/kern-1-1-x86_64.pkg.tar.zst", "paket")
	write(t, dir+"/neu-2-1-any.pkg.tar.zst", "paket2")
	sig := sh(t, "gpg", "--homedir", home, "-o", "-", "--detach-sign", dir+"/kern-1-1-x86_64.pkg.tar.zst")
	write(t, dir+"/neu-2-1-any.pkg.tar.zst.sig", string(sh(t, "gpg", "--homedir", home, "-o", "-", "--detach-sign", dir+"/neu-2-1-any.pkg.tar.zst")))
	db := t.TempDir()
	desc := func(name, ver, arch, body, sig string) {
		s := fmt.Sprintf("%%FILENAME%%\n%s-%s-%s.pkg.tar.zst\n\n%%NAME%%\n%s\n\n%%VERSION%%\n%s\n\n%%ARCH%%\n%s\n\n%%SHA256SUM%%\n%x\n\n", name, ver, arch, name, ver, arch, sha256.Sum256([]byte(body)))
		if sig != "" {
			s += "%PGPSIG%\n" + sig + "\n\n"
		}
		write(t, db+"/"+name+"-"+ver+"/desc", s)
	}
	desc("kern", "1-1", "x86_64", "paket", base64.StdEncoding.EncodeToString(sig))
	desc("neu", "2-1", "any", "paket2", "")
	sh(t, "bsdtar", "-C", db, "-czf", dir+"/core.db", "kern-1-1", "neu-2-1")
	srv := httptest.NewServer(http.StripPrefix("/core/os/x86_64", http.FileServer(http.Dir(dir))))
	defer srv.Close()
	root := t.TempDir()
	write(t, root+"/etc/os-release", "ID=andere\nID_LIKE=arch\n")
	write(t, root+"/etc/pacman.conf", "[options]\nServer = falsch\n#[test]\n[core]\nInclude = /etc/pacman.d/mirrorlist\n")
	write(t, root+"/etc/pacman.d/mirrorlist", "# Liste\nServer = "+srv.URL+"/$repo/os/$arch\n")
	write(t, root+"/usr/share/pacman/keyrings/test.gpg", string(sh(t, "gpg", "--homedir", home, "--export")))
	c := distro.NewClient()
	p, err := OpenPacman(c, root, "x86_64", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"kern", "neu"} {
		x, err := p.Find(n, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.Fetch(c, t.TempDir()); err != nil {
			t.Error(err)
		}
	}
	write(t, dir+"/neu-2-1-any.pkg.tar.zst.sig", string(sig))
	x, _ := p.Find("neu", "")
	if _, err := x.Fetch(c, t.TempDir()); err == nil {
		t.Error("falsche Signatur angenommen")
	}
	fpr := ""
	for _, l := range strings.Split(string(sh(t, "gpg", "--homedir", home, "--with-colons", "--list-keys")), "\n") {
		if f := strings.Split(l, ":"); f[0] == "fpr" && fpr == "" {
			fpr = f[9]
		}
	}
	write(t, root+"/usr/share/pacman/keyrings/test-revoked", fpr+"\n")
	if _, err := OpenPacman(c, root, "x86_64", nil); err == nil {
		t.Error("zurückgezogener Schlüssel angenommen")
	}
}

// TestCompareRPM vergleicht mit dem Urteil von rpm selbst.
func TestCompareRPM(t *testing.T) {
	need(t, "rpm")
	v := []string{"1", "1.0", "1.0.1", "1.10", "1.9", "2.0", "01.0", "1.0a", "1.0b", "1.a", "1.0~rc1", "1.0^git1", "1.0^", "1.0~", "1.0~rc1^x", "10a", "a10", "1..0", "1_0", "6.12.4", "6.12.10"}
	for _, a := range v {
		var q strings.Builder
		for _, b := range v {
			fmt.Fprintf(&q, "io.write(rpm.vercmp('%s','%s')..' ')", a, b)
		}
		got := strings.Fields(string(sh(t, "rpm", "--eval", "%{lua:"+strings.ReplaceAll(q.String(), "io.write", "print")+"}")))
		if len(got) != len(v) {
			t.Skipf("rpm kann vercmp nicht: %q", got)
		}
		for i, b := range v {
			if w := fmt.Sprint(cmpRPMPart(a, b)); w != got[i] {
				t.Errorf("%q gegen %q: %s, rpm sagt %s", a, b, w, got[i])
			}
		}
	}
}

// TestRPMSourcePlaces: Fedora ab 45 liefert die Quellen unter /usr/share; eine Datei in /etc geht vor.
func TestRPMSourcePlaces(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/etc/os-release", "ID=fedora\nVERSION_ID=45\n")
	write(t, root+"/usr/share/dnf5/repos.d/fedora.repo", "[fedora]\nbaseurl=http://a/$releasever/\n[fedora-source]\nbaseurl=http://q/\nenabled=0\n")
	write(t, root+"/usr/share/dnf5/repos.d/updates.repo", "[updates]\nbaseurl=http://b/\n[updates-test]\nbaseurl=http://t/\nenabled=0\n")
	list := func() string {
		s := ""
		for _, x := range RPMSources(root, "x86_64") {
			s += x.ID + "=" + strings.Join(x.Base, ",") + " "
		}
		return s
	}
	if g := list(); g != "fedora=http://a/45/ updates=http://b/ " {
		t.Error(g)
	}
	write(t, root+"/etc/yum.repos.d/fedora.repo", "[fedora]\nbaseurl=http://eigen/\n")
	write(t, root+"/etc/dnf/repos.override.d/50-ich.repo", "[updates*]\nenabled=1\n[updates]\nbaseurl=http://neu/\n")
	if g := list(); g != "fedora=http://eigen/ updates=http://neu/ updates-test=http://t/ " {
		t.Error(g)
	}
}
