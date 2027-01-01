package sysrepair

import (
	"crypto/sha1" // #nosec G505 -- so steht es in der Paketdatenbank von Alpine
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// APKPkg ist ein installiertes Paket von Alpine Linux.
type APKPkg struct {
	Installed
	Files []apkFile
}

type apkFile struct{ path, sum string }

const apkWorld = "/etc/apk/world"

// apkDB ist der Ordner der Paketdatenbank. Neuere Systeme haben ihn unter /usr.
func apkDB(root string) string {
	for _, d := range []string{"/usr/lib/apk/db", "/lib/apk/db"} {
		if len(glob(root, d, "*")) > 0 {
			return d
		}
	}
	return "/lib/apk/db"
}

// ReadAPK liest die Paketdatenbank. Ist auch nur ein Teil davon zerstört, gilt sie als verloren, denn apk nimmt sie dann
// selbst nicht mehr.
func ReadAPK(root string) ([]*APKPkg, error) {
	b, err := readFile(root, apkDB(root)+"/installed")
	if err != nil {
		return nil, err
	}
	bad := errors.New("die Paketdatenbank ist zerstört")
	if !isText(b) || !strings.HasSuffix(string(b), "\n") {
		return nil, bad
	}
	var out []*APKPkg
	for _, block := range strings.Split(string(b), "\n\n") {
		p, dir := &APKPkg{}, ""
		for _, l := range strings.Split(block, "\n") {
			if l == "" {
				continue
			}
			if len(l) < 2 || l[1] != ':' {
				return nil, bad
			}
			v := l[2:]
			switch l[0] {
			case 'P':
				p.Name = v
			case 'V':
				p.Version = v
			case 'A':
				p.Arch = v
			case 'F':
				dir = v
			case 'R':
				if dir != "" {
					v = dir + "/" + v
				}
				p.Files = append(p.Files, apkFile{path: v})
			case 'Z':
				if n := len(p.Files); n > 0 {
					p.Files[n-1].sum = v
				}
			}
		}
		if p.Name == "" && len(p.Files) == 0 {
			continue
		}
		if p.Name == "" || p.Version == "" {
			return nil, bad
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, bad
	}
	return out, nil
}

// VerifyAPK vergleicht die Dateien mit der Datenbank. Einstellungen unter /etc gehören dem Besitzer, außer den Schlüsseln
// der Paketquellen und den Startskripten: Ohne sie geht nichts mehr.
func VerifyAPK(root string, pkgs []*APKPkg) []Damage {
	var out []Damage
	for _, p := range pkgs {
		d := Damage{Pkg: &p.Installed}
		for _, f := range p.Files {
			if strings.HasPrefix(f.path, "etc/") && !strings.HasPrefix(f.path, "etc/apk/keys/") {
				// Einstellungen gehören dem Besitzer, auch gelöschte. Nur Datenmüll und fehlende Startskripte nicht.
				b, err := readFile(root, "/"+f.path)
				if err == nil && isText(b) || err != nil && !strings.HasPrefix(f.path, "etc/init.d/") && f.path != "etc/inittab" {
					continue
				}
			}
			if !isDepmod(f.path) && !apkFileOK(root, f) { // die Treiberlisten schreibt depmod neu
				d.Files = append(d.Files, f.path)
			}
		}
		if len(d.Files) > 0 {
			out = append(out, d)
		}
	}
	return out
}

func apkFileOK(root string, f apkFile) bool {
	full, err := lastLink(root, f.path)
	if err != nil {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil {
		return false
	}
	h, prefix := sha1.New(), "Q1" // #nosec G401 -- siehe oben
	if strings.HasPrefix(f.sum, "Q2") {
		h, prefix = sha256.New(), "Q2"
	}
	if st.Mode()&os.ModeSymlink != 0 { // bei Verknüpfungen zählt das Ziel
		l, err := os.Readlink(full)
		if err != nil {
			return false
		}
		_, _ = h.Write([]byte(l))
		return f.sum == "" || f.sum == prefix+base64.StdEncoding.EncodeToString(h.Sum(nil))
	}
	if f.sum == "" { // Geräte und leere Einträge
		return true
	}
	if !st.Mode().IsRegular() {
		return false
	}
	sum, err := hashFile(full, h)
	raw, herr := hex.DecodeString(sum)
	return err == nil && herr == nil && f.sum == prefix+base64.StdEncoding.EncodeToString(raw)
}

// apkNames: die Pakete aus /etc/apk/world. Alles andere ist nur da, weil eines davon es braucht.
func apkNames(world string) []string {
	var out []string
	for _, w := range strings.Fields(world) {
		if strings.HasPrefix(w, "!") || strings.HasPrefix(w, ".") {
			continue
		}
		if i := strings.IndexAny(w, "<>=~@"); i > 0 {
			w = w[:i]
		}
		out = append(out, w)
	}
	return out
}

var apkRelease = regexp.MustCompile(`^\d[0-9a-z._]*-\d+-([a-z][a-z0-9]*)$`)

// apkKernels: Bei Alpine heißt der Kernel nur nach seiner Art, vmlinuz-lts. Die Version steht im Ordner der Module und in
// /usr/share/kernel/lts/kernel.release.
func apkKernels(root string, modules []string) map[string]string {
	if pkgrepo.OSRelease(root)["ID"] != "alpine" && len(glob(root, apkDB(root), "*")) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, v := range modules {
		if m := apkRelease.FindStringSubmatch(v); m != nil {
			out[v] = m[1]
		}
	}
	return out
}
