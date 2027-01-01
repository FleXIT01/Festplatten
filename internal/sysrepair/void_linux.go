package sysrepair

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// void repariert Void Linux, mit glibc und mit musl.
type void struct {
	*repair
	db   []*XBPSPkg
	repo *pkgrepo.XBPS
}

func (d *void) list() ([]*Installed, string, error) {
	db, err := ReadXBPS(d.root)
	if d.traced = err != nil; d.traced {
		l := traceXBPS(d.root)
		if len(l) == 0 {
			return nil, "", errNoTraces
		}
		d.adopt(l)
		return l, "", nil
	}
	d.db = db
	out := make([]*Installed, 0, len(db))
	for _, p := range db {
		out = append(out, &p.Installed)
	}
	return out, "", nil
}

func (d *void) restore(string) error { return nil }

func (d *void) verify(pkgs []*Installed) []Damage {
	want := map[string]bool{}
	for _, p := range pkgs {
		want[p.Name] = true
	}
	var l []*XBPSPkg
	for _, p := range d.db {
		if want[p.Name] {
			l = append(l, p)
		}
	}
	return VerifyXBPS(d.root, l)
}

func (d *void) open() error {
	if d.repo != nil {
		return nil
	}
	x, err := pkgrepo.OpenXBPS(d.Client, d.root, machineOf(d.Arch).rpm, nil)
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, e := range x.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", e)
	}
	d.repo = x
	return nil
}

func (d *void) find(name, version string) (*pkgrepo.Package, error) {
	return d.repo.Find(name, version)
}

func (d *void) provider(n string) *pkgrepo.Package {
	if p, err := d.find(n, ""); err == nil {
		return p
	}
	return d.repo.Provider(n)
}

func (d *void) companions([]*pkgrepo.Package) []*pkgrepo.Package { return nil }

var voidKernel = regexp.MustCompile(`^linux[0-9]+\.[0-9]+$`)

// ownsKernel: linux6.12 in Version 6.12.3_1 ist der Kernel 6.12.3_1.
func (d *void) ownsKernel(p *Installed, v string) bool {
	return voidKernel.MatchString(p.Name) && (v == p.Version || p.Version == "" && strings.HasPrefix(v, strings.TrimPrefix(p.Name, "linux")+"."))
}

func (d *void) kernelNames() []string {
	var out []string
	for _, p := range d.pkgs {
		if voidKernel.MatchString(p.Name) {
			out = append(out, p.Name)
		}
	}
	newest(out)
	if d.repo != nil {
		if l, err := d.find("linux", ""); err == nil { // nennt den Kernel, den Void gerade empfiehlt
			for _, n := range l.Depends {
				if voidKernel.MatchString(n) {
					out = append(out, n)
				}
			}
		}
	}
	return append(out, "linux6.12")
}

func newest(l []string) {
	sort.Slice(l, func(i, j int) bool { return pkgrepo.CompareRPM(l[i], l[j]) > 0 })
}

func (d *void) clean() []string {
	return append(glob(d.root, "/var/cache/xbps", "*.xbps"), glob(d.root, "/var/cache/xbps", "*.sig2")...)
}

func (d *void) grub() grubNames {
	efi := "grub-x86_64-efi"
	if machineOf(d.Arch) == arm64 {
		efi = "grub-arm64-efi"
	}
	return grubNames{cpu: machineOf(d.Arch), dir: "/boot/grub", install: "grub-install", config: []string{"grub-mkconfig", "-o", "/boot/grub/grub.cfg"},
		bios: []string{"grub"}, uefi: []string{"grub", efi, "efibootmgr"}}
}

// xbps trägt geprüfte Pakete ein. Es nimmt sie nur aus einer Paketquelle, also macht fpt aus dem Ordner eine. Die
// Startskripte eines Kernels bauen dabei auch Startarchiv und Startmenü neu.
func (d *void) xbps(in *Inside, files, names []string) error {
	if err := d.txn.guardTree(xbpsDir); err != nil {
		return err
	}
	if err := d.txn.guard(append(glob(d.root, "/boot", "initramfs-*.img"), "/boot/grub/grub.cfg")...); err != nil {
		return err
	}
	dir := path.Dir(files[0])
	defer func() {
		for _, f := range glob(d.root, dir, "*-repodata") {
			if full, err := pkgrepo.Rooted(d.root, f); err == nil {
				_ = os.Remove(full)
			}
		}
	}()
	if out, err := in.Run(10*time.Minute, "xbps-rindex", append([]string{"-a"}, files...)...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	args := []string{"--ignore-conf-repos", "--repository=" + dir, "--yes", "--force", "--ignore-file-conflicts"}
	if out, err := in.Run(2*time.Hour, "xbps-install", append(args, names...)...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *void) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.open(); err != nil {
		return err
	}
	var have, add []*pkgrepo.Package
	for _, p := range d.pkgs {
		if q, err := d.find(p.Name, p.Version); err == nil {
			have = append(have, q)
		}
	}
	for _, r := range d.redo {
		n, v, _ := strings.Cut(r, "=")
		p, err := d.find(n, v)
		if err != nil {
			return err
		}
		add = append(add, p)
	}
	add = append(add, missingDeps(append(have, add...), d.provider)...)
	var files, names []string
	for _, p := range add {
		file, err := p.Fetch(d.Client, d.cache)
		if err != nil {
			return err
		}
		defer os.Remove(file)
		rel, err := filepath.Rel(d.root, file)
		if err != nil {
			return err
		}
		files, names = append(files, "/"+rel), append(names, p.Name)
	}
	d.fresh = true
	if err := d.xbps(in, files, names); err != nil {
		return err
	}
	return d.reload()
}

func (d *void) reload() error {
	db, err := ReadXBPS(d.root)
	if err != nil {
		return err
	}
	d.db = db
	d.pkgs = nil
	for _, p := range db {
		d.pkgs = append(d.pkgs, &p.Installed)
	}
	return nil
}

func (d *void) forget(in *Inside) error {
	for _, p := range d.pkgs {
		if !d.isDropped(p) {
			continue
		}
		if err := d.txn.guardTree(xbpsDir); err != nil {
			return err
		}
		if err := d.txn.guard(append(glob(d.root, "/boot", "*-"+p.Version+"*"), "/boot/grub/grub.cfg")...); err != nil {
			return err
		}
		if out, err := in.Run(10*time.Minute, "xbps-remove", "--yes", "--force-revdeps", p.Name); err != nil {
			d.log("xbps meldet: %s", tail(out))
		}
	}
	return nil
}

func (d *void) adopt(l []*Installed) {
	d.db = nil
	for _, p := range l {
		d.db = append(d.db, &XBPSPkg{Installed: *p})
	}
}

// register legt die Datenbank neu an. Die Schlüssel der Paketquellen liegen im selben Ordner und bleiben.
func (d *void) register(in *Inside) error {
	files, err := d.keptFiles()
	if err != nil {
		return err
	}
	if err := d.txn.guardTree(xbpsDir); err != nil {
		return err
	}
	for _, f := range append(glob(d.root, xbpsDir, ".*-files.plist"), xbpsDB) {
		if full, err := pkgrepo.Rooted(d.root, f); err != nil {
			return err
		} else if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	var names []string
	for _, p := range d.pkgs {
		names = append(names, p.Name)
	}
	d.fresh = true
	if err := d.xbps(in, files, names); err != nil {
		return err
	}
	return d.reload()
}

// applets hängt die Verknüpfungen wieder ein, mit denen Void zwischen gleichwertigen Programmen wählt. Ohne /bin/sh läuft
// kein Skript, auch nicht die Paketverwaltung.
func (d *void) applets(*Inside) error {
	var links []pathLink
	for _, p := range d.db {
		links = append(links, p.Links...)
		if d.traced && d.repo != nil {
			if q, err := d.find(p.Name, p.Version); err == nil {
				links = append(links, altLinks(q.Alternatives)...)
			}
		}
	}
	for _, l := range links {
		full, err := lastLink(d.root, l.path)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(full); err == nil || !d.hasFile(l.target) {
			continue
		}
		to, err := filepath.Rel(path.Dir(l.path), l.target)
		if err != nil {
			to = l.target
		}
		if err := d.txn.Symlink(to, l.path); err != nil {
			return err
		}
	}
	return nil
}

func (d *void) initrd(in *Inside, k *Kernel) error {
	name := k.Initrd
	if name == "" {
		name = "/boot/initramfs-" + k.Version + ".img"
	}
	if err := d.txn.guard(name); err != nil {
		return err
	}
	// Mit allen Treibern: Von hier aus sieht dracut nicht sicher, was der Rechner beim Starten braucht.
	if out, err := in.Run(20*time.Minute, "dracut", "--force", "--no-hostonly", name, k.Version); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *void) bootDone(*Inside) error { return nil }

func (d *void) grubEFI(in *Inside, esp string) error { return d.installEFI(in, esp) }
