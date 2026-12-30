package sysrepair

import (
	"crypto/sha256"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// PacmanPkg ist ein installiertes Paket von Arch Linux.
type PacmanPkg struct {
	Installed
	Files  []mtreeEntry
	NoSums bool // die Prüfliste fehlt oder ist zerstört
}

type mtreeEntry struct {
	path, typ, link, sha256 string
	size                    int64
}

// ReadPacman liest die Paketdatenbank: je Paket ein Ordner mit „desc“, „files“ und „mtree“.
func ReadPacman(root string) ([]*PacmanPkg, error) {
	dirs := glob(root, "/var/lib/pacman/local", "*")
	var out []*PacmanPkg
	broken := false
	for _, d := range dirs {
		if path.Base(d) == "ALPM_DB_VERSION" {
			continue
		}
		b, _ := readFile(root, d+"/desc")
		m := pacmanDesc(string(b))
		p := &PacmanPkg{}
		if len(m["NAME"]) == 1 && len(m["VERSION"]) == 1 && isText(b) {
			p.Name, p.Version = m["NAME"][0], m["VERSION"][0]
			if len(m["ARCH"]) == 1 {
				p.Arch = m["ARCH"][0]
			}
		} else { // der Ordner heißt NAME-VERSION-AUSGABE
			f := strings.Split(path.Base(d), "-")
			if len(f) < 3 {
				continue
			}
			n := len(f) - 2
			p.Name, p.Version, broken = strings.Join(f[:n], "-"), strings.Join(f[n:], "-"), true
		}
		b, _ = readFile(root, d+"/files")
		p.Conffiles = map[string]bool{}
		for _, l := range pacmanDesc(string(b))["BACKUP"] {
			n, _, _ := strings.Cut(l, "\t")
			p.Conffiles[n] = true
		}
		b, err := readFile(root, d+"/mtree")
		if err == nil {
			b, err = gunzip(b)
		}
		if err == nil {
			p.Files = parseMtree(string(b))
		}
		p.NoSums = err != nil || len(p.Files) == 0 && !strings.Contains(string(b), "./.PKGINFO") // Sammelpakete haben keine Dateien
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, errors.New("die Paketdatenbank fehlt")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if broken {
		return out, errRPMDB
	}
	return out, nil
}

// pacmanDesc: Blöcke aus „%NAME%“ und Zeilen bis zur nächsten Leerzeile.
func pacmanDesc(s string) map[string][]string {
	out := map[string][]string{}
	key := ""
	for _, l := range strings.Split(s, "\n") {
		switch {
		case l == "":
			key = ""
		case key == "" && len(l) > 2 && l[0] == '%' && l[len(l)-1] == '%':
			key = l[1 : len(l)-1]
		case key != "":
			out[key] = append(out[key], l)
		}
	}
	return out
}

func parseMtree(s string) []mtreeEntry {
	var out []mtreeEntry
	set := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasPrefix(l, "#") {
			continue
		}
		kv := map[string]string{}
		if f[0] == "/set" {
			kv = set
		} else {
			for k, v := range set {
				kv[k] = v
			}
		}
		for _, x := range f[1:] {
			k, v, _ := strings.Cut(x, "=")
			kv[k] = v
		}
		if strings.HasPrefix(f[0], "/") {
			continue
		}
		p := strings.TrimPrefix(unoctal(f[0]), "./")
		if p == "." || strings.HasPrefix(p, ".") && !strings.Contains(p, "/") { // .PKGINFO, .INSTALL …
			continue
		}
		size, _ := strconv.ParseInt(kv["size"], 10, 64)
		out = append(out, mtreeEntry{p, kv["type"], unoctal(kv["link"]), kv["sha256digest"], size})
	}
	return out
}

// unoctal löst \040 und Ähnliches auf.
func unoctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// VerifyPacman vergleicht die Dateien mit den Prüflisten.
func VerifyPacman(root string, pkgs []*PacmanPkg) []Damage {
	var out []Damage
	for _, p := range pkgs {
		d := Damage{Pkg: &p.Installed, Unknown: p.NoSums}
		for _, f := range p.Files {
			if !p.Conffiles[f.path] && !mtreeOK(root, f) {
				d.Files = append(d.Files, f.path)
			}
		}
		if d.Unknown || len(d.Files) > 0 {
			out = append(out, d)
		}
	}
	return out
}

func mtreeOK(root string, f mtreeEntry) bool {
	full, err := lastLink(root, f.path)
	if err != nil {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil {
		return false
	}
	switch f.typ {
	case "dir":
		return st.IsDir() || st.Mode()&os.ModeSymlink != 0
	case "link":
		return st.Mode()&os.ModeSymlink != 0
	}
	if !st.Mode().IsRegular() || st.Size() != f.size {
		return false
	}
	if f.sha256 == "" {
		return true
	}
	sum, err := hashFile(full, sha256.New())
	return err == nil && sum == f.sha256
}

// lastLink löst nur die Ordner eines Pfads auf, eine Verknüpfung am Ende bleibt.
func lastLink(root, p string) (string, error) {
	dir, err := pkgrepo.Rooted(root, filepath.Dir("/"+p))
	return filepath.Join(dir, filepath.Base(p)), err
}
