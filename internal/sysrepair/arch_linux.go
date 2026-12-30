package sysrepair

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// arch repariert Systeme mit pacman: Arch Linux, Manjaro, EndeavourOS, CachyOS.
type arch struct {
	*repair
	db   []*PacmanPkg
	repo *pkgrepo.Pacman
}

func (d *arch) list() ([]*Installed, string, error) {
	db, err := ReadPacman(d.root)
	if d.traced = len(db) == 0; d.traced {
		l := tracePacman(d.root)
		if len(l) == 0 {
			return nil, "", errNoTraces
		}
		d.adopt(l)
		return l, "", nil
	}
	if err != nil {
		d.log("Ein Teil der Paketdatenbank ist unlesbar. Ich arbeite mit den %d Paketen, die noch drinstehen.", len(db))
	}
	d.db = db
	out := make([]*Installed, 0, len(db))
	for _, p := range db {
		out = append(out, &p.Installed)
	}
	return out, "", nil
}

func (d *arch) restore(string) error { return nil }

func (d *arch) verify(pkgs []*Installed) []Damage {
	want := map[string]bool{}
	for _, p := range pkgs {
		want[p.Name] = true
	}
	var l []*PacmanPkg
	for _, p := range d.db {
		if want[p.Name] {
			l = append(l, p)
		}
	}
	return VerifyPacman(d.root, l)
}

func (d *arch) open() error {
	if d.repo != nil {
		return nil
	}
	have := map[string]bool{}
	for _, p := range d.pkgs {
		have[p.Name] = true
	}
	if err := d.newSources(pkgrepo.LostPacmanSources(d.root)...); err != nil {
		return err
	}
	p, err := pkgrepo.OpenPacman(d.Client, d.root, map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[d.Arch], func(n string) bool { return d.traced || have[n] || strings.HasPrefix(n, "linux") })
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, e := range p.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", e)
	}
	d.repo = p
	return nil
}

func (d *arch) find(name, version string) (*pkgrepo.Package, error) {
	return d.repo.Find(name, version)
}

// manjaroKernel: Aus linux612 wird /boot/vmlinuz-6.12-x86_64.
var manjaroKernel = regexp.MustCompile(`^linux(\d)(\d+)$`)

// ownsKernel: Aus linux-zen 6.12.1.zen1-1 wird der Kernel 6.12.1-zen1-1-zen. Fehlen die Module samt der Angabe, zu welchem
// Paket sie gehören, heißt der Kernel nur noch wie die Datei in /boot, also linux-zen.
func (d *arch) ownsKernel(p *Installed, v string) bool {
	if !strings.HasPrefix(p.Name, "linux") || strings.HasSuffix(p.Name, "-headers") || strings.HasSuffix(p.Name, "-docs") {
		return false
	}
	if p.Name == v {
		return true
	}
	if m := manjaroKernel.FindStringSubmatch(p.Name); m != nil && v == m[1]+"."+m[2]+"-x86_64" {
		return true
	}
	for _, q := range d.db { // am sichersten: Das Paket nennt den Ordner mit den Modulen selbst
		if q.Name != p.Name {
			continue
		}
		for _, f := range q.Files {
			if strings.HasSuffix(f.path, "lib/modules/"+v+"/pkgbase") {
				return true
			}
		}
	}
	norm := func(s string) string { return strings.ReplaceAll(s, "-", ".") }
	_, ver, ok := strings.Cut(p.Version, ":")
	if !ok {
		ver = p.Version
	}
	return norm(v) == norm(ver) || norm(v) == norm(ver)+"."+norm(strings.TrimPrefix(p.Name, "linux-"))
}

func (d *arch) kernelNames() []string {
	var out []string
	for _, p := range d.db {
		for _, f := range p.Files {
			if strings.HasPrefix(p.Name, "linux") && path.Base(f.path) == "pkgbase" && strings.Contains(f.path, "lib/modules/") {
				out = append(out, p.Name)
			}
		}
	}
	return append(out, "linux", "linux-lts")
}

func (d *arch) clean() []string {
	return append(glob(d.root, "/var/cache/pacman/pkg", "*.pkg.tar.zst"), glob(d.root, "/var/cache/pacman/pkg", "*.pkg.tar.xz")...)
}

func (d *arch) grub() grubNames {
	return grubNames{dir: "/boot/grub", install: "grub-install", config: []string{"grub-mkconfig", "-o", "/boot/grub/grub.cfg"},
		bios: []string{"grub"}, uefi: []string{"grub", "efibootmgr"}}
}

// reinstall trägt genau die geprüften Pakete ein. Ein „pacman -Sy PAKET“ könnte ein System halb aktualisieren.
func (d *arch) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.open(); err != nil {
		return err
	}
	args := []string{"-U", "--noconfirm", "--overwrite", "*"}
	for _, r := range d.redo {
		n, v, _ := strings.Cut(r, "=")
		p, err := d.find(n, v)
		if err != nil {
			return err
		}
		file, err := p.Fetch(d.Client, d.cache)
		if err != nil {
			return err
		}
		defer os.Remove(file)
		rel, err := filepath.Rel(d.root, file)
		if err != nil {
			return err
		}
		args = append(args, "/"+rel)
		if err := d.guardLocal(n); err != nil {
			return err
		}
	}
	if err := d.staleLock(); err != nil {
		return err
	}
	if out, err := in.Run(time.Hour, "pacman", args...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

// staleLock: Nach einem Absturz mitten im Update bleibt die Sperre liegen. Das System läuft nicht, also gehört sie niemandem.
func (d *arch) staleLock() error { return d.txn.Remove("/var/lib/pacman/db.lck") }

func (d *arch) guardLocal(name string) error {
	for _, p := range d.pkgs {
		if p.Name == name {
			if err := d.txn.guardTree("/var/lib/pacman/local/" + p.Name + "-" + p.Version); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *arch) forget(in *Inside) error {
	var names []string
	for i, p := range d.pkgs {
		if !d.isDropped(p) {
			continue
		}
		names = append(names, p.Name)
		var files []string
		for _, f := range d.db[i].Files {
			files = append(files, f.path)
		}
		if err := d.guardFiles(files); err != nil {
			return err
		}
		if err := d.guardLocal(p.Name); err != nil {
			return err
		}
	}
	if len(names) == 0 {
		return nil
	}
	if err := d.staleLock(); err != nil {
		return err
	}
	if out, err := in.Run(10*time.Minute, "pacman", append([]string{"-Rdd", "--noconfirm", "--noscriptlet"}, names...)...); err != nil {
		d.log("pacman meldet: %s", tail(out))
	}
	return nil
}

func (d *arch) initrd(in *Inside, k *Kernel) error {
	name := k.Initrd
	if name == "" {
		name = "/boot/initramfs-" + strings.TrimPrefix(path.Base(k.Image), "vmlinuz-") + ".img"
	}
	if err := d.txn.guard(name); err != nil {
		return err
	}
	// Ohne „autodetect“: Von hier aus ist nicht sicher zu sehen, was der Rechner beim Starten braucht.
	out, err := in.Run(20*time.Minute, "mkinitcpio", "-S", "autodetect", "-k", k.Version, "-g", name)
	if err != nil && len(glob(d.root, "/usr/bin", "mkinitcpio")) == 0 {
		out, err = in.Run(20*time.Minute, "dracut", "--force", "--no-hostonly", name, k.Version)
	}
	if full, rerr := pkgrepo.Rooted(d.root, name); err != nil && rerr == nil && checkInitrd(full) == nil {
		d.log("%s", tail(out)) // mkinitcpio meldet auch fehlende Firmware als Fehler, das Archiv ist trotzdem ganz
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *arch) bootDone(*Inside) error { return nil }

func (d *arch) grubEFI(in *Inside, esp string) error { return d.installEFI(in, esp) }

var errSDBoot = errors.New("systemd-boot fehlt im System")
