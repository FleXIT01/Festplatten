package pkgrepo

import (
	"archive/tar"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/distro"
)

func tarOf(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		if err := w.WriteHeader(&tar.Header{Name: files[i], Mode: 0o644, Size: int64(len(files[i+1]))}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(files[i+1]))
	}
	_ = w.Close()
	return b.Bytes()
}

func TestXBPS(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkg := tarOf(t, "./props.plist", "<plist><dict><key>pkgver</key><string>dash-0.5_1</string></dict></plist>", "./usr/bin/dash", "Programm")
	sum := sha256.Sum256(pkg)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	index := `<plist version="1.0"><dict><key>dash</key><dict><key>pkgver</key><string>dash-0.5_1</string><key>architecture</key><string>x86_64</string>
<key>filename-sha256</key><string>` + fmt.Sprintf("%x", sum) + `</string><key>filename-size</key><integer>` + fmt.Sprint(len(pkg)) + `</integer>
<key>run_depends</key><array><string>glibc&gt;=2.41_1</string><string>awk-0_1</string></array><key>provides</key><array><string>sh-0_1</string></array>
<key>alternatives</key><dict><key>sh</key><array><string>sh:/usr/bin/dash</string></array></dict></dict>
<key>boese</key><dict><key>pkgver</key><string>boese-../1_1</string></dict></dict></plist>`
	files := map[string][]byte{"/current/x86_64-repodata": tarOf(t, "index.plist", index), "/current/dash-0.5_1.x86_64.xbps": pkg, "/current/dash-0.5_1.x86_64.xbps.sig2": sig}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
	defer srv.Close()

	root := t.TempDir()
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	write(t, root+"/usr/share/xbps.d/00-repository-main.conf", "repository=https://gibt.es.nicht/current\n")
	write(t, root+"/etc/xbps.d/00-repository-main.conf", "# meine\nrepository="+srv.URL+"/current/\n")
	open := func() *Package {
		x, err := OpenXBPS(distro.NewClient(), root, "x86_64", nil)
		if err != nil {
			t.Fatal(err)
		}
		p := x.Provider("sh")
		if p == nil || len(x.Packages) != 1 || p.Name != "dash" || p.Version != "0.5_1" || strings.Join(p.Depends, " ") != "glibc awk" || strings.Join(p.Alternatives, " ") != "sh:/usr/bin/dash" {
			t.Fatalf("%+v", p)
		}
		return p
	}
	// Den Schlüssel kennt das System noch nicht: Das Paket wird abgelehnt.
	if _, err := open().Fetch(distro.NewClient(), t.TempDir()); err == nil {
		t.Error("unbekannter Schlüssel angenommen")
	}
	write(t, root+"/var/db/xbps/keys/aa.plist", "<plist><dict><key>public-key</key><data>"+base64.StdEncoding.EncodeToString(pub)+"</data></dict></plist>")
	if _, err := open().Fetch(distro.NewClient(), t.TempDir()); err != nil {
		t.Error(err)
	}
	// Liste und Paket passen zusammen, aber die Unterschrift ist von einem anderen Paket.
	other := sha256.Sum256([]byte("anderes"))
	files["/current/dash-0.5_1.x86_64.xbps.sig2"], _ = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, other[:])
	if _, err := open().Fetch(distro.NewClient(), t.TempDir()); err == nil {
		t.Error("falsche Signatur angenommen")
	}
}

func TestXBPSSources(t *testing.T) {
	root := t.TempDir()
	if s := XBPSSources(root, "aarch64-musl"); len(s) != 1 || s[0] != "https://repo-default.voidlinux.org/current/aarch64" {
		t.Error(s)
	}
	write(t, root+"/usr/lib/ld-musl-x86_64.so.1", "x")
	if a := XBPSArch(root, "x86_64"); a != "x86_64-musl" {
		t.Error(a)
	}
	write(t, root+"/etc/xbps.d/a.conf", "repository=/host/binpkgs\nrepository=https://spiegel.example/void/current/musl\n")
	if s := strings.Join(XBPSSources(root, "x86_64-musl"), " "); s != "https://spiegel.example/void/current/musl" {
		t.Error(s)
	}
	if len(xbpsKeys(root)) != 1 || len(apkKeys(root, "x86_64")) != 3 || len(apkKeys(root, "aarch64")) != 2 {
		t.Error("eingebaute Schlüssel fehlen")
	}
}

func TestXBPSVersion(t *testing.T) {
	for s, w := range map[string]string{"runit-void-20250212_4": "runit-void 20250212_4", "xbps-triggers-0.130_1": "xbps-triggers 0.130_1", "base-files": "base-files ", "-1_1": "-1_1 "} {
		if n, v := XBPSVersion(s); n+" "+v != w {
			t.Errorf("%s: %q %q", s, n, v)
		}
	}
	l := []string{"6.1.9_2", "6.1.10_1", "6.1.10_2", "6.12.1_1"}
	for i := 1; i < len(l); i++ {
		if CompareXBPS(l[i-1], l[i]) >= 0 || CompareXBPS(l[i], l[i-1]) <= 0 {
			t.Errorf("%s und %s", l[i-1], l[i])
		}
	}
}
