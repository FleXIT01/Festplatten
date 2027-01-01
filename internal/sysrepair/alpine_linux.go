package sysrepair

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// alpine repariert Alpine Linux und postmarketOS.
type alpine struct {
	*repair
	db   []*APKPkg
	repo *pkgrepo.APK
}

func (d *alpine) list() ([]*Installed, string, error) {
	db, err := ReadAPK(d.root)
	if d.traced = err != nil; d.traced {
		// apk führt kein Protokoll, aber in „world“ steht alles, was der Besitzer haben will. Der Rest ergibt sich daraus.
		b, werr := readFile(d.root, apkWorld)
		if werr != nil || !isText(b) {
			return nil, "", errNoTraces
		}
		var l []*Installed
		for _, n := range apkNames(string(b)) {
			l = append(l, &Installed{Name: n})
		}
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

func (d *alpine) restore(string) error { return nil }

func (d *alpine) verify(pkgs []*Installed) []Damage {
	want := map[string]bool{}
	for _, p := range pkgs {
		want[p.Name] = true
	}
	var l []*APKPkg
	for _, p := range d.db {
		if want[p.Name] {
			l = append(l, p)
		}
	}
	return VerifyAPK(d.root, l)
}

func (d *alpine) open() error {
	if d.repo != nil {
		return nil
	}
	a, err := pkgrepo.OpenAPK(d.Client, d.root, machineOf(d.Arch).rpm, nil)
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, e := range a.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", e)
	}
	d.repo = a
	return nil
}

func (d *alpine) find(name, version string) (*pkgrepo.Package, error) {
	return d.repo.Find(name, version)
}

// provider: Bei Alpine hängen Pakete meist nicht an Namen, sondern an Bibliotheken („so:…“) und Befehlen („cmd:…“).
func (d *alpine) provider(n string) *pkgrepo.Package {
	if p, err := d.find(n, ""); err == nil {
		return p
	}
	return d.repo.Provider(n)
}

// companions sind Pakete, die apk von selbst dazunimmt, z. B. die Startskripte zu einem Dienst, sobald es OpenRC gibt.
func (d *alpine) companions(have []*pkgrepo.Package) []*pkgrepo.Package {
	there := map[string]bool{}
	mark := func(p *pkgrepo.Package) {
		there[p.Name] = true
		for _, n := range p.Provides {
			there[n] = true
		}
	}
	for _, p := range have {
		mark(p)
	}
	var out []*pkgrepo.Package
	for more := true; more; {
		more = false
		for n, l := range d.repo.Packages {
			if there[n] || len(l[0].InstallIf) == 0 {
				continue
			}
			all := true
			for _, x := range l[0].InstallIf {
				all = all && there[x]
			}
			p, err := d.find(n, "")
			if !all || err != nil {
				continue
			}
			add := append([]*pkgrepo.Package{p}, missingDeps(append(append([]*pkgrepo.Package{}, have...), append(out, p)...), d.provider)...)
			for _, q := range add {
				mark(q)
			}
			out, more = append(out, add...), true
		}
	}
	return out
}

// ownsKernel: Aus linux-lts 6.12.1-r0 wird der Kernel 6.12.1-0-lts. Ohne die Module heißt er nur noch lts.
func (d *alpine) ownsKernel(p *Installed, v string) bool {
	kind := strings.TrimPrefix(p.Name, "linux-")
	if kind == p.Name || !d.hasKernel(p.Name) {
		return false
	}
	return v == kind || p.Version == "" && strings.HasSuffix(v, "-"+kind) || v == strings.Replace(p.Version, "-r", "-", 1)+"-"+kind
}

// hasKernel unterscheidet linux-lts von linux-firmware und linux-pam.
func (d *alpine) hasKernel(name string) bool {
	switch name {
	case "linux-lts", "linux-virt", "linux-stable", "linux-rpi", "linux-edge":
		return true
	}
	for _, p := range d.db {
		if p.Name != name {
			continue
		}
		for _, f := range p.Files {
			if strings.HasPrefix(f.path, "boot/vmlinuz-") {
				return true
			}
		}
	}
	return false
}

func (d *alpine) kernelNames() []string {
	var out []string
	for _, p := range d.db {
		if strings.HasPrefix(p.Name, "linux-") && d.hasKernel(p.Name) {
			out = append(out, p.Name)
		}
	}
	return append(out, "linux-lts")
}

func (d *alpine) clean() []string { return glob(d.root, "/var/cache/apk", "*.apk") }

func (d *alpine) grub() grubNames {
	return grubNames{cpu: machineOf(d.Arch), dir: "/boot/grub", install: "grub-install", config: []string{"grub-mkconfig", "-o", "/boot/grub/grub.cfg"},
		bios: []string{"grub", "grub-bios"}, uefi: []string{"grub", "grub-efi", "efibootmgr"}}
}

// apk trägt geprüfte Paketdateien ein. Lokale Dateien landen dabei mit ihrer Prüfsumme in „world“ und hingen dann für
// immer an dieser Version; deshalb stellt fpt die Datei danach wieder her und ergänzt nur die Namen neuer Pakete.
func (d *alpine) apk(in *Inside, files, names []string) error {
	old, err := readFile(d.root, apkWorld)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := d.txn.guard(apkWorld); err != nil {
		return err
	}
	if err := d.txn.guardTree(apkDB(d.root)); err != nil {
		return err
	}
	args := []string{"add", "--no-network", "--no-progress", "--no-scripts", "--force-overwrite", "--force-non-repository", "--allow-untrusted"}
	if d.traced {
		args = append(args, "--initdb")
	}
	out, err := in.Run(time.Hour, "apk", append(args, files...)...)
	world := strings.Fields(string(old))
	have := map[string]bool{}
	for _, n := range apkNames(string(old)) {
		have[n] = true
	}
	for _, n := range names {
		if !have[n] {
			world = append(world, n)
		}
	}
	werr := d.txn.WriteFile(apkWorld, strings.NewReader(strings.Join(world, "\n")+"\n"), func(tmp string) error { return os.Chmod(tmp, 0o644) })
	if err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return werr
}

func (d *alpine) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.open(); err != nil {
		return err
	}
	old := map[string]bool{}
	var have, add []*pkgrepo.Package
	for _, p := range d.pkgs {
		old[p.Name] = true
		if q, err := d.find(p.Name, p.Version); err == nil {
			have = append(have, q)
		}
	}
	var names []string
	for _, r := range d.redo {
		n, v, _ := strings.Cut(r, "=")
		p, err := d.find(n, v)
		if err != nil {
			return err
		}
		if add = append(add, p); !old[n] {
			names = append(names, n)
		}
	}
	add = append(add, missingDeps(append(have, add...), d.provider)...)
	var files []string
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
		files = append(files, "/"+rel)
	}
	d.fresh = true
	if err := d.apk(in, files, names); err != nil {
		return err
	}
	return d.reload()
}

func (d *alpine) reload() error {
	db, err := ReadAPK(d.root)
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

func (d *alpine) forget(in *Inside) error {
	for i, p := range d.pkgs {
		if !d.isDropped(p) {
			continue
		}
		var files []string
		for _, f := range d.db[i].Files {
			files = append(files, f.path)
		}
		if err := d.guardFiles(files); err != nil {
			return err
		}
		if err := d.txn.guard(apkWorld); err != nil {
			return err
		}
		if err := d.txn.guardTree(apkDB(d.root)); err != nil {
			return err
		}
		if out, err := in.Run(10*time.Minute, "apk", "del", "--no-network", "--no-progress", "--no-scripts", p.Name); err != nil {
			d.log("apk meldet: %s", tail(out))
		}
	}
	return nil
}

func (d *alpine) adopt(l []*Installed) {
	d.db = nil
	for _, p := range l {
		d.db = append(d.db, &APKPkg{Installed: *p})
	}
}

// register legt die Datenbank neu an. Eigene Einstellungen unter /etc bleiben, apk legt seine Vorlage daneben.
func (d *alpine) register(in *Inside) error {
	files, err := d.keptFiles()
	if err != nil {
		return err
	}
	dir := apkDB(d.root)
	if err := d.txn.guardTree(dir); err != nil {
		return err
	}
	if err := d.clearDir(dir); err != nil {
		return err
	}
	d.fresh = true
	if err := d.apk(in, files, nil); err != nil {
		return err
	}
	return d.reload()
}

// applets: Die meisten Befehle sind bei Alpine Verknüpfungen auf BusyBox, auch /sbin/init. Sie stehen in keiner Liste.
// BusyBox legt fehlende selbst an und lässt vorhandene in Ruhe.
func (d *alpine) applets(in *Inside) error {
	if out, err := in.Run(time.Minute, "/bin/busybox", "--install", "-s"); err != nil {
		return fmt.Errorf("im reparierten System läuft noch kein Programm: %w\n%s", err, tail(out))
	}
	return nil
}

func (d *repair) initFaults() []string {
	full, err := pkgrepo.Rooted(d.root, "/sbin/init")
	if err == nil {
		_, err = os.Stat(full)
	}
	if err != nil {
		return []string{ui.T("das erste Programm des Systems (/sbin/init) fehlt")}
	}
	return nil
}

// bootOptions: Das Startarchiv von Alpine lädt nur, was ihm die Kernelzeile nennt.
func (d *alpine) bootOptions() string {
	typ, crypt := "ext4", ""
	if d.Mounted != nil {
		if v := d.Mounted.Where["/"]; v != nil {
			if v.Crypt != nil && v.Crypt.UUID != "" {
				crypt = " cryptroot=UUID=" + v.Crypt.UUID + " cryptdm=root"
			}
			if t, _, _ := kernelFS(v.Type); t != "" {
				typ = t
			}
		}
	}
	return "modules=sd-mod,usb-storage," + typ + ",nvme quiet rootfstype=" + typ + crypt
}

func (d *alpine) initrd(in *Inside, k *Kernel) error {
	name := k.Initrd
	if name == "" {
		name = "/boot/initramfs-" + strings.TrimPrefix(path.Base(k.Image), "vmlinuz-")
	}
	if err := d.txn.guard(name); err != nil {
		return err
	}
	args := []string{"-o", name}
	// Ohne brauchbare Einstellung kommt alles hinein, was ein normaler Rechner zum Starten brauchen kann.
	if b, err := readFile(d.root, "/etc/mkinitfs/mkinitfs.conf"); err != nil || !isText(b) || !strings.Contains(string(b), "features=") {
		var have []string
		for _, f := range []string{"ata", "base", "btrfs", "cryptsetup", "ext4", "f2fs", "keymap", "kms", "lvm", "mmc", "nvme", "raid", "scsi", "usb", "virtio", "xfs"} {
			if len(glob(d.root, "/etc/mkinitfs/features.d", f+".*")) > 0 {
				have = append(have, f)
			}
		}
		if len(have) > 0 {
			args = append(args, "-F", strings.Join(have, " "))
		}
	}
	if out, err := in.Run(20*time.Minute, "mkinitfs", append(args, k.Version)...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *alpine) bootDone(*Inside) error { return nil }

func (d *alpine) grubEFI(in *Inside, esp string) error { return d.installEFI(in, esp) }
