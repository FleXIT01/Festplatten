package pkgrepo

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pgp"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// PacmanSource ist eine Paketquelle von Arch Linux und Verwandten.
type PacmanSource struct {
	Name    string
	Servers []string
}

// Pacman sind die Paketlisten eines Systems mit pacman.
type Pacman struct {
	Arch     string
	Packages map[string][]*Package
	Problems []error
	client   *distro.Client
	ring     pgp.Keyring
	archive  bool // Arch selbst: Alte Fassungen liegen im Archiv
}

// PacmanSources liest pacman.conf samt eingebundenen Serverlisten.
func PacmanSources(root, arch string) []PacmanSource {
	b, err := readRooted(root, "/etc/pacman.conf")
	if err != nil || !isText(b) {
		if OSRelease(root)["ID"] != "arch" {
			return nil
		}
		b = []byte("[core]\nInclude = /etc/pacman.d/mirrorlist\n[extra]\nInclude = /etc/pacman.d/mirrorlist\n")
	}
	var out []PacmanSource
	server := func(v string) {
		s := &out[len(out)-1]
		v = strings.ReplaceAll(strings.ReplaceAll(v, "$repo", s.Name), "$arch", arch)
		if len(s.Servers) < 5 {
			s.Servers = append(s.Servers, strings.TrimSuffix(v, "/"))
		}
	}
	inRepo := false
	var lines func(text string, depth int)
	lines = func(text string, depth int) {
		for _, l := range strings.Split(text, "\n") {
			l, _, _ = strings.Cut(l, "#")
			if l = strings.TrimSpace(l); len(l) > 2 && l[0] == '[' && l[len(l)-1] == ']' {
				if inRepo = l != "[options]"; inRepo {
					out = append(out, PacmanSource{Name: l[1 : len(l)-1]})
				}
				continue
			}
			k, v, _ := strings.Cut(l, "=")
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if !inRepo || v == "" {
				continue
			}
			switch k {
			case "Server":
				server(v)
			case "Include":
				if b, err := readRooted(root, v); err == nil && depth < 4 && isText(b) {
					lines(string(b), depth+1)
				}
			}
		}
	}
	lines(string(b), 0)
	if OSRelease(root)["ID"] == "arch" {
		for i := range out {
			if s := &out[i]; len(s.Servers) == 0 && (s.Name == "core" || s.Name == "extra" || s.Name == "multilib") {
				s.Servers = []string{"https://geo.mirror.pkgbuild.com/" + s.Name + "/os/" + arch}
			}
		}
	}
	return out
}

// OpenPacman lädt die Listen aller Quellen. Vertraut wird den Schlüsseln, die das System mitbringt; geprüft wird jedes Paket.
func OpenPacman(c *distro.Client, root, arch string, want func(name string) bool) (*Pacman, error) {
	p := &Pacman{Arch: arch, Packages: map[string][]*Package{}, client: c, ring: pacmanKeys(root), archive: OSRelease(root)["ID"] == "arch"}
	if len(p.ring) == 0 {
		return nil, errors.New("kein Schlüssel zum Prüfen vorhanden")
	}
	src := PacmanSources(root, arch)
	var urls []string
	for _, s := range src {
		urls = append(urls, s.Servers...)
	}
	if err := online(c, urls); err != nil {
		return nil, err
	}
	last := errors.New("keine passende Paketquelle")
	good := 0
	for _, s := range src {
		if last = p.load(s, want); errors.Is(last, distro.ErrStopped) {
			return nil, last
		}
		if last != nil {
			p.Problems = append(p.Problems, fmt.Errorf("%s: %w", s.Name, last))
			continue
		}
		good++
	}
	if good == 0 {
		return nil, last
	}
	return p, nil
}

// pacmanKeys nimmt die Schlüsselsammlung der Distribution, ohne die zurückgezogenen.
func pacmanKeys(root string) pgp.Keyring {
	var ring pgp.Keyring
	revoked := map[string]bool{}
	for _, f := range globRooted(root, "/usr/share/pacman/keyrings", "-revoked") {
		b, _ := readRooted(root, f)
		for _, l := range strings.Fields(string(b)) {
			revoked[strings.ToUpper(l)] = true
		}
	}
	for _, f := range globRooted(root, "/usr/share/pacman/keyrings", ".gpg") {
		b, err := readRooted(root, f)
		if err != nil {
			continue
		}
		k, err := pgp.ReadKeyring(b)
		if err != nil {
			continue
		}
		for _, x := range k {
			if !revoked[strings.ToUpper(x.Primary)] {
				ring = append(ring, x)
			}
		}
	}
	return ring
}

func (p *Pacman) load(s PacmanSource, want func(string) bool) error {
	last := errors.New("keine passende Paketquelle")
	for _, base := range s.Servers {
		if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			last = errors.New("diese Art von Quelle kann fpt nicht laden")
			continue
		}
		b, err := p.client.Get(base + "/" + s.Name + ".db")
		if err == nil {
			err = p.parse(b, base, want)
		}
		if last = err; err == nil || errors.Is(err, distro.ErrStopped) {
			return err
		}
	}
	return last
}

func (p *Pacman) parse(b []byte, base string, want func(string) bool) error {
	in := io.Reader(bytes.NewReader(b))
	switch {
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		z, err := gzip.NewReader(in)
		if err != nil {
			return err
		}
		in = z
	case bytes.HasPrefix(b, []byte("\x28\xb5\x2f\xfd")):
		z := zstd.NewReader(in)
		defer z.Close()
		in = z
	case bytes.HasPrefix(b, []byte("\xfd7zXZ\x00")):
		z := xz.NewReader(in)
		defer z.Close()
		in = z
	}
	t := tar.NewReader(in)
	n := 0
	for {
		h, err := t.Next()
		if err == io.EOF {
			if n == 0 {
				return errors.New("die Paketliste ist unlesbar")
			}
			return nil
		}
		if err != nil {
			return errors.New("die Paketliste ist unlesbar")
		}
		if !strings.HasSuffix(h.Name, "/desc") {
			continue
		}
		d, err := io.ReadAll(io.LimitReader(t, 1<<20))
		if err != nil {
			return err
		}
		n++
		m := map[string]string{}
		for _, block := range strings.Split(string(d), "\n\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(block), "\n")
			m[strings.Trim(k, "%")] = v
		}
		if name := m["NAME"]; name == "" || want != nil && !want(name) || m["FILENAME"] == "" || strings.Contains(m["FILENAME"], "/") {
			continue
		}
		sig, _ := base64.StdEncoding.DecodeString(m["PGPSIG"])
		x := p.pkg(m["NAME"], m["VERSION"], m["ARCH"], base+"/"+m["FILENAME"], sig)
		x.SHA256 = strings.ToLower(m["SHA256SUM"])
		x.Size, _ = strconv.ParseInt(m["CSIZE"], 10, 64)
		x.Depends, x.Provides = bareNames(m["DEPENDS"]), bareNames(m["PROVIDES"])
		p.Packages[x.Name] = append(p.Packages[x.Name], x)
	}
}

// bareNames: ein Name je Zeile, ohne die Angabe zur Version.
func bareNames(s string) []string {
	var out []string
	for _, l := range strings.Fields(s) {
		if i := strings.IndexAny(l, "<>="); i >= 0 {
			l = l[:i]
		}
		out = append(out, l)
	}
	return out
}

// pkg: Die Signatur steht in der Liste oder, bei neueren, als eigene Datei neben dem Paket.
func (p *Pacman) pkg(name, version, arch, url string, sig []byte) *Package {
	return &Package{Name: name, Version: version, Arch: arch, URL: url, check: func(file string) error {
		s := sig
		if len(s) == 0 {
			var err error
			if s, err = p.client.Get(url + ".sig"); err != nil {
				return err
			}
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := p.ring.Verify(f, s); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		return nil
	}}
}

var archiveName = regexp.MustCompile(`^[a-zA-Z0-9@._+:-]+$`)

// Find liefert das Paket in genau dieser Version, bei Arch auch aus dem Archiv, sonst die neueste.
func (p *Pacman) Find(name, version string) (*Package, error) {
	best, err := find(p.Packages[name], name, version, CompareRPM)
	if err == nil && best.Version == version || !p.archive || !archiveName.MatchString(name+version) || version == "" {
		return best, err
	}
	for _, arch := range []string{p.Arch, "any"} {
		u := "https://archive.archlinux.org/packages/" + name[:1] + "/" + name + "/" + name + "-" + version + "-" + arch + ".pkg.tar.zst"
		if sig, serr := p.client.Get(u + ".sig"); serr == nil {
			return p.pkg(name, version, arch, u, sig), nil
		}
	}
	return best, err
}
