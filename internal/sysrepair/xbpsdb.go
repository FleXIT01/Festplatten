package sysrepair

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/plist"
)

const (
	xbpsDir = "/var/db/xbps"
	xbpsDB  = xbpsDir + "/pkgdb-0.38.plist"
)

// XBPSPkg ist ein installiertes Paket von Void Linux.
type XBPSPkg struct {
	Installed
	Links []pathLink // Auswahl unter mehreren Programmen, z. B. /usr/bin/sh -> dash; steht in keiner Dateiliste
	sum   string     // Prüfsumme der Dateiliste
}

type pathLink struct{ path, target string }

// ReadXBPS liest die Paketdatenbank. Das Ende der Datei fehlt, sobald etwas abgeschnitten ist; dann gilt sie als verloren.
func ReadXBPS(root string) ([]*XBPSPkg, error) {
	b, err := readFile(root, xbpsDB)
	if err != nil {
		return nil, err
	}
	bad := errors.New("die Paketdatenbank ist zerstört")
	if !isText(b) || !bytes.HasSuffix(bytes.TrimSpace(b), []byte("</plist>")) {
		return nil, bad
	}
	db, err := plist.Parse(bytes.NewReader(b))
	if err != nil {
		return nil, bad
	}
	chosen := db.Dict("_XBPS_ALTERNATIVES_")
	var out []*XBPSPkg
	for name := range db {
		d := db.Dict(name)
		if name == "_XBPS_ALTERNATIVES_" || d == nil {
			continue
		}
		n, v := pkgrepo.XBPSVersion(d.Str("pkgver"))
		if n != name || v == "" {
			return nil, bad
		}
		p := &XBPSPkg{Installed: Installed{Name: n, Version: v, Arch: d.Str("architecture"), Depends: d.Strings("run_depends"), Conffiles: map[string]bool{}}, sum: d.Str("metafile-sha256")}
		for _, f := range d.Strings("conf_files") {
			p.Conffiles[strings.TrimPrefix(f, "/")] = true
		}
		alt := d.Dict("alternatives")
		for g := range alt {
			if who := chosen.Strings(g); len(who) > 0 && who[0] == n {
				p.Links = append(p.Links, altLinks(alt.Strings(g))...)
			}
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, bad
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// altLinks: „sh:/usr/bin/dash“ heißt /usr/bin/sh -> dash.
func altLinks(l []string) []pathLink {
	var out []pathLink
	for _, s := range l {
		link, target, ok := strings.Cut(s, ":")
		if !ok || !strings.HasPrefix(target, "/") {
			continue
		}
		if !strings.HasPrefix(link, "/") {
			link = path.Dir(target) + "/" + link
		}
		out = append(out, pathLink{path.Clean(link), path.Clean(target)})
	}
	return out
}

// VerifyXBPS vergleicht die Dateien mit den Listen der Pakete. Einstellungen und was sich im Betrieb ändern darf, zählen
// nur, wenn darin bloß noch Datenmüll steht.
func VerifyXBPS(root string, pkgs []*XBPSPkg) []Damage {
	var out []Damage
	for _, p := range pkgs {
		d := Damage{Pkg: &p.Installed}
		if p.sum == "" { // Sammelpakete bringen selbst nichts mit
			continue
		}
		b, err := readFile(root, xbpsDir+"/."+p.Name+"-files.plist")
		var l plist.Dict
		if err == nil {
			l, err = plist.Parse(bytes.NewReader(b))
		}
		if s := sha256.Sum256(b); err != nil || p.sum != hex.EncodeToString(s[:]) {
			d.Unknown = true
			out = append(out, d)
			continue
		}
		for _, f := range l.Dicts("files") {
			if name := strings.TrimPrefix(f.Str("file"), "/"); !xbpsFileOK(root, name, f) {
				d.Files = append(d.Files, name)
			}
		}
		for _, f := range l.Dicts("conf_files") {
			if name := strings.TrimPrefix(f.Str("file"), "/"); isJunk(root, name) && !sumOK(root, name, f.Str("sha256")) {
				d.Files = append(d.Files, name)
			}
		}
		for _, f := range l.Dicts("links") {
			if name := strings.TrimPrefix(f.Str("file"), "/"); !linkOK(root, name, f.Str("target")) {
				d.Files = append(d.Files, name)
			}
		}
		if len(d.Files) > 0 {
			out = append(out, d)
		}
	}
	return out
}

func xbpsFileOK(root, name string, f plist.Dict) bool {
	if changing, _ := f["mutable"].(bool); changing || isDepmod(name) {
		return true
	}
	if strings.HasPrefix(name, "etc/") {
		if b, err := readFile(root, "/"+name); err == nil && isText(b) && len(b) > 0 {
			return true
		}
	}
	return sumOK(root, name, f.Str("sha256"))
}

func sumOK(root, name, want string) bool {
	full, err := lastLink(root, name)
	if err != nil {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	sum, err := hashFile(full, sha256.New())
	return err == nil && sum == want
}

// linkOK: In der Liste steht mal das Ziel selbst, mal das Ende einer ganzen Kette. Gut ist eine Verknüpfung, die dem
// entspricht oder irgendwohin führt. Unter /etc darf der Besitzer sie löschen, und wo ein Ordner oder eine Datei steht,
// war das Absicht.
func linkOK(root, name, target string) bool {
	full, err := lastLink(root, name)
	if err != nil {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil {
		return strings.HasPrefix(name, "etc/") && os.IsNotExist(err)
	}
	if st.Mode()&os.ModeSymlink == 0 || strings.HasPrefix(name, "etc/") {
		return true
	}
	l, err := os.Readlink(full)
	if err != nil {
		return false
	}
	if l == target || path.Join("/", path.Dir(name), l) == path.Clean(target) {
		return true
	}
	if full, err = pkgrepo.Rooted(root, "/"+name); err == nil {
		_, err = os.Stat(full)
	}
	return err == nil
}

// traceXBPS: Ohne Datenbank verraten noch die Dateilisten und die geladenen Pakete, was installiert war.
func traceXBPS(root string) []*Installed {
	seen := map[string]bool{}
	var out []*Installed
	add := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, &Installed{Name: n})
		}
	}
	for _, f := range glob(root, xbpsDir, ".*-files.plist") {
		add(strings.TrimSuffix(strings.TrimPrefix(path.Base(f), "."), "-files.plist"))
	}
	if len(out) > 0 {
		return out
	}
	for _, f := range glob(root, "/var/cache/xbps", "*.xbps") {
		n := strings.TrimSuffix(path.Base(f), ".xbps")
		n, _ = pkgrepo.XBPSVersion(strings.TrimSuffix(n, filepath.Ext(n)))
		add(n)
	}
	return out
}
