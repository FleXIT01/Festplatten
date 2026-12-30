package pkgfile

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/pgp"
)

// tree legt einen Ordner mit allem an, was in Paketen vorkommt.
func tree(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, p := range []string{"usr/bin", "etc/test", "usr/lib/leer"} {
		if err := os.MkdirAll(filepath.Join(d, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w := func(p string, b []byte, m os.FileMode) {
		if err := os.WriteFile(filepath.Join(d, p), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(d, p), m); err != nil {
			t.Fatal(err)
		}
	}
	w("usr/bin/werkzeug", bytes.Repeat([]byte("\x7fELF programm "), 70000), 0o755|os.ModeSetuid)
	w("etc/test/test.conf", []byte("a=1\n"), 0o640)
	w("usr/lib/nichts", nil, 0o644)
	w("usr/lib/"+strings.Repeat("langer-name-", 15), []byte("ä"), 0o644)
	os.Symlink("../bin/werkzeug", filepath.Join(d, "usr/lib/verweis"))
	os.Link(filepath.Join(d, "usr/bin/werkzeug"), filepath.Join(d, "usr/bin/zweitname"))
	os.Link(filepath.Join(d, "usr/bin/werkzeug"), filepath.Join(d, "usr/bin/drittname"))
	return d
}

// listing beschreibt einen Ordner so, dass sich zwei vergleichen lassen; harte Verknüpfungen zählen über den Inhalt.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case i.IsDir():
		case i.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			out = append(out, rel+" -> "+l)
		default:
			b, _ := os.ReadFile(p)
			out = append(out, fmt.Sprintf("%s %v %x", rel, i.Mode(), sha256.Sum256(b)))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func fromPackage(t *testing.T, file string) (*Info, string, error) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	byPath := map[string]string{}
	info, err := Walk(f, func(e Entry, r io.Reader) error {
		switch e.Type {
		case File:
			h := sha256.New()
			if n, err := io.Copy(h, r); err != nil || n != e.Size {
				return fmt.Errorf("%s: %d von %d Bytes, %v", e.Path, n, e.Size, err)
			}
			m := os.FileMode(e.Mode & 0o777)
			if e.Mode&0o4000 != 0 {
				m |= os.ModeSetuid
			}
			byPath[e.Path] = fmt.Sprintf(" %v %x", m, h.Sum(nil))
		case Hardlink:
			if byPath[e.Link] == "" {
				return fmt.Errorf("%s verweist auf %s, das noch nicht da ist", e.Path, e.Link)
			}
			byPath[e.Path] = byPath[e.Link]
		case Symlink:
			byPath[e.Path] = " -> " + e.Link
		}
		return nil
	})
	var out []string
	for p, v := range byPath {
		out = append(out, p+v)
	}
	sort.Strings(out)
	return info, strings.Join(out, "\n"), err
}

func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, x := range tools {
		if _, err := exec.LookPath(x); err != nil {
			t.Skip(x + " fehlt")
		}
	}
}

func command(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// checkBroken: Abgeschnittene und veränderte Pakete müssen auffallen.
func checkBroken(t *testing.T, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 7, 100, len(b) / 2, len(b) - 40} {
		if _, err := Walk(bytes.NewReader(b[:n]), func(Entry, io.Reader) error { return nil }); err == nil {
			t.Errorf("nach %d von %d Bytes abgeschnitten: kein Fehler", n, len(b))
		}
	}
}

func TestDeb(t *testing.T) {
	need(t, "dpkg-deb")
	for _, z := range []string{"none", "gzip", "xz", "zstd"} {
		d := tree(t)
		want := listing(t, d)
		os.Mkdir(filepath.Join(d, "DEBIAN"), 0o755)
		os.WriteFile(filepath.Join(d, "DEBIAN/control"), []byte("Package: fpt-test\nVersion: 1:2.0-1\nArchitecture: amd64\nMaintainer: x <x@example.invalid>\nDescription: x\n"), 0o644)
		os.WriteFile(filepath.Join(d, "DEBIAN/conffiles"), []byte("/etc/test/test.conf\n"), 0o644)
		f := filepath.Join(t.TempDir(), "t.deb")
		if out, err := exec.Command("dpkg-deb", "--root-owner-group", "-Z"+z, "-b", d, f).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", z, err, out)
		}
		info, got, err := fromPackage(t, f)
		if err != nil || got != want {
			t.Fatalf("%s: %v\n%s\nerwartet\n%s", z, err, got, want)
		}
		if info.Name != "fpt-test" || info.Version != "1:2.0-1" || info.Arch != "amd64" || len(info.Conffiles) != 1 || info.Conffiles[0] != "etc/test/test.conf" {
			t.Errorf("%s: %+v", z, info)
		}
		checkBroken(t, f)
	}
}

func TestPacman(t *testing.T) {
	need(t, "bsdtar")
	for _, z := range []string{"--zstd", "--xz", "--gzip"} {
		d := tree(t)
		want := listing(t, d)
		os.WriteFile(filepath.Join(d, ".PKGINFO"), []byte("# x\npkgname = fpt-test\npkgver = 2.0-1\narch = x86_64\nbackup = etc/test/test.conf\n"), 0o644)
		os.WriteFile(filepath.Join(d, ".MTREE"), []byte("x"), 0o644)
		f := filepath.Join(t.TempDir(), "t.pkg.tar")
		order := []string{".MTREE", ".PKGINFO", "etc", "usr"}
		if z == "--xz" { // Manjaro stellt die Angaben auch hinter die ersten Dateien
			order = []string{"etc", ".MTREE", ".PKGINFO", "usr"}
		}
		command(t, "bsdtar", append([]string{"-C", d, z, "-cf", f}, order...)...)
		info, got, err := fromPackage(t, f)
		if err != nil || got != want {
			t.Fatalf("%s: %v\n%s\nerwartet\n%s", z, err, got, want)
		}
		if info.Name != "fpt-test" || info.Version != "2.0-1" || len(info.Conffiles) != 1 {
			t.Errorf("%s: %+v", z, info)
		}
		checkBroken(t, f)
	}
}

const spec = `Name: fpt-test
Epoch: 3
Version: 2.0
Release: 1
Summary: x
License: x
AutoReqProv: no
%%define _binary_payload %s
%%define __os_install_post %%{nil}
%%define debug_package %%{nil}
%%description
x
%%install
cp -a %s/. %%{buildroot}/
%%files
%%defattr(-,root,root)
%%config(noreplace) %%attr(0640,root,daemon) /etc/test/test.conf
%%attr(4755,root,root) %%caps(cap_net_raw=ep) /usr/bin/werkzeug
/usr/bin/zweitname
/usr/bin/drittname
/usr/lib/*
`

// checkInstalled: In der Paketdatenbank steht derselbe Kopf. Größen und Prüfsummen müssen zu den Dateien passen.
func checkInstalled(t *testing.T, file string) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, hd, err := openRPM(f)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadInstalledRPM(hd.raw[8:])
	if err != nil {
		t.Fatal(err)
	}
	size := map[string]int64{}
	f.Seek(0, io.SeekStart)
	if _, err := Walk(f, func(e Entry, _ io.Reader) error {
		if e.Type == File {
			size[e.Path] = e.Size
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, x := range p.Files {
		if n, ok := size[x.Path]; ok {
			if seen++; x.Size != n || len(x.Digest) != 64 {
				t.Errorf("%s: %+v statt %d Bytes", file, x, n)
			}
		}
	}
	if seen != len(size) || seen == 0 {
		t.Errorf("%d von %d Dateien", seen, len(size))
	}
}

func buildRPM(t *testing.T, payload string) (file, want string) {
	t.Helper()
	need(t, "rpmbuild")
	payload, format, six := strings.Cut(payload, " ") // „ 6“: Paketformat 6, das kann erst rpm 6; ältere bauen wie immer
	if !six {
		format = "4"
	}
	d, top := tree(t), t.TempDir()
	want = listing(t, d)
	s := filepath.Join(top, "t.spec")
	os.WriteFile(s, []byte(fmt.Sprintf(spec, payload, d)), 0o644)
	command(t, "rpmbuild", "-bb", "--define", "_rpmformat "+format, "--define", "_topdir "+top, "--target", "x86_64", s)
	l, _ := filepath.Glob(filepath.Join(top, "RPMS/*/*.rpm"))
	if len(l) != 1 {
		t.Fatalf("rpm: %v", l)
	}
	return l[0], want
}

func TestRPM(t *testing.T) {
	for _, z := range []string{"w9.gzdio", "w9.bzdio", "w6.xzdio", "w6.lzdio", "w5.zstdio", "w5.zstdio 6", "w9.gzdio 6"} {
		f, want := buildRPM(t, z)
		checkInstalled(t, f)
		info, got, err := fromPackage(t, f)
		if err != nil || got != want {
			t.Fatalf("%s: %v\n%s\nerwartet\n%s", z, err, got, want)
		}
		if info.Name != "fpt-test" || info.Version != "3:2.0-1" || info.Arch != "x86_64" || len(info.Conffiles) != 1 || info.Conffiles[0] != "etc/test/test.conf" {
			t.Errorf("%s: %+v", z, info)
		}
		checkBroken(t, f)
		b, _ := os.ReadFile(f)
		b[len(b)-20] ^= 1
		if _, err := Walk(bytes.NewReader(b), func(Entry, io.Reader) error { return nil }); err == nil {
			t.Errorf("%s: verändertes Byte nicht bemerkt", z)
		}
		r, _ := os.Open(f)
		Walk(r, func(e Entry, _ io.Reader) error {
			if e.Path == "etc/test/test.conf" && (e.Group != "daemon" || e.User != "root" || e.Mode != 0o640) {
				t.Errorf("%s: %+v", z, e)
			}
			if e.Path == "usr/bin/werkzeug" && e.Type == File && !strings.Contains(e.Caps, "cap_net_raw") {
				t.Errorf("%s: Dateirechte des Kernels fehlen: %+v", z, e)
			}
			return nil
		})
		r.Close()
	}
}

// TestRPMSignature signiert ein Paket mit den echten Werkzeugen.
func TestRPMSignature(t *testing.T) {
	need(t, "rpmsign", "gpg")
	for _, z := range []string{"w5.zstdio", "w5.zstdio 6"} {
		testRPMSignature(t, z)
	}
}

func testRPMSignature(t *testing.T, z string) {
	f, _ := buildRPM(t, z)
	home, err := os.MkdirTemp("", "rpmsig")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	defer exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
	command(t, "gpg", "--homedir", home, "--batch", "--passphrase", "", "--quick-gen-key", "Test", "rsa3072", "sign", "never")
	command(t, "rpmsign", "--define", "_gpg_name Test", "--define", "_gpg_path "+home, "--addsign", f)
	key, err := exec.Command("gpg", "--homedir", home, "--export").Output()
	if err != nil {
		t.Fatal(err)
	}
	ring, err := pgp.ReadKeyring(key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	s, err := ReadRPMSignature(bytes.NewReader(b))
	if err != nil || s.Whole {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := ring.Verify(bytes.NewReader(s.Header), s.Sig); err != nil {
		t.Fatalf("echte Signatur abgelehnt: %v", err)
	}
	s.Header[len(s.Header)-1] ^= 1
	if _, err := ring.Verify(bytes.NewReader(s.Header), s.Sig); err == nil {
		t.Fatal("veränderter Kopf angenommen")
	}
}

func TestCleanPath(t *testing.T) {
	for _, p := range []string{"../x", "a/../../x", "/a/..", "a\x00b"} {
		if c, err := cleanPath(p); err == nil {
			t.Errorf("%q angenommen als %q", p, c)
		}
	}
	for in, want := range map[string]string{"./usr/bin": "usr/bin", "/etc/x/": "etc/x", "./": "", "a//b..c": "a/b..c"} {
		if c, err := cleanPath(in); err != nil || c != want {
			t.Errorf("%q: %q %v", in, c, err)
		}
	}
}

func FuzzWalk(f *testing.F) {
	f.Add([]byte(arMagic + "debian-binary   0           0     0     100644  4         `\n2.0\n"))
	f.Add(append(append([]byte{}, rpmLead...), make([]byte, 92+16)...))
	f.Add([]byte("0707010000000100008\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		total := int64(0)
		count := func(e Entry, r io.Reader) error {
			if strings.HasPrefix(e.Path, "/") || strings.HasPrefix(e.Path, "../") || e.Path == ".." || e.Path == "" {
				t.Fatalf("Pfad %q", e.Path)
			}
			n, err := io.Copy(io.Discard, io.LimitReader(r, 1<<20))
			if total += n; total > 1<<22 {
				return io.ErrShortBuffer
			}
			return err
		}
		Walk(bytes.NewReader(b), count)
		walkCPIO(bytes.NewReader(b), nil, nil, count)
		ReadRPMSignature(bytes.NewReader(b))
		if h, err := readRPMHeader(bytes.NewReader(b)); err == nil {
			h.info()
			h.stripped()
		}
	})
}
