package sysrepair

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// owners übersetzt Namen aus Paketen in die Nummern des reparierten Systems.
type owners struct{ user, group map[string]int }

func readOwners(root string) owners {
	read := func(p string) map[string]int {
		out := map[string]int{"root": 0}
		b, _ := readFile(root, p)
		for _, l := range strings.Split(string(b), "\n") {
			f := strings.Split(l, ":")
			if len(f) < 3 {
				continue
			}
			if n, err := strconv.Atoi(f[2]); err == nil {
				out[f[0]] = n
			}
		}
		return out
	}
	return owners{read("/etc/passwd"), read("/etc/group")}
}

func (o owners) ids(e pkgfile.Entry) (uid, gid int) {
	uid, gid = e.UID, e.GID
	if n, ok := o.user[e.User]; ok {
		uid = n
	}
	if n, ok := o.group[e.Group]; ok {
		gid = n
	}
	return
}

// Install legt die Dateien eines geprüften Pakets ins System. want wählt die Pfade aus (nil: alle). Vorhandene
// Einstellungen bleiben, wie sie sind, außer es ist ausdrücklich nach ihnen gefragt und darin steht nur Datenmüll.
func Install(t *Txn, r io.Reader, want func(string) bool) (*pkgfile.Info, int, error) {
	own := readOwners(t.Root)
	conf := map[string]bool{}
	n := 0
	// Bei pacman und rpm stehen die Einstellungen im Kopf, bei deb im ersten Teil: Walk nennt sie erst am Ende. Deshalb
	// gilt alles unter /etc, was es schon gibt, als Einstellung.
	info, err := pkgfile.Walk(r, func(e pkgfile.Entry, c io.Reader) error {
		if want != nil && !want(e.Path) {
			return nil
		}
		if strings.HasPrefix(e.Path, "etc/") && e.Type != pkgfile.Dir {
			if f, err := pkgrepo.Rooted(t.Root, e.Path); err == nil {
				if _, err := os.Lstat(f); err == nil && (want == nil || !isJunk(t.Root, e.Path)) {
					conf[e.Path] = true
					return nil
				}
			}
		}
		done, err := installEntry(t, e, c, own)
		if done {
			n++
		}
		return err
	})
	return info, n, err
}

func isJunk(root, p string) bool {
	b, err := readFile(root, "/"+p)
	return err == nil && !isText(b)
}

func installEntry(t *Txn, e pkgfile.Entry, c io.Reader, own owners) (bool, error) {
	uid, gid := own.ids(e)
	switch e.Type {
	case pkgfile.Dir:
		return false, t.Mkdir(e.Path, fileMode(e.Mode), uid, gid)
	case pkgfile.Symlink:
		return true, t.Symlink(e.Link, e.Path)
	case pkgfile.Hardlink:
		return true, t.Link(e.Link, e.Path)
	case pkgfile.File:
		if t.Where != nil {
			e.Path = t.Where(e.Path)
		}
		return true, t.WriteFile(e.Path, c, func(tmp string) error {
			if err := os.Lchown(tmp, uid, gid); err != nil && os.Getuid() == 0 {
				return err
			}
			if err := os.Chmod(tmp, fileMode(e.Mode)); err != nil { // nach dem Besitzer: Der löscht setuid
				return err
			}
			if e.Caps != "" {
				if err := setCaps(tmp, e.Caps); err != nil {
					return err
				}
			}
			return os.Chtimes(tmp, e.ModTime, e.ModTime)
		})
	}
	return false, fmt.Errorf("%s: Gerätedateien legt fpt nicht an", e.Path)
}

func fileMode(m uint32) os.FileMode {
	out := os.FileMode(m & 0o777)
	for _, b := range []struct {
		bit uint32
		m   os.FileMode
	}{{0o4000, os.ModeSetuid}, {0o2000, os.ModeSetgid}, {0o1000, os.ModeSticky}} {
		if m&b.bit != 0 {
			out |= b.m
		}
	}
	return out
}

var errCaps = errors.New("Dateirechte des Kernels lassen sich hier nicht setzen")

// baseFirst: Reihenfolge, in der ein zerstörtes Grundsystem wieder heil werden muss. Ohne diese Pakete läuft kein einziges
// Programm des Systems.
var baseFirst = []string{"base-files", "usr-is-merged", "filesystem", "glibc", "glibc-common", "libgcc", "ncurses-libs", "libselinux", "pcre2", "libcap", "libacl", "libattr",
	"gmp", "coreutils-common", "zlib", "xz-libs", "bzip2-libs", "openssl-libs", "sqlite-libs", "popt", "lua-libs", "musl", "busybox", "rpm-libs", "rpm", "libc6", "libgcc-s1", "libcrypt1", "libtinfo6", "libselinux1", "libpcre2-8-0", "dash", "bash",
	"coreutils", "tar", "gzip", "libzstd1", "liblzma5", "zlib1g", "libbz2-1.0", "libmd0", "dpkg", "perl-base", "libc-bin"}

// damageOrder: Grundsystem zuerst, dann nach Namen. So ist nach einem Abbruch das Wichtigste schon heil.
func damageOrder(name string) int {
	for i, n := range baseFirst {
		if n == name {
			return i
		}
	}
	if strings.HasPrefix(name, "linux-") || strings.HasPrefix(name, "kernel") {
		return len(baseFirst) + 1
	}
	return len(baseFirst)
}

// repairMergedDirs: Seit Jahren sind /bin, /sbin und /lib nur noch Verknüpfungen nach /usr. Fehlen sie, startet nichts.
// Erkennbar ist so ein System auch ohne sie: Programme wie ls lägen sonst in /bin und nicht in /usr/bin.
func repairMergedDirs(t *Txn) error {
	merged := false
	for _, d := range []string{"bin", "sbin", "lib", "lib64"} {
		l, err := os.Readlink(t.Root + "/" + d)
		merged = merged || err == nil && path.Clean("/"+l) == "/usr/"+d
	}
	for _, f := range []string{"bin/ls", "bin/cat", "bin/cp", "bin/bash", "bin/dash", "lib/systemd/systemd", "sbin/ldconfig"} {
		_, err := os.Lstat(t.Root + "/usr/" + f)
		merged = merged || err == nil
	}
	if !merged {
		return nil
	}
	for _, d := range []string{"bin", "sbin", "lib", "lib64"} {
		if _, err := os.Lstat(t.Root + "/" + d); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if _, err := os.Lstat(t.Root + "/usr/" + d); err != nil && d == "lib64" {
			continue // gibt es nicht auf jedem System
		}
		if err := t.Mkdir("/usr/"+d, 0o755, 0, 0); err != nil {
			return err
		}
		if err := t.Symlink("usr/"+d, "/"+d); err != nil {
			return err
		}
	}
	return nil
}
