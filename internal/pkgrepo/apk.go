package pkgrepo

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rsa"
	"crypto/sha1" // #nosec G505 -- so nennt und unterschreibt Alpine seine Pakete; den Inhalt deckt zusätzlich SHA-256
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
)

// APK sind die Paketlisten eines Alpine-Systems.
type APK struct {
	Arch     string
	Packages map[string][]*Package
	Problems []error
	provides map[string][]string
}

// APKSources liest /etc/apk/repositories. Fehlt etwas oder ist die Datei zerstört, kommen die offiziellen Quellen der
// Version dazu. Quellen mit Namen („@testing …“) benutzt fpt nicht.
func APKSources(root string) []string {
	var out []string
	if b, err := readRooted(root, "/etc/apk/repositories"); err == nil && isText(b) {
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimRight(strings.TrimSpace(l), "/")
			if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
				out = append(out, l)
			}
		}
	}
	for _, s := range DefaultAPK(root) {
		if !hasBranch(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func hasBranch(l []string, s string) bool {
	for _, x := range l {
		if strings.HasSuffix(x, s[strings.Index(s, "/alpine/")+len("/alpine"):]) {
			return true
		}
	}
	return false
}

// DefaultAPK nennt die offiziellen Quellen für die Version des Systems, leer bei unbekannter Version.
func DefaultAPK(root string) []string {
	rel := OSRelease(root)
	if rel["ID"] != "alpine" {
		return nil
	}
	branch := "edge"
	if v := strings.Split(rel["VERSION_ID"], "."); !strings.Contains(rel["VERSION_ID"], "_") { // 3.24_alpha… ist edge
		if len(v) < 2 {
			return nil
		}
		branch = "v" + v[0] + "." + v[1]
	}
	u := "https://dl-cdn.alpinelinux.org/alpine/" + branch
	return []string{u + "/main", u + "/community"}
}

// apkKeys sind die Schlüssel von Alpine selbst und die, denen das System vertraut, nach Dateiname. Alpine legt Kopien unter
// /usr/share ab.
func apkKeys(root, arch string) map[string]*rsa.PublicKey {
	out := map[string]*rsa.PublicKey{}
	dir := "keys/alpine/" + arch
	if l, err := builtin.ReadDir(dir); err == nil {
		for _, f := range l {
			if b, err := builtin.ReadFile(dir + "/" + f.Name()); err == nil {
				out[f.Name()] = rsaKey(b)
			}
		}
	}
	for _, dir := range []string{"/usr/share/apk/keys", "/usr/share/apk/keys/" + arch, "/etc/apk/keys"} {
		for _, f := range globRooted(root, dir, ".rsa.pub") {
			b, err := readRooted(root, f)
			if err != nil {
				continue
			}
			if k := rsaKey(b); k != nil {
				out[path.Base(f)] = k
			}
		}
	}
	return out
}

func rsaKey(b []byte) *rsa.PublicKey {
	p, _ := pem.Decode(b)
	if p == nil {
		return nil
	}
	k, err := x509.ParsePKIXPublicKey(p.Bytes)
	if err != nil {
		return nil
	}
	r, ok := k.(*rsa.PublicKey)
	if !ok || r.N.BitLen() < 2048 {
		return nil
	}
	return r
}

// gzParts liest eine Datei aus mehreren hintereinander gepackten Teilen, so wie Alpine sie schreibt, und bildet über die
// gepackten Bytes jedes Teils eine Prüfsumme.
type gzParts struct {
	in  *bufio.Reader
	sum hash.Hash
}

// ReadByte und Read geben dem Entpacker genau die Bytes eines Teils: Mit ReadByte liest er nie darüber hinaus.
func (g *gzParts) ReadByte() (byte, error) {
	b, err := g.in.ReadByte()
	if err == nil && g.sum != nil {
		_, _ = g.sum.Write([]byte{b})
	}
	return b, err
}

func (g *gzParts) Read(p []byte) (int, error) {
	n, err := g.in.Read(p)
	if g.sum != nil {
		_, _ = g.sum.Write(p[:n])
	}
	return n, err
}

// next entpackt den nächsten Teil (höchstens limit Bytes) und summiert ihn mit h.
func (g *gzParts) next(h hash.Hash, limit int64) ([]byte, error) {
	g.sum = h
	defer func() { g.sum = nil }()
	z, err := gzip.NewReader(g)
	if err != nil {
		return nil, err
	}
	z.Multistream(false)
	b, err := io.ReadAll(io.LimitReader(z, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("zu groß")
	}
	return b, err
}

// signature holt aus dem ersten Teil den Namen des Schlüssels und die Unterschrift.
func signature(part []byte) (key string, h crypto.Hash, sig []byte, err error) {
	t := tar.NewReader(bytes.NewReader(part))
	for {
		e, err := t.Next()
		if err != nil {
			return "", 0, nil, errors.New("die Signatur fehlt")
		}
		for _, k := range []struct {
			prefix string
			h      crypto.Hash
		}{{".SIGN.RSA256.", crypto.SHA256}, {".SIGN.RSA.", crypto.SHA1}} {
			if name, ok := strings.CutPrefix(e.Name, k.prefix); ok {
				sig, err := io.ReadAll(io.LimitReader(t, 1<<16))
				return name, k.h, sig, err
			}
		}
	}
}

// apkIndex prüft APKINDEX.tar.gz und gibt den Inhalt der Liste zurück.
func apkIndex(b []byte, keys map[string]*rsa.PublicKey) (string, error) {
	g := &gzParts{in: bufio.NewReader(bytes.NewReader(b))}
	first, err := g.next(nil, 1<<20)
	if err != nil {
		return "", errors.New("die Paketliste ist unlesbar")
	}
	name, h, sig, err := signature(first)
	if err != nil {
		return "", err
	}
	key := keys[name]
	if key == nil {
		return "", fmt.Errorf("mit einem unbekannten Schlüssel signiert (%s)", name)
	}
	rest, err := io.ReadAll(g.in)
	if err != nil {
		return "", err
	}
	s := h.New()
	_, _ = s.Write(rest)
	if err := rsa.VerifyPKCS1v15(key, h, s.Sum(nil), sig); err != nil {
		return "", errors.New("die Signatur der Paketliste stimmt nicht")
	}
	z, err := gzip.NewReader(bytes.NewReader(rest))
	if err != nil {
		return "", err
	}
	t := tar.NewReader(z)
	for {
		e, err := t.Next()
		if err != nil {
			return "", errors.New("die Paketliste ist unlesbar")
		}
		if e.Name == "APKINDEX" {
			l, err := io.ReadAll(io.LimitReader(t, 1<<28))
			return string(l), err
		}
	}
}

// checkAPK prüft ein Paket gegen die signierte Liste: Die nennt die Prüfsumme des Kopfteils (C:), und der die der Daten.
func checkAPK(file, sum string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	bad := fmt.Errorf("%s: die Prüfsumme stimmt nicht", path.Base(file))
	g := &gzParts{in: bufio.NewReaderSize(f, 1<<16)}
	if _, err := g.next(nil, 1<<20); err != nil { // die Signatur des Pakets selbst; die Liste ist strenger
		return bad
	}
	h := sha1.New() // #nosec G401 -- siehe oben
	ctl, err := g.next(h, 64<<20)
	if err != nil || "Q1"+base64.StdEncoding.EncodeToString(h.Sum(nil)) != sum {
		return bad
	}
	want := ""
	t := tar.NewReader(bytes.NewReader(ctl))
	for {
		e, err := t.Next()
		if err != nil {
			break
		}
		if e.Name != ".PKGINFO" {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(t, 1<<20))
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "datahash = "); ok {
				want = strings.TrimSpace(v)
			}
		}
	}
	d := sha256.New()
	if _, err := io.Copy(d, g.in); err != nil {
		return err
	}
	if want == "" || hex.EncodeToString(d.Sum(nil)) != want {
		return bad
	}
	return nil
}

// OpenAPK lädt und prüft die Listen aller Quellen des Systems unter root. arch in der Schreibweise von Alpine (x86_64, aarch64).
func OpenAPK(c *distro.Client, root, arch string, want func(name string) bool) (*APK, error) {
	a := &APK{Arch: arch, Packages: map[string][]*Package{}}
	keys := apkKeys(root, arch)
	if len(keys) == 0 {
		return nil, errors.New("kein Schlüssel zum Prüfen vorhanden")
	}
	src := APKSources(root)
	if len(src) == 0 {
		return nil, errors.New("keine Paketquellen gefunden und die Distribution ist unbekannt")
	}
	if err := online(c, src); err != nil {
		return nil, err
	}
	var last error
	good := 0
	for _, s := range src {
		base := s + "/" + arch
		b, err := c.Get(base + "/APKINDEX.tar.gz")
		if errors.Is(err, distro.ErrStopped) {
			return nil, err
		}
		list := ""
		if err == nil {
			list, err = apkIndex(b, keys)
		}
		if err != nil {
			last = fmt.Errorf("%s: %w", s, err)
			a.Problems = append(a.Problems, last)
			continue
		}
		a.parse(list, base, want)
		good++
	}
	if good == 0 {
		return nil, last
	}
	return a, nil
}

func (a *APK) parse(list, base string, want func(string) bool) {
	for _, block := range strings.Split(list, "\n\n") {
		m := map[byte]string{}
		for _, l := range strings.Split(block, "\n") {
			if len(l) > 2 && l[1] == ':' {
				m[l[0]] = l[2:]
			}
		}
		name, version, sum := m['P'], m['V'], m['C']
		if name == "" || version == "" || !strings.HasPrefix(sum, "Q1") || strings.Contains(name+version, "/") || want != nil && !want(name) {
			continue
		}
		p := &Package{Name: name, Version: version, Arch: m['A'], URL: base + "/" + name + "-" + version + ".apk",
			Depends: apkDeps(m['D']), Provides: apkDeps(m['p']), InstallIf: apkDeps(m['i']), check: func(file string) error { return checkAPK(file, sum) }}
		p.Size, _ = strconv.ParseInt(m['S'], 10, 64)
		p.Priority, _ = strconv.Atoi(m['k'])
		a.Packages[name] = append(a.Packages[name], p)
	}
}

// apkDeps: Namen ohne Versionsangabe; „!name“ ist ein Konflikt.
func apkDeps(s string) []string {
	var out []string
	for _, d := range strings.Fields(s) {
		if strings.HasPrefix(d, "!") {
			continue
		}
		if i := strings.IndexAny(d, "<>=~"); i > 0 {
			d = d[:i]
		}
		out = append(out, d)
	}
	return out
}

// Provider findet das Paket, das etwas wie „so:libc.musl-x86_64.so.1“ oder „cmd:sh“ mitbringt, nil: nicht eindeutig.
func (a *APK) Provider(what string) *Package {
	if a.provides == nil {
		a.provides = map[string][]string{}
		for n, l := range a.Packages {
			for _, x := range l[0].Provides {
				a.provides[x] = append(a.provides[x], n)
			}
		}
	}
	var best *Package
	tie := false
	for _, n := range a.provides[what] {
		p, err := a.Find(n, "")
		if err != nil {
			continue
		}
		if best == nil || p.Priority > best.Priority {
			best, tie = p, false
		} else if p.Priority == best.Priority {
			tie = true
		}
	}
	if tie {
		return nil
	}
	return best
}

// Find liefert das Paket in genau dieser Version, sonst die neueste.
func (a *APK) Find(name, version string) (*Package, error) {
	return find(a.Packages[name], name, version, CompareAPK)
}

// CompareAPK vergleicht Versionen von Alpine: Zahlen mit Punkten, ein Buchstabe, _alpha … _p und zuletzt -rAUSGABE.
func CompareAPK(a, b string) int {
	av, ar, _ := strings.Cut(a, "-r")
	bv, br, _ := strings.Cut(b, "-r")
	as, bs := strings.Split(av, "_"), strings.Split(bv, "_")
	if c := CompareRPM(as[0], bs[0]); c != 0 {
		return c
	}
	for i := 1; i < len(as) || i < len(bs); i++ {
		if c := apkSuffix(as, i) - apkSuffix(bs, i); c != 0 {
			return c
		}
		if i < len(as) && i < len(bs) {
			if c := CompareRPM(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	return CompareRPM(ar, br)
}

func apkSuffix(l []string, i int) int {
	if i >= len(l) {
		return 0
	}
	for n, s := range []string{"alpha", "beta", "pre", "rc"} {
		if strings.HasPrefix(l[i], s) {
			return n - 4
		}
	}
	return 1 // cvs, svn, git, hg, p: neuer als ohne
}
