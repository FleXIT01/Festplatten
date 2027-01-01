package pkgrepo

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pgp"
	"github.com/flexit01/festplatten/internal/xz"
)

// AptSource ist eine Quelle aus sources.list oder einer .sources-Datei.
type AptSource struct {
	URI, Suite string
	Components []string // leer: Suite ist ein Pfad (endet mit „/“)
	Archs      []string // leer: alle
	SignedBy   string   // Datei, Fingerabdruck oder ganzer Schlüssel
}

// Apt sind die Paketlisten eines Debian- oder Ubuntu-Systems.
type Apt struct {
	Arch     string
	Want     func(name string) bool // welche Pakete behalten werden, nil: alle
	Full     func(name string) bool // von welchen der ganze Eintrag behalten wird, nil: von keinem
	Packages map[string][]*Package  // nach Name
	Problems []error                // Quellen, die sich nicht laden oder nicht prüfen ließen
}

// AptSources liest die eingetragenen Quellen. Fehlen sie oder sind sie unlesbar, gelten die üblichen der Distribution.
func AptSources(root string) ([]AptSource, error) {
	out := append(ownSources(root), missingSources(root)...)
	if len(out) == 0 {
		return nil, errors.New("keine Paketquellen gefunden und die Distribution ist unbekannt")
	}
	return out, nil
}

// ownSources sind die lesbaren Quellen, die im System selbst eingetragen sind.
func ownSources(root string) (out []AptSource) {
	for _, f := range aptFiles(root) {
		b, err := readRooted(root, f)
		if err != nil || !isText(b) {
			continue
		}
		if strings.HasSuffix(f, ".sources") {
			out = append(out, parseDeb822(string(b))...)
		} else {
			out = append(out, parseList(string(b))...)
		}
	}
	return out
}

// missingSources sind die Quellen der Distribution selbst, die im System nicht eingetragen sind. Die Reparatur braucht sie
// trotzdem. Was schon da ist, darf nicht doppelt hinein: Mit anderem Schlüssel dabei bricht apt ganz ab.
func missingSources(root string) (out []AptSource) {
	own := ownSources(root)
	for _, d := range officialSources(root) {
		found := false
		for _, s := range own {
			found = found || s.Suite == d.Suite && isPiHost(s.URI) == isPiHost(d.URI)
		}
		if !found {
			out = append(out, d)
		}
	}
	return out
}

func aptFiles(root string) []string {
	return append([]string{"/etc/apt/sources.list"}, globRooted(root, "/etc/apt/sources.list.d", ".list", ".sources")...)
}

func isText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// ubuntuPorts ist der Server von Ubuntu für alles außer Intel und AMD.
const ubuntuPorts = "http://ports.ubuntu.com/ubuntu-ports"

// BrokenAptFiles nennt Quellenlisten, die mit Müll überschrieben sind; daran scheitert apt ganz. list ist ein Ersatz mit
// den offiziellen Quellen, die sonst fehlen; leer bei unbekannter Distribution.
func BrokenAptFiles(root, arch string) (files []string, list string) {
	for _, f := range aptFiles(root) {
		if b, err := readRooted(root, f); err == nil && !isText(b) {
			files = append(files, f)
		}
	}
	list, _ = MissingAptList(root, arch)
	return files, list
}

// MissingAptList nennt die offiziellen Quellen, die im System nicht eingetragen sind, im Format von sources.list.
func MissingAptList(root, arch string) (list string, suites []string) {
	for _, s := range missingSources(root) {
		opt := ""
		if s.SignedBy != "" {
			opt = "[signed-by=" + s.SignedBy + "] "
		}
		if arch != "amd64" && arch != "i386" {
			s.URI = strings.Replace(s.URI, "http://archive.ubuntu.com/ubuntu", ubuntuPorts, 1)
		}
		list += "deb " + opt + s.URI + " " + s.Suite + " " + strings.Join(s.Components, " ") + "\n"
		suites = append(suites, s.Suite)
	}
	return list, suites
}

func parseList(s string) []AptSource {
	var out []AptSource
	for _, l := range strings.Split(s, "\n") {
		l, _, _ = strings.Cut(l, "#")
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "deb ") && !strings.HasPrefix(l, "deb\t") && !strings.HasPrefix(l, "deb[") {
			continue
		}
		l = strings.TrimSpace(l[3:])
		var a AptSource
		if strings.HasPrefix(l, "[") {
			opt, rest, ok := strings.Cut(l[1:], "]")
			if !ok {
				continue
			}
			l = rest
			for _, o := range strings.Fields(opt) {
				k, v, _ := strings.Cut(o, "=")
				switch k {
				case "arch":
					a.Archs = strings.Split(v, ",")
				case "signed-by":
					a.SignedBy = v
				}
			}
		}
		f := strings.Fields(l)
		if len(f) < 2 || len(f) < 3 && !strings.HasSuffix(f[1], "/") {
			continue
		}
		a.URI, a.Suite, a.Components = f[0], f[1], f[2:]
		out = append(out, a)
	}
	return out
}

// stanzas zerlegt das Format mit „Feld: Wert“ und Leerzeilen dazwischen.
func stanzas(s string, fn func(map[string]string)) {
	cur, last := map[string]string{}, ""
	flush := func() {
		if len(cur) > 0 {
			fn(cur)
		}
		cur, last = map[string]string{}, ""
	}
	for len(s) > 0 {
		var l string
		l, s, _ = strings.Cut(s, "\n")
		l = strings.TrimRight(l, "\r \t")
		switch {
		case l == "":
			flush()
		case l[0] == '#':
		case l[0] == ' ' || l[0] == '\t':
			if last != "" {
				if l = strings.TrimSpace(l); l == "." {
					l = ""
				}
				cur[last] += "\n" + l
			}
		default:
			if k, v, ok := strings.Cut(l, ":"); ok {
				last = k
				cur[k] = strings.TrimSpace(v)
			}
		}
	}
	flush()
}

func parseDeb822(s string) []AptSource {
	var out []AptSource
	stanzas(s, func(m map[string]string) {
		if en := strings.ToLower(m["Enabled"]); en == "no" || en == "false" || en == "0" {
			return
		}
		if !strings.Contains(" "+m["Types"]+" ", " deb ") {
			return
		}
		for _, u := range strings.Fields(m["URIs"]) {
			for _, su := range strings.Fields(m["Suites"]) {
				out = append(out, AptSource{URI: u, Suite: su, Components: strings.Fields(m["Components"]),
					Archs: strings.Fields(m["Architectures"]), SignedBy: strings.TrimSpace(m["Signed-By"])})
			}
		}
	})
	return out
}

// officialSources sind die Quellen, ohne die sich das System unter root nicht reparieren lässt.
func officialSources(root string) []AptSource {
	osr := OSRelease(root)
	out := defaultSources(osr)
	for i, s := range out {
		if name := map[string]string{"ubuntu.com": "ubuntu", "debian.org": "debian"}[lastTwo(hostOf(s.URI))]; name != "" {
			if l := globRooted(root, "/usr/share/keyrings", name+"-archive-keyring.pgp", name+"-archive-keyring.gpg"); len(l) > 0 {
				out[i].SignedBy = l[0]
			}
		}
	}
	if _, err := readRooted(root, "/etc/rpi-issue"); err == nil && osr["ID"] == "debian" && len(out) > 0 { // Raspberry Pi OS: Debian und dazu Kernel und Firmware
		pi := AptSource{URI: "http://archive.raspberrypi.com/debian", Suite: osr["VERSION_CODENAME"], Components: []string{"main"}}
		if l := globRooted(root, "/usr/share/keyrings", "raspberrypi-archive-keyring.pgp", "raspberrypi-archive-keyring.gpg"); len(l) > 0 {
			pi.SignedBy = l[0]
		}
		out = append(out, pi)
	}
	return out
}

func lastTwo(host string) string {
	p := strings.Split(host, ".")
	if len(p) > 2 {
		p = p[len(p)-2:]
	}
	return strings.Join(p, ".")
}

func isPiHost(uri string) bool {
	h := hostOf(uri)
	return h == "archive.raspberrypi.com" || h == "archive.raspberrypi.org"
}

func hostOf(uri string) string {
	_, h, _ := strings.Cut(uri, "://")
	h, _, _ = strings.Cut(h, "/")
	return h
}

// defaultSources sind die offiziellen Quellen, auch für Abkömmlinge, die auf Ubuntu oder Debian aufbauen.
func defaultSources(osr map[string]string) []AptSource {
	code := osr["VERSION_CODENAME"]
	if osr["ID"] == "linuxmint" && code != "" { // eigene Pakete, dazu die von Ubuntu oder (LMDE) Debian
		base := map[string]string{"UBUNTU_CODENAME": osr["UBUNTU_CODENAME"]}
		if c := osr["DEBIAN_CODENAME"]; c != "" {
			base = map[string]string{"ID": "debian", "VERSION_CODENAME": c}
		}
		return append([]AptSource{{URI: "http://packages.linuxmint.com", Suite: code, Components: []string{"main", "upstream", "import", "backport"}}}, defaultSources(base)...)
	}
	mk := func(uri string, comps []string, suites ...string) (out []AptSource) {
		for _, s := range suites {
			out = append(out, AptSource{URI: uri, Suite: s, Components: comps})
		}
		return
	}
	switch u := osr["UBUNTU_CODENAME"]; {
	case osr["ID"] == "ubuntu" || u != "":
		if u != "" {
			code = u
		}
		if code != "" {
			return mk("http://archive.ubuntu.com/ubuntu", []string{"main", "restricted", "universe"}, code, code+"-updates", code+"-security")
		}
	case osr["ID"] == "debian" && code != "":
		out := mk("http://deb.debian.org/debian", []string{"main"}, code, code+"-updates")
		switch code {
		case "jessie", "stretch", "buster":
			return append(out, mk("http://security.debian.org/debian-security", []string{"main"}, code+"/updates")...)
		}
		return append(out, mk("http://security.debian.org/debian-security", []string{"main"}, code+"-security")...)
	}
	return nil
}

// fallbacks: Wohin offizielle Quellen umziehen, wenn eine Version zu alt ist, und der eigene Server für ARM.
func (a *Apt) fallbacks(uri string) []string {
	out := []string{strings.TrimSuffix(uri, "/")}
	host := func(old, repl string) {
		if strings.Contains(uri, old) {
			out = append(out, repl)
		}
	}
	if a.Arch != "amd64" && a.Arch != "i386" {
		host("archive.ubuntu.com/", ubuntuPorts)
	}
	host("ubuntu.com/ubuntu", "http://old-releases.ubuntu.com/ubuntu")
	host("debian.org/debian-security", "http://archive.debian.org/debian-security")
	if strings.HasSuffix(out[0], "debian.org/debian") {
		out = append(out, "http://archive.debian.org/debian")
	}
	return out
}

// aptKeys: Welchen Schlüsseln diese Quelle vertraut. Ist einer angegeben, zählt nur er, wie bei apt selbst. Offizielle
// Quellen dürfen immer auch mit den in fpt eingebauten Schlüsseln der Distribution geprüft werden.
func aptKeys(root string, s AptSource, official bool) pgp.Keyring {
	var ring pgp.Keyring
	add := func(b []byte) {
		if k, err := pgp.ReadKeyring(b); err == nil {
			ring = append(ring, k...)
		}
	}
	switch {
	case strings.Contains(s.SignedBy, "BEGIN PGP"):
		add([]byte(s.SignedBy))
	case strings.HasPrefix(s.SignedBy, "/"):
		if b, err := readRooted(root, s.SignedBy); err == nil {
			add(b)
		}
	default:
		for _, f := range append([]string{"/etc/apt/trusted.gpg"}, globRooted(root, "/etc/apt/trusted.gpg.d", ".gpg", ".asc")...) {
			if b, err := readRooted(root, f); err == nil {
				add(b)
			}
		}
	}
	if isPiHost(s.URI) {
		ring = append(ring, builtinKeys("raspberrypi")...)
	}
	if official {
		ring = append(append(ring, builtinKeys("debian")...), builtinKeys("ubuntu")...)
	}
	return ring
}

func isOfficial(uri string) bool {
	h := hostOf(uri)
	return h == "ubuntu.com" || h == "debian.org" || strings.HasSuffix(h, ".ubuntu.com") || strings.HasSuffix(h, ".debian.org")
}

// OpenApt lädt und prüft die Listen aller Quellen des Systems unter root. Einzelne kaputte Quellen stehen in Problems;
// ein Fehler kommt nur, wenn gar keine brauchbar war.
func OpenApt(c *distro.Client, root, arch string, want, full func(name string) bool) (*Apt, error) {
	src, err := AptSources(root)
	if err != nil {
		return nil, err
	}
	a := &Apt{Arch: arch, Want: want, Full: full, Packages: map[string][]*Package{}}
	var urls []string
	for _, s := range src {
		urls = append(urls, s.URI)
	}
	if err := online(c, urls); err != nil {
		return nil, err
	}
	good := 0
	for _, s := range src {
		if len(s.Archs) > 0 && !contains(s.Archs, arch) {
			continue
		}
		if err := a.load(c, root, s); err != nil {
			a.Problems = append(a.Problems, fmt.Errorf("%s %s: %w", s.URI, s.Suite, err))
			continue
		}
		good++
	}
	if good == 0 {
		if len(a.Problems) > 0 {
			return nil, a.Problems[0]
		}
		return nil, errors.New("keine passende Paketquelle")
	}
	return a, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (a *Apt) load(c *distro.Client, root string, s AptSource) error {
	if !strings.HasPrefix(s.URI, "http://") && !strings.HasPrefix(s.URI, "https://") {
		return errors.New("diese Art von Quelle kann fpt nicht laden")
	}
	ring := aptKeys(root, s, isOfficial(s.URI))
	if len(ring) == 0 {
		return errors.New("kein Schlüssel zum Prüfen vorhanden")
	}
	var first error
	for _, uri := range a.fallbacks(s.URI) {
		err := a.loadFrom(c, ring, s, uri)
		if err == nil {
			return nil
		}
		if errors.Is(err, distro.ErrStopped) {
			return err
		}
		if first == nil {
			first = err
		}
	}
	return first
}

func (a *Apt) loadFrom(c *distro.Client, ring pgp.Keyring, s AptSource, uri string) error {
	base := uri + "/dists/" + s.Suite
	comps := s.Components
	if len(comps) == 0 {
		base, comps = uri+"/"+strings.Trim(s.Suite, "/"), []string{""}
	}
	rel, err := release(c, ring, base)
	if err != nil {
		return err
	}
	sums := map[string]string{}
	stanzas(string(rel), func(m map[string]string) {
		for _, l := range strings.Split(m["SHA256"], "\n") {
			if f := strings.Fields(l); len(f) == 3 && len(f[0]) == 64 {
				sums[f[2]] = strings.ToLower(f[0])
			}
		}
	})
	found := false
	for _, comp := range comps {
		dir := ""
		if comp != "" {
			dir = comp + "/binary-" + a.Arch + "/"
		}
		r, err := index(c, base, dir, sums)
		if errors.Is(err, ErrNotFound) {
			continue // diesen Bereich gibt es für die Architektur nicht
		}
		if err != nil {
			return err
		}
		found = true
		err = a.add(r, uri)
		r.Close()
		if err != nil {
			return err
		}
	}
	if !found {
		return ErrNotFound
	}
	return nil
}

// release lädt die signierte Übersicht: InRelease oder, bei alten Quellen, Release und Release.gpg.
func release(c *distro.Client, ring pgp.Keyring, base string) ([]byte, error) {
	b, err := c.Get(base + "/InRelease")
	if err == nil {
		text, _, err := ring.VerifyClear(b)
		return text, err
	}
	if errors.Is(err, distro.ErrStopped) {
		return nil, err
	}
	b, err = c.Get(base + "/Release")
	if err != nil {
		return nil, err
	}
	sig, err := c.Get(base + "/Release.gpg")
	if err != nil {
		return nil, err
	}
	_, err = ring.Verify(bytes.NewReader(b), sig)
	return b, err
}

// index lädt eine Paketliste und prüft sie gegen die Übersicht, bevor sie ausgepackt wird. by-hash geht vor: Es passt auch
// dann, wenn die Quelle gerade aktualisiert wird.
func index(c *distro.Client, base, dir string, sums map[string]string) (io.ReadCloser, error) {
	for _, ext := range []string{".xz", ".gz", ""} {
		want := sums[dir+"Packages"+ext]
		if want == "" {
			continue
		}
		var last error
		for _, u := range []string{dir + "by-hash/SHA256/" + want, dir + "Packages" + ext} {
			b, err := c.Get(base + "/" + u)
			if err != nil {
				last = err
				continue
			}
			if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != want {
				last = fmt.Errorf("%s: die Prüfsumme der Paketliste stimmt nicht", u)
				continue
			}
			switch ext {
			case ".xz":
				return xz.NewReader(bytes.NewReader(b)), nil
			case ".gz":
				return gzip.NewReader(bytes.NewReader(b))
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		}
		return nil, last
	}
	return nil, ErrNotFound
}

// add liest eine Paketliste Eintrag für Eintrag. Ausgepackt hat sie oft über 100 MB, das soll nie ganz im Speicher stehen.
func (a *Apt) add(r io.Reader, uri string) error {
	br := bufio.NewReaderSize(r, 1<<18)
	var entry []byte
	for {
		l, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull || len(entry) > 16<<20 {
			return errors.New("die Paketliste ist unlesbar")
		}
		entry = append(entry, l...)
		if len(bytes.TrimSpace(l)) == 0 || err == io.EOF {
			a.addEntry(entry, uri)
			entry = entry[:0]
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (a *Apt) addEntry(entry []byte, uri string) {
	if a.Want != nil {
		n := bytes.TrimPrefix(entry, []byte("Package: "))
		if i := bytes.IndexByte(n, '\n'); len(n) == len(entry) || i < 0 || !a.Want(string(bytes.TrimSpace(n[:i]))) {
			return
		}
	}
	stanzas(string(entry), func(m map[string]string) {
		p := &Package{Name: m["Package"], Version: m["Version"], Arch: m["Architecture"], SHA256: strings.ToLower(m["SHA256"])}
		file := m["Filename"]
		if p.Name == "" || file == "" || strings.Contains(file, "..") || p.Arch != a.Arch && p.Arch != "all" {
			return
		}
		p.URL = uri + "/" + strings.TrimPrefix(file, "./")
		p.Size, _ = strconv.ParseInt(m["Size"], 10, 64)
		p.Depends = append(depNames(m["Pre-Depends"]), depNames(m["Depends"])...)
		p.Provides = depNames(m["Provides"])
		if a.Full != nil && a.Full(p.Name) {
			p.Control = string(entry)
		}
		a.Packages[p.Name] = append(a.Packages[p.Name], p)
	})
}

func depNames(s string) []string {
	var out []string
	for _, d := range strings.Split(s, ",") {
		d, _, _ = strings.Cut(d, "|")
		d, _, _ = strings.Cut(d, "(")
		d, _, _ = strings.Cut(strings.TrimSpace(d), ":")
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// Find liefert genau diese Version; ist version leer oder nicht mehr zu haben, die neueste.
func (a *Apt) Find(name, version string) (*Package, error) {
	return find(a.Packages[name], name, version, CompareDeb)
}

// CompareDeb vergleicht zwei Versionen nach den Regeln von Debian (-1, 0, 1).
func CompareDeb(a, b string) int {
	split := func(v string) (epoch int, up, rev string) {
		if e, r, ok := strings.Cut(v, ":"); ok {
			epoch, _ = strconv.Atoi(e)
			v = r
		}
		if i := strings.LastIndexByte(v, '-'); i >= 0 {
			return epoch, v[:i], v[i+1:]
		}
		return epoch, v, ""
	}
	ea, ua, ra := split(a)
	eb, ub, rb := split(b)
	if ea != eb {
		if ea < eb {
			return -1
		}
		return 1
	}
	if c := cmpDebPart(ua, ub); c != 0 {
		return c
	}
	return cmpDebPart(ra, rb)
}

func cmpDebPart(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	order := func(s string) int { // „~“ kommt vor dem Ende, Buchstaben vor allem anderen
		switch {
		case s == "" || digit(s[0]):
			return 0
		case s[0] == '~':
			return -1
		case s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z':
			return int(s[0])
		}
		return int(s[0]) + 256
	}
	for a != "" || b != "" {
		for a != "" && !digit(a[0]) || b != "" && !digit(b[0]) {
			if x, y := order(a), order(b); x != y {
				if x < y {
					return -1
				}
				return 1
			}
			a, b = a[1:], b[1:]
		}
		num := func(s string) (string, string) {
			i := 0
			for i < len(s) && digit(s[i]) {
				i++
			}
			return strings.TrimLeft(s[:i], "0"), s[i:]
		}
		var x, y string
		x, a = num(a)
		y, b = num(b)
		if len(x) != len(y) {
			if len(x) < len(y) {
				return -1
			}
			return 1
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// ErrOffline: Kein Server der Paketquellen antwortet.
var ErrOffline = errors.New("keine Verbindung zu den Paketquellen – das Internet fehlt")

// online prüft vorab, ob überhaupt ein Server antwortet. Sonst liefe jede Quelle einzeln in alle Wartezeiten.
func online(c *distro.Client, src []string) error {
	var last error
	for try := 0; try < 2; try++ { // ein einzelner Aussetzer heißt noch nicht „kein Internet“
		seen := map[string]bool{}
		for _, s := range src {
			if u, err := url.Parse(s); err == nil && u.Host != "" && !seen[u.Host] && len(seen) < 3 {
				seen[u.Host] = true
				if last = c.Reachable(s); last == nil {
					return nil
				}
			}
		}
	}
	if last == nil {
		return nil
	}
	return fmt.Errorf("%w (%v)", ErrOffline, last)
}
