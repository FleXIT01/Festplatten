package sysrepair

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// rpmDBs: hier liegt die Paketdatenbank, je nach Distribution und Alter.
var rpmDBs = []string{"/usr/lib/sysimage/rpm/rpmdb.sqlite", "/var/lib/rpm/rpmdb.sqlite", "/usr/lib/sysimage/rpm/Packages.db", "/var/lib/rpm/Packages.db",
	"/usr/lib/sysimage/rpm/Packages", "/var/lib/rpm/Packages"}

// ReadRPMDB liest die installierten Pakete. Sind nur einzelne Einträge kaputt, kommen die übrigen zusammen mit dem Fehler.
func ReadRPMDB(root string) ([]*pkgfile.InstalledRPM, error) {
	err := errRPMDB
	for _, p := range rpmDBs {
		b, rerr := readFile(root, p)
		if rerr != nil {
			continue
		}
		if wal, werr := readFile(root, p+"-wal"); werr == nil {
			b = sqliteWAL(b, wal)
		}
		var out []*pkgfile.InstalledRPM
		bad := false
		err = rpmBlobs(b, func(h []byte) {
			r, perr := pkgfile.ReadInstalledRPM(h)
			if perr != nil {
				bad = true
				return
			}
			out = append(out, r)
		})
		if len(out) == 0 {
			err = errRPMDB
			continue
		}
		if bad && err == nil {
			err = errRPMDB
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, err
	}
	return nil, err
}

func rpmHash(algo uint32) hash.Hash {
	switch algo {
	case 1:
		return md5.New()
	case 2:
		return sha1.New()
	case 8:
		return sha256.New()
	case 10:
		return sha512.New()
	}
	return nil
}

func hashFile(p string, h hash.Hash) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyRPM vergleicht die Dateien mit der Datenbank. Einstellungen und Dokumentation zählen nicht.
func VerifyRPM(root string, pkgs []*pkgfile.InstalledRPM) []Damage {
	var out []Damage
	for _, p := range pkgs {
		d := Damage{Pkg: &Installed{Name: p.Name, Version: p.Version, Arch: p.Arch}}
		for _, f := range p.Files {
			if f.Config || f.Doc || f.Ghost || f.Absent {
				continue
			}
			if !fileOK(root, f) {
				d.Files = append(d.Files, f.Path)
			}
		}
		if len(d.Files) > 0 {
			sort.Strings(d.Files)
			out = append(out, d)
		}
	}
	return out
}

// isDepmod: Diese Listen baut depmod auf jedem Rechner selbst. Ob sie stimmen, zeigt die Prüfung des Kernels.
func isDepmod(p string) bool {
	return strings.Contains(p, "lib/modules/") && strings.HasPrefix(path.Base(p), "modules.") && path.Base(p) != "modules.order"
}

func fileOK(root string, f pkgfile.RPMFile) bool {
	full, err := lastLink(root, f.Path)
	if err != nil {
		return false
	}
	st, err := os.Lstat(full)
	if err != nil {
		return false
	}
	switch f.Mode & 0xF000 {
	case 0x4000: // Ordner; darf auch eine Verknüpfung auf einen Ordner sein
		if st.Mode()&os.ModeSymlink != 0 {
			if full, err = pkgrepo.Rooted(root, f.Path); err == nil {
				st, err = os.Stat(full)
			}
		}
		return err == nil && st.IsDir()
	case 0xA000:
		return st.Mode()&os.ModeSymlink != 0
	case 0x8000:
		if !st.Mode().IsRegular() {
			return false
		}
		h := rpmHash(f.Algo)
		if f.Digest == "" || h == nil || f.Varies || isDepmod(f.Path) {
			return st.Size() > 0 || f.Size == 0
		}
		sum, err := hashFile(full, h)
		return err == nil && sum == f.Digest
	}
	return true
}
