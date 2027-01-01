package pkgrepo

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" // #nosec G505 -- so arbeitet Alpine
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/distro"
)

// part packt Dateien wie Alpine: ein Teil ohne das Ende eines tar-Archivs, damit der nächste direkt anschließt.
func part(t *testing.T, end bool, files ...string) []byte {
	t.Helper()
	var raw bytes.Buffer
	w := tar.NewWriter(&raw)
	for i := 0; i < len(files); i += 2 {
		if err := w.WriteHeader(&tar.Header{Name: files[i], Mode: 0o644, Size: int64(len(files[i+1]))}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(files[i+1]))
	}
	if end {
		_ = w.Close()
	} else {
		_ = w.Flush()
	}
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	_, _ = z.Write(raw.Bytes())
	_ = z.Close()
	return out.Bytes()
}

func TestAPK(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(b []byte) []byte {
		h := sha1.Sum(b) // #nosec G401
		s, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, h[:])
		if err != nil {
			t.Fatal(err)
		}
		return append(part(t, false, ".SIGN.RSA.test.rsa.pub", string(s)), b...)
	}
	data := part(t, true, "bin/busybox", "Programm")
	ctl := part(t, false, ".PKGINFO", fmt.Sprintf("pkgname = busybox\npkgver = 1.37.0-r12\narch = x86_64\ndatahash = %x\n", sha256.Sum256(data)))
	c := sha1.Sum(ctl) // #nosec G401
	pkg := sign(append(append([]byte{}, ctl...), data...))
	list := "C:Q1" + base64.StdEncoding.EncodeToString(c[:]) + "\nP:busybox\nV:1.37.0-r12\nA:x86_64\nS:" + fmt.Sprint(len(pkg)) +
		"\nD:so:libc.musl-x86_64.so.1 foo>=1.2 !bar\np:/bin/sh cmd:busybox=1.37.0-r12\n\nC:Q1xx\nP:../boese\nV:1\n\n"
	index := sign(part(t, true, "DESCRIPTION", "x", "APKINDEX", list))

	files := map[string][]byte{"/alpine/v3.23/main/x86_64/APKINDEX.tar.gz": index, "/alpine/v3.23/main/x86_64/busybox-1.37.0-r12.apk": pkg}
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
	write(t, root+"/etc/apk/keys/test.rsa.pub", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	write(t, root+"/etc/apk/repositories", "#"+srv.URL+"/aus\n@testing "+srv.URL+"/alpine/edge/testing\n"+srv.URL+"/alpine/v3.23/main/\n")
	open := func() (*APK, error) { return OpenAPK(distro.NewClient(), root, "x86_64", nil) }
	a, err := open()
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Find("busybox", "")
	if err != nil || p.Version != "1.37.0-r12" || strings.Join(p.Depends, " ") != "so:libc.musl-x86_64.so.1 foo" || len(a.Packages) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	f, err := p.Fetch(distro.NewClient(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Jede Änderung am Paket fällt auf, im Kopf wie in den Daten.
	for _, at := range []int{len(pkg) - 20, len(pkg) - len(data) - 20} {
		b := append([]byte{}, pkg...)
		b[at] ^= 1
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := checkAPK(f, "Q1"+base64.StdEncoding.EncodeToString(c[:])); err == nil {
			t.Errorf("Änderung bei %d nicht bemerkt", at)
		}
	}
	// Eine veränderte Liste und ein fremder Schlüssel werden abgelehnt.
	bad := append([]byte{}, index...)
	bad[len(bad)-20] ^= 1
	files["/alpine/v3.23/main/x86_64/APKINDEX.tar.gz"] = bad
	if _, err := open(); err == nil {
		t.Error("veränderte Liste angenommen")
	}
	files["/alpine/v3.23/main/x86_64/APKINDEX.tar.gz"] = index
	if err := os.Rename(root+"/etc/apk/keys/test.rsa.pub", root+"/etc/apk/keys/anderer.rsa.pub"); err != nil {
		t.Fatal(err)
	}
	if _, err := open(); err == nil {
		t.Error("unbekannter Schlüssel angenommen")
	}
}

func TestAPKSources(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/etc/os-release", "ID=alpine\nVERSION_ID=3.23.2\n")
	write(t, root+"/etc/apk/repositories", "http://spiegel.example/alpine/v3.23/main\n")
	if s := strings.Join(APKSources(root), " "); s != "http://spiegel.example/alpine/v3.23/main https://dl-cdn.alpinelinux.org/alpine/v3.23/community" {
		t.Error(s)
	}
	write(t, root+"/etc/apk/repositories", "\x00\xff")
	write(t, root+"/etc/os-release", "ID=alpine\nVERSION_ID=3.24.0_alpha20261127\n")
	if s := APKSources(root); len(s) != 2 || !strings.Contains(s[0], "/edge/main") {
		t.Error(s)
	}
}

func TestCompareAPK(t *testing.T) {
	l := []string{"1.2_alpha1-r0", "1.2_rc1-r5", "1.2_rc2-r0", "1.2-r0", "1.2-r1", "1.2-r10", "1.2_p1-r0", "1.2a-r0", "1.2.1-r0", "1.10-r0"}
	for i := range l {
		for j := range l {
			if c := CompareAPK(l[i], l[j]); (c < 0) != (i < j) || (c > 0) != (i > j) {
				t.Errorf("%s / %s: %d", l[i], l[j], c)
			}
		}
	}
}
