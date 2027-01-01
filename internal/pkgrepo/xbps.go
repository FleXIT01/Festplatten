package pkgrepo

import (
	"archive/tar"
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/plist"
)

// XBPS sind die Paketlisten eines Systems mit Void Linux. Die Listen selbst sind nicht signiert, dafür jedes Paket: Neben
// ihm liegt eine Datei „.sig2“ mit der Unterschrift über seine Prüfsumme.
type XBPS struct {
	Arch     string // wie bei Void: x86_64, x86_64-musl, aarch64 …
	Packages map[string][]*Package
	Problems []error
	virtual  map[string]string
	provides map[string][]string
}

// XBPSArch hängt „-musl“ an, wenn das System die kleine C-Bibliothek benutzt.
func XBPSArch(root, arch string) string {
	musl := false
	for _, f := range globRooted(root, "/usr/lib", ".so.1", ".so.2") {
		if strings.HasPrefix(path.Base(f), "ld-linux") {
			return arch
		}
		musl = musl || strings.HasPrefix(path.Base(f), "ld-musl-")
	}
	if musl {
		return arch + "-musl"
	}
	return arch
}

// xbpsConf liest die Einstellungen: Was unter /etc/xbps.d liegt, ersetzt die gleichnamige Vorlage.
func xbpsConf(root, key string) []string {
	files := map[string]string{}
	var names []string
	for _, dir := range []string{"/usr/share/xbps.d", "/etc/xbps.d"} {
		for _, f := range globRooted(root, dir, ".conf") {
			n := path.Base(f)
			if files[n] == "" {
				names = append(names, n)
			}
			files[n] = f
		}
	}
	var out []string
	for _, n := range names {
		b, err := readRooted(root, files[n])
		if err != nil || !isText(b) {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
			if ok && strings.TrimSpace(k) == key {
				out = append(out, strings.TrimSpace(v))
			}
		}
	}
	return out
}

// XBPSSources nennt die Quellen des Systems, zuletzt immer die offizielle.
func XBPSSources(root, arch string) []string {
	var out []string
	for _, v := range xbpsConf(root, "repository") {
		v = strings.TrimRight(v, "/")
		if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
			out = append(out, v)
		}
	}
	u := "https://repo-default.voidlinux.org/current"
	if strings.HasPrefix(arch, "aarch64") {
		u += "/aarch64"
	} else if strings.HasSuffix(arch, "-musl") {
		u += "/musl"
	}
	for _, o := range out {
		if strings.HasSuffix(o, u[strings.Index(u, "/current"):]) {
			return out
		}
	}
	return append(out, u)
}

// xbpsKeys: der Schlüssel von Void und alle, denen das System vertraut.
func xbpsKeys(root string) []*rsa.PublicKey {
	var out []*rsa.PublicKey
	if b, err := builtin.ReadFile("keys/void/void.pub"); err == nil {
		if k := rsaKey(b); k != nil {
			out = append(out, k)
		}
	}
	for _, f := range globRooted(root, "/var/db/xbps/keys", ".plist") {
		b, err := readRooted(root, f)
		if err != nil {
			continue
		}
		d, err := plist.Parse(bytes.NewReader(b))
		if err != nil {
			continue
		}
		p, _ := d["public-key"].([]byte)
		if k := rsaKey(p); k != nil {
			out = append(out, k)
		}
	}
	return out
}

func checkXBPS(file string, sig []byte, keys []*rsa.PublicKey) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	sum := h.Sum(nil)
	for _, k := range keys {
		if rsa.VerifyPKCS1v15(k, crypto.SHA256, sum, sig) == nil {
			return nil
		}
	}
	return fmt.Errorf("%s: die Signatur stimmt nicht", path.Base(file))
}

// OpenXBPS lädt die Listen aller Quellen des Systems unter root.
func OpenXBPS(c *distro.Client, root, arch string, want func(name string) bool) (*XBPS, error) {
	x := &XBPS{Arch: XBPSArch(root, arch), Packages: map[string][]*Package{}, virtual: map[string]string{}}
	for _, v := range xbpsConf(root, "virtualpkg") {
		if k, n, ok := strings.Cut(v, ":"); ok {
			if i := strings.LastIndex(k, "-"); i > 0 && strings.Contains(k[i:], "_") {
				k = k[:i]
			}
			x.virtual[k] = n
		}
	}
	keys := xbpsKeys(root)
	src := XBPSSources(root, x.Arch)
	if err := online(c, src); err != nil {
		return nil, err
	}
	var last error
	good := 0
	for _, s := range src {
		b, err := c.Get(s + "/" + x.Arch + "-repodata")
		if errors.Is(err, distro.ErrStopped) {
			return nil, err
		}
		if err == nil {
			err = x.parse(b, s, keys, want)
		}
		if err != nil {
			last = fmt.Errorf("%s: %w", s, err)
			x.Problems = append(x.Problems, last)
			continue
		}
		good++
	}
	if good == 0 {
		return nil, last
	}
	return x, nil
}

func (x *XBPS) parse(b []byte, base string, keys []*rsa.PublicKey, want func(string) bool) error {
	r, err := pkgfile.Decompress(bytes.NewReader(b))
	if err != nil {
		return errors.New("die Paketliste ist unlesbar")
	}
	defer r.Close()
	t := tar.NewReader(r)
	for {
		e, err := t.Next()
		if err != nil {
			return errors.New("die Paketliste ist unlesbar")
		}
		if e.Name == "index.plist" {
			break
		}
	}
	return plist.Each(io.LimitReader(t, 1<<29), func(name string, v any) {
		d, ok := v.(plist.Dict)
		n, version := XBPSVersion(d.Str("pkgver"))
		arch := d.Str("architecture")
		if !ok || n != name || version == "" || strings.Contains(name+version+arch, "/") || want != nil && !want(name) {
			return
		}
		url := base + "/" + name + "-" + version + "." + arch + ".xbps"
		p := &Package{Name: name, Version: version, Arch: arch, URL: url, SHA256: d.Str("filename-sha256"), Size: d.Int("filename-size"),
			Depends: xbpsNames(d.Strings("run_depends")), Provides: xbpsNames(d.Strings("provides"))}
		alt := d.Dict("alternatives")
		for g := range alt {
			p.Alternatives = append(p.Alternatives, alt.Strings(g)...)
		}
		sort.Strings(p.Alternatives)
		p.sig = func(c *distro.Client, file string) error {
			sig, err := c.Get(url + ".sig2")
			if err != nil {
				return err
			}
			return checkXBPS(file, sig, keys)
		}
		x.Packages[name] = append(x.Packages[name], p)
	})
}

// XBPSVersion trennt „runit-void-20250212_4“ in Name und Version.
func XBPSVersion(s string) (name, version string) {
	i := strings.LastIndex(s, "-")
	if i <= 0 || !strings.Contains(s[i:], "_") {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// xbpsNames: nur die Namen aus Angaben wie „glibc>=2.41_1“ oder „awk-0_1“.
func xbpsNames(l []string) []string {
	var out []string
	for _, s := range l {
		if i := strings.IndexAny(s, "<>="); i > 0 {
			s = s[:i]
		} else {
			s, _ = XBPSVersion(s)
		}
		out = append(out, s)
	}
	return out
}

// Provider findet das Paket zu einem Sammelnamen wie „awk“, nil: nicht eindeutig.
func (x *XBPS) Provider(what string) *Package {
	if x.provides == nil {
		x.provides = map[string][]string{}
		for n, l := range x.Packages {
			for _, s := range l[0].Provides {
				x.provides[s] = append(x.provides[s], n)
			}
		}
	}
	n := x.virtual[what]
	if l := x.provides[what]; n == "" && len(l) == 1 {
		n = l[0]
	}
	p, err := x.Find(n, "")
	if err != nil {
		return nil
	}
	return p
}

// Find liefert das Paket in genau dieser Version, sonst die neueste.
func (x *XBPS) Find(name, version string) (*Package, error) {
	return find(x.Packages[name], name, version, CompareXBPS)
}

// CompareXBPS vergleicht zwei Versionen, zuletzt die Ausgabe hinter dem Unterstrich.
func CompareXBPS(a, b string) int {
	av, ar, _ := strings.Cut(a, "_")
	bv, br, _ := strings.Cut(b, "_")
	if c := CompareRPM(av, bv); c != 0 {
		return c
	}
	return CompareRPM(ar, br)
}
