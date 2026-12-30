package pkgrepo

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pgp"
	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// RPMSource ist eine Paketquelle von dnf, yum oder zypper.
type RPMSource struct {
	ID       string
	Base     []string // Adressen, die erste passende gilt
	Metalink string
	Mirrors  string // Liste mit Adressen
	Keys     []string
}

// RPM sind die Paketlisten eines Systems mit rpm.
type RPM struct {
	Arch     string
	Packages map[string][]*Package
	Problems []error
}

// ini liest Abschnitte mit „Schlüssel = Wert“; eingerückte Zeilen setzen den Wert fort.
func ini(s string, fn func(section string, kv map[string]string)) {
	name, last := "", ""
	kv := map[string]string{}
	flush := func() {
		if name != "" {
			fn(name, kv)
		}
		kv, last = map[string]string{}, ""
	}
	for _, raw := range strings.Split(s, "\n") {
		l := strings.TrimSpace(raw)
		switch {
		case l == "" || l[0] == '#' || l[0] == ';':
		case l[0] == '[' && l[len(l)-1] == ']':
			flush()
			name = l[1 : len(l)-1]
		case (raw[0] == ' ' || raw[0] == '\t') && last != "":
			kv[last] += " " + l
		default:
			k, v, ok := strings.Cut(l, "=")
			if last = strings.ToLower(strings.TrimSpace(k)); ok {
				kv[last] = strings.TrimSpace(v)
			}
		}
	}
	flush()
}

// RPMSources liest die eingeschalteten Quellen.
func RPMSources(root, arch string) []RPMSource {
	rel := OSRelease(root)
	vars := map[string]string{"basearch": arch, "arch": arch, "releasever": rel["VERSION_ID"]}
	if maj, min, ok := strings.Cut(rel["VERSION_ID"], "."); ok {
		vars["releasever_major"], vars["releasever_minor"] = maj, min
		if id := " " + rel["ID"] + " " + rel["ID_LIKE"] + " "; strings.Contains(id, " rhel ") || strings.Contains(id, " centos ") { // nur die Hauptversion
			vars["releasever"] = maj
		}
	}
	for _, dir := range []string{"/etc/yum/vars", "/etc/dnf/vars", "/etc/zypp/vars.d"} {
		for _, f := range globRooted(root, dir, "") {
			if b, err := readRooted(root, f); err == nil && isText(b) {
				vars[path.Base(f)] = strings.TrimSpace(string(b))
			}
		}
	}
	changed := map[string]map[string]string{}
	eachINI(root, []string{"/etc/dnf/repos.override.d", "/usr/share/dnf5/repos.override.d"}, func(id string, kv map[string]string) {
		if changed[id] == nil {
			changed[id] = map[string]string{}
		}
		for k, v := range kv {
			changed[id][k] = v
		}
	})
	pats := make([]string, 0, len(changed))
	for pat := range changed {
		pats = append(pats, pat)
	}
	sort.Strings(pats)
	var out []RPMSource
	seen := map[string]bool{}
	eachINI(root, []string{"/etc/yum.repos.d", "/etc/distro.repos.d", "/usr/share/dnf5/repos.d", "/etc/zypp/repos.d"}, func(id string, kv map[string]string) {
		for _, pat := range pats {
			if ok, _ := path.Match(pat, id); ok {
				for k, v := range changed[pat] {
					kv[k] = v
				}
			}
		}
		if v := strings.ToLower(kv["enabled"]); v == "0" || v == "false" || v == "no" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, RPMSource{ID: id, Base: strings.Fields(expand(kv["baseurl"], vars)), Metalink: expand(kv["metalink"], vars),
			Mirrors: expand(kv["mirrorlist"], vars), Keys: strings.FieldsFunc(expand(kv["gpgkey"], vars), func(r rune) bool { return r == ' ' || r == ',' })})
	})
	return out
}

// eachINI liest die .repo-Dateien aller Ordner. Gibt es einen Dateinamen mehrmals, gilt der frühere Ordner: So überstimmt
// der Besitzer mit einer Datei in /etc die Vorgabe der Distribution (seit Fedora 45 unter /usr/share).
func eachINI(root string, dirs []string, fn func(id string, kv map[string]string)) {
	names := map[string]bool{}
	for _, dir := range dirs {
		for _, f := range globRooted(root, dir, ".repo") {
			if names[path.Base(f)] {
				continue
			}
			names[path.Base(f)] = true
			if b, err := readRooted(root, f); err == nil && isText(b) {
				ini(string(b), fn)
			}
		}
	}
}

// expand setzt $name und ${name} ein. Lange Namen zuerst, sonst träfe $releasever auch $releasever_major.
func expand(s string, vars map[string]string) string {
	names := make([]string, 0, len(vars))
	for n := range vars {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, n := range names {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "${"+n+"}", vars[n]), "$"+n, vars[n])
	}
	return s
}

// rpmKeys: Schlüssel liegen als Datei im System. Aus dem Internet holt fpt keine, sonst prüfte die Quelle sich selbst.
func rpmKeys(root string) pgp.Keyring {
	var ring pgp.Keyring
	for _, dir := range []string{"/etc/pki/rpm-gpg", "/usr/share/distribution-gpg-keys/fedora", "/usr/lib/rpm/gnupg/keys", "/usr/share/pki/rpm-gpg"} {
		for _, f := range globRooted(root, dir, "") {
			if b, err := readRooted(root, f); err == nil {
				if k, err := pgp.ReadKeyring(b); err == nil {
					ring = append(ring, k...)
				}
			}
		}
	}
	return ring
}

// OpenRPM lädt die Listen aller Quellen. Die Listen selbst sind meist nicht signiert; dafür prüft Fetch die Signatur
// jedes einzelnen Pakets.
func OpenRPM(c *distro.Client, root, arch string, want func(name string) bool) (*RPM, error) {
	ring := rpmKeys(root)
	if len(ring) == 0 {
		return nil, errors.New("kein Schlüssel zum Prüfen vorhanden")
	}
	src := RPMSources(root, arch)
	if len(src) == 0 {
		return nil, errors.New("keine passende Paketquelle")
	}
	var urls []string
	for _, s := range src {
		urls = append(urls, s.Metalink, s.Mirrors)
		for _, b := range s.Base { // ein Ordner allein beantwortet nicht jeder Server
			urls = append(urls, strings.TrimSuffix(b, "/")+"/repodata/repomd.xml")
		}
	}
	if err := online(c, urls); err != nil {
		return nil, err
	}
	r := &RPM{Arch: arch, Packages: map[string][]*Package{}}
	good := 0
	for _, s := range src {
		if err := r.load(c, ring, s, want); err != nil {
			if errors.Is(err, distro.ErrStopped) {
				return nil, err
			}
			r.Problems = append(r.Problems, fmt.Errorf("%s: %w", s.ID, err))
			continue
		}
		good++
	}
	if good == 0 {
		return nil, r.Problems[0]
	}
	return r, nil
}

func (r *RPM) load(c *distro.Client, ring pgp.Keyring, s RPMSource, want func(string) bool) error {
	bases, sums, err := s.mirrors(c)
	if err != nil && len(bases) == 0 {
		return err
	}
	last := errors.New("keine passende Paketquelle")
	for i, b := range bases {
		if i == 5 {
			break
		}
		if !strings.HasPrefix(b, "http://") && !strings.HasPrefix(b, "https://") {
			last = errors.New("diese Art von Quelle kann fpt nicht laden")
			continue
		}
		if last = r.loadFrom(c, ring, strings.TrimSuffix(b, "/"), sums, want); last == nil || errors.Is(last, distro.ErrStopped) {
			return last
		}
	}
	return last
}

// mirrors liefert die Adressen einer Quelle; sums sind die erlaubten Prüfsummen der Übersicht (nur bei Metalink).
func (s *RPMSource) mirrors(c *distro.Client) (bases []string, sums map[string]bool, err error) {
	bases = s.Base
	if s.Metalink != "" {
		var b []byte
		if b, err = c.Get(s.Metalink); err == nil {
			var l []string
			if l, sums = parseMetalink(b); len(l) > 0 {
				return append(l, bases...), sums, nil
			}
			err = errors.New("die Paketliste ist unlesbar")
		}
	}
	if s.Mirrors != "" {
		var b []byte
		if b, err = c.Get(s.Mirrors); err == nil {
			if l, sums := parseMetalink(b); len(l) > 0 {
				return append(l, bases...), sums, nil
			}
			for _, l := range strings.Fields(string(b)) {
				if strings.HasPrefix(l, "http") {
					bases = append(bases, l)
				}
			}
		}
	}
	return bases, nil, err
}

func parseMetalink(b []byte) (bases []string, sums map[string]bool) {
	d := xml.NewDecoder(bytes.NewReader(b))
	sums = map[string]bool{}
	for {
		t, err := d.Token()
		if err != nil {
			return bases, sums
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "url" && e.Name.Local != "hash" {
			continue
		}
		var v string
		if d.DecodeElement(&v, &e) != nil {
			continue
		}
		v = strings.TrimSpace(v)
		if e.Name.Local == "hash" {
			if attr(e, "type") == "sha256" {
				sums[strings.ToLower(v)] = true
			}
		} else if u := strings.TrimSuffix(v, "/repodata/repomd.xml"); u != v && strings.HasPrefix(u, "http") {
			bases = append(bases, u)
		}
	}
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

type xmlSum struct {
	Type  string `xml:"type,attr"`
	Value string `xml:",chardata"`
}

// hex liefert die Prüfsumme als SHA-256 oder SHA-512; beide leer: unbekannte Art.
func (x xmlSum) hex() (s256, s512 string) {
	v := strings.ToLower(strings.TrimSpace(x.Value))
	if b, err := hex.DecodeString(v); err == nil {
		switch {
		case x.Type == "sha256" && len(b) == 32:
			return v, ""
		case x.Type == "sha512" && len(b) == 64:
			return "", v
		}
	}
	return "", ""
}

type xmlHref struct {
	Href string `xml:"href,attr"`
}

func (r *RPM) loadFrom(c *distro.Client, ring pgp.Keyring, base string, sums map[string]bool, want func(string) bool) error {
	b, err := c.Get(base + "/repodata/repomd.xml")
	if err != nil {
		return err
	}
	if h := sha256.Sum256(b); len(sums) > 0 && !sums[hex.EncodeToString(h[:])] {
		return errors.New("die Prüfsumme der Paketliste stimmt nicht")
	}
	var md struct {
		Data []struct {
			Type     string  `xml:"type,attr"`
			Checksum xmlSum  `xml:"checksum"`
			Location xmlHref `xml:"location"`
		} `xml:"data"`
	}
	if err := xml.Unmarshal(b, &md); err != nil {
		return errors.New("die Paketliste ist unlesbar")
	}
	for _, d := range md.Data {
		if d.Type != "primary" {
			continue
		}
		s256, s512 := d.Checksum.hex()
		if s256+s512 == "" || strings.Contains(d.Location.Href, "..") {
			return errors.New("die Paketliste nennt keine Prüfsumme")
		}
		tmp, err := os.CreateTemp("", "fpt-liste-")
		if err != nil {
			return err
		}
		tmp.Close()
		defer os.Remove(tmp.Name())
		if err := c.Fetch(distro.Release{URL: base + "/" + d.Location.Href, File: path.Base(d.Location.Href), SHA256: s256, SHA512: s512}, tmp.Name()); err != nil {
			return err
		}
		return r.primary(tmp.Name(), base, ring, want)
	}
	return ErrNotFound
}

// primary liest die Paketliste, ohne sie ganz auszupacken.
func (r *RPM) primary(file, base string, ring pgp.Keyring, want func(string) bool) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [4]byte
	_, _ = io.ReadFull(f, magic[:])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	in := io.Reader(f)
	switch {
	case magic[0] == 0x1f && magic[1] == 0x8b:
		if in, err = gzip.NewReader(f); err != nil {
			return err
		}
	case magic == [4]byte{0x28, 0xb5, 0x2f, 0xfd}:
		z := zstd.NewReader(f)
		defer z.Close()
		in = z
	case magic == [4]byte{0xfd, '7', 'z', 'X'}:
		z := xz.NewReader(f)
		defer z.Close()
		in = z
	}
	return r.parse(in, base, ring, want)
}

type xmlPackage struct {
	Name    string `xml:"name"`
	Arch    string `xml:"arch"`
	Version struct {
		Epoch string `xml:"epoch,attr"`
		Ver   string `xml:"ver,attr"`
		Rel   string `xml:"rel,attr"`
	} `xml:"version"`
	Checksum xmlSum `xml:"checksum"`
	Size     struct {
		Package int64 `xml:"package,attr"`
	} `xml:"size"`
	Location xmlHref `xml:"location"`
}

// sameHost setzt den Ort eines Pakets ein. Manche Quellen legen die Pakete neben die Liste („../..“), auf einen anderen
// Server darf sie aber nicht zeigen.
func sameHost(base, href string) string {
	b, err := url.Parse(base + "/")
	if err != nil {
		return ""
	}
	u, err := b.Parse(href)
	if err != nil || u.Host != b.Host || u.Scheme != b.Scheme {
		return ""
	}
	return u.String()
}

func (r *RPM) parse(in io.Reader, base string, ring pgp.Keyring, want func(string) bool) error {
	d := xml.NewDecoder(in)
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("die Paketliste ist unlesbar")
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "package" {
			continue
		}
		var x xmlPackage
		if err := d.DecodeElement(&x, &e); err != nil {
			return errors.New("die Paketliste ist unlesbar")
		}
		if x.Arch != r.Arch && x.Arch != "noarch" || want != nil && !want(x.Name) {
			continue
		}
		s256, s512 := x.Checksum.hex()
		if s256+s512 == "" {
			continue
		}
		loc := sameHost(base, x.Location.Href)
		if loc == "" {
			continue
		}
		p := &Package{Name: x.Name, Arch: x.Arch, Version: x.Version.Ver + "-" + x.Version.Rel, URL: loc,
			SHA256: s256, SHA512: s512, Size: x.Size.Package}
		if x.Version.Epoch != "" && x.Version.Epoch != "0" {
			p.Version = x.Version.Epoch + ":" + p.Version
		}
		p.check = func(file string) error { return verifyRPM(ring, file) }
		r.Packages[p.Name] = append(r.Packages[p.Name], p)
	}
}

// verifyRPM prüft die Signatur im Paket gegen die Schlüssel des Systems.
func verifyRPM(ring pgp.Keyring, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	s, err := pkgfile.ReadRPMSignature(f)
	if err != nil {
		return err
	}
	data := io.Reader(bytes.NewReader(s.Header))
	if s.Whole { // ReadRPMSignature steht jetzt am Anfang der Nutzdaten
		data = io.MultiReader(data, f)
	}
	if _, err := ring.Verify(data, s.Sig); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	return nil
}

// Find liefert das Paket in genau dieser Version, sonst die neueste.
func (r *RPM) Find(name, version string) (*Package, error) {
	return find(r.Packages[name], name, version, CompareRPM)
}

func find(l []*Package, name, version string, cmp func(a, b string) int) (*Package, error) {
	var best *Package
	for _, p := range l {
		if p.Version == version {
			return p, nil
		}
		if best == nil || cmp(p.Version, best.Version) > 0 {
			best = p
		}
	}
	if best == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return best, nil
}

// CompareRPM vergleicht EPOCHE:VERSION-AUSGABE so wie rpm und pacman.
func CompareRPM(a, b string) int {
	split := func(s string) [3]string {
		e, r, ok := strings.Cut(s, ":")
		if !ok {
			e, r = "0", s
		}
		if i := strings.LastIndexByte(r, '-'); i >= 0 {
			return [3]string{e, r[:i], r[i+1:]}
		}
		return [3]string{e, r, ""}
	}
	x, y := split(a), split(b)
	for i := range x {
		if i == 2 && (x[2] == "" || y[2] == "") {
			return 0
		}
		if c := cmpRPMPart(x[i], y[i]); c != 0 {
			return c
		}
	}
	return 0
}

func cmpRPMPart(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	alpha := func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	skip := func(s string) string {
		for s != "" && !digit(s[0]) && !alpha(s[0]) && s[0] != '~' && s[0] != '^' {
			s = s[1:]
		}
		return s
	}
	for {
		a, b = skip(a), skip(b)
		at, bt := strings.HasPrefix(a, "~"), strings.HasPrefix(b, "~")
		if at || bt {
			if at && bt {
				a, b = a[1:], b[1:]
				continue
			}
			if at {
				return -1
			}
			return 1
		}
		ac, bc := strings.HasPrefix(a, "^"), strings.HasPrefix(b, "^")
		if ac || bc {
			switch {
			case ac && bc:
				a, b = a[1:], b[1:]
				continue
			case ac && b == "":
				return 1
			case bc && a == "":
				return -1
			case ac:
				return -1
			}
			return 1
		}
		if a == "" || b == "" {
			return strings.Compare(a, b)
		}
		kind := alpha
		if digit(a[0]) {
			kind = digit
		}
		i, j := 0, 0
		for i < len(a) && kind(a[i]) {
			i++
		}
		for j < len(b) && kind(b[j]) {
			j++
		}
		if j == 0 { // Zahl gegen Buchstabe: die Zahl ist neuer
			if digit(a[0]) {
				return 1
			}
			return -1
		}
		x, y := a[:i], b[:j]
		if digit(a[0]) {
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				if len(x) > len(y) {
					return 1
				}
				return -1
			}
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
		a, b = a[i:], b[j:]
	}
}
