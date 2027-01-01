package sysrepair

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgfile"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// redhat repariert Systeme mit rpm: Fedora, RHEL und Verwandte, openSUSE, Amazon Linux, Azure Linux.
type redhat struct {
	*repair
	db   []*pkgfile.InstalledRPM
	repo *pkgrepo.RPM
}

func (d *redhat) list() ([]*Installed, string, error) {
	db, err := ReadRPMDB(d.root)
	if d.traced = len(db) == 0; d.traced {
		l := traceRPM(d.root)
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
		out = append(out, &Installed{Name: p.Name, Version: p.Version, Arch: p.Arch})
	}
	return out, "", nil
}

func (d *redhat) restore(string) error { return nil } // rpm legt keine Sicherungen an

func (d *redhat) verify(pkgs []*Installed) []Damage {
	want := map[string]bool{}
	for _, p := range pkgs {
		want[p.Name+" "+p.Version+" "+p.Arch] = true
	}
	var l []*pkgfile.InstalledRPM
	for _, p := range d.db {
		if want[p.Name+" "+p.Version+" "+p.Arch] {
			l = append(l, p)
		}
	}
	return VerifyRPM(d.root, l)
}

func (d *redhat) open() error {
	if d.repo != nil {
		return nil
	}
	have := map[string]bool{}
	for _, p := range d.pkgs {
		have[p.Name] = true
	}
	arch := machineOf(d.Arch).rpm
	if err := d.newSources(pkgrepo.LostRPMSources(d.root, arch)); err != nil {
		return err
	}
	r, err := pkgrepo.OpenRPM(d.Client, d.root, arch, func(n string) bool { return have[n] || strings.HasPrefix(n, "kernel") })
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, p := range r.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", p)
	}
	d.repo = r
	return nil
}

func (d *redhat) find(name, version string) (*pkgrepo.Package, error) {
	return d.repo.Find(name, version)
}

// ownsKernel: Der Kernel heißt nach seinem Paket: 6.1.9-3.fc40.x86_64, ohne Architektur bei Azure Linux, und bei openSUSE
// 6.4.0-150600.23.25-default aus kernel-default 6.4.0-150600.23.25.1.
func (d *redhat) ownsKernel(p *Installed, v string) bool {
	if !strings.HasPrefix(p.Name, "kernel") {
		return false
	}
	ver := p.Version
	if _, r, ok := strings.Cut(ver, ":"); ok {
		ver = r
	}
	if v == ver || v == ver+"."+p.Arch {
		return true
	}
	i := strings.LastIndex(v, "-")
	return i > 0 && strings.HasPrefix(p.Name, "kernel-"+v[i+1:]) && (ver == v[:i] || strings.HasPrefix(ver, v[:i]+"."))
}

// kernelNames: zuerst das Paket, das schon da war.
func (d *redhat) kernelNames() []string {
	var out []string
	for _, p := range d.pkgs {
		if p.Name == "kernel" || p.Name == "kernel-default" || strings.HasPrefix(p.Name, "kernel6") {
			out = append(out, p.Name)
		}
	}
	return append(out, "kernel", "kernel-default")
}

func (d *redhat) clean() (out []string) {
	for _, c := range []string{"/var/cache/dnf/*/packages", "/var/cache/yum/*/*/*/packages", "/var/cache/libdnf5/*/packages", "/var/cache/zypp/packages/*/*", "/var/cache/tdnf/*/rpms/*"} {
		for _, dir := range globDirs(d.root, c) {
			out = append(out, glob(d.root, dir, "*.rpm")...)
		}
	}
	return out
}

// globDirs löst einen Pfad mit Sternen Stufe für Stufe auf, ohne das System unter root zu verlassen.
func globDirs(root, pat string) []string {
	cur := []string{"/"}
	for _, s := range strings.Split(strings.Trim(pat, "/"), "/") {
		var next []string
		for _, c := range cur {
			if s == "*" {
				next = append(next, glob(root, c, "*")...)
			} else {
				next = append(next, path.Join(c, s))
			}
		}
		cur = next
	}
	return cur
}

func (d *redhat) grub() grubNames {
	m := machineOf(d.Arch)
	g := grubNames{cpu: m, dir: "/boot/grub2", install: "grub2-install", config: []string{"grub2-mkconfig", "-o", "/boot/grub2/grub.cfg"}, signed: true,
		bios: []string{"grub2-pc", "grub2-pc-modules"}, uefi: []string{"grub2-efi-" + m.efi, "shim-" + m.efi}}
	rel := pkgrepo.OSRelease(d.root)
	switch {
	case strings.Contains(" "+rel["ID"]+" "+rel["ID_LIKE"]+" ", "suse"):
		g.bios, g.uefi, g.signed = []string{"grub2-i386-pc"}, []string{"grub2-" + m.target, "shim"}, false
	case rel["ID"] == "azurelinux" || rel["ID"] == "mariner":
		g.bios, g.uefi = []string{"grub2-pc"}, []string{"grub2-efi-binary", "shim"}
	}
	return g
}

// reinstall trägt Pakete neu ein. Name und Fassung stehen als NAME=FASSUNG in redo.
func (d *redhat) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.guardDB(); err != nil {
		return err
	}
	d.fresh = true
	tool := ""
	for _, t := range []string{"dnf5", "dnf", "zypper", "tdnf", "yum", "microdnf"} {
		if len(glob(d.root, "/usr/bin", t)) > 0 {
			tool = t
			break
		}
	}
	args := []string{"-y", "install"}
	if tool == "zypper" {
		args = []string{"--non-interactive", "install", "--force", "--auto-agree-with-licenses"}
	}
	for _, p := range d.redo {
		n, v, ok := strings.Cut(p, "=")
		if _, r, epoch := strings.Cut(v, ":"); epoch {
			v = r
		}
		switch {
		case !ok:
		case tool == "zypper":
			n += "=" + v
		default:
			n += "-" + v
		}
		args = append(args, n)
	}
	if tool == "" {
		return fmt.Errorf("%s fehlt im System", "dnf")
	}
	if out, err := in.Run(time.Hour, tool, args...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

// guardDB sichert die Paketdatenbank, bevor rpm sie ändert.
func (d *redhat) guardDB() error {
	for _, dir := range []string{"/usr/lib/sysimage/rpm", "/var/lib/rpm"} {
		if len(glob(d.root, dir, "*")) > 0 {
			return d.txn.guardTree(dir)
		}
	}
	return nil
}

func (d *redhat) forget(in *Inside) error {
	var names []string
	for i, p := range d.pkgs {
		if !d.isDropped(p) {
			continue
		}
		v := p.Version
		if _, r, ok := strings.Cut(v, ":"); ok {
			v = r
		}
		names = append(names, p.Name+"-"+v+"."+p.Arch)
		var files []string
		for _, f := range d.db[i].Files { // d.pkgs und d.db stehen in derselben Reihenfolge
			files = append(files, f.Path)
		}
		if err := d.guardFiles(files); err != nil {
			return err
		}
	}
	if len(names) == 0 {
		return nil
	}
	if err := d.guardDB(); err != nil {
		return err
	}
	if out, err := in.Run(10*time.Minute, "rpm", append([]string{"-e", "--nodeps", "--noscripts"}, names...)...); err != nil {
		d.log("rpm meldet: %s", tail(out)) // ob es am Ende stimmt, zeigt die Prüfung
	}
	return nil
}

func (d *redhat) initrd(in *Inside, k *Kernel) error {
	name := k.Initrd
	if name == "" {
		name = "/boot/initramfs-" + k.Version + ".img"
		if strings.Contains(" "+pkgrepo.OSRelease(d.root)["ID_LIKE"]+" ", "suse") {
			name = "/boot/initrd-" + k.Version
		}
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

func (d *redhat) bootDone(*Inside) error { return d.blsEntries() }

// grubEFI: Die Startdateien kommen signiert aus den Paketen und liegen schon wieder auf der EFI-Partition. Es fehlt nur
// der Verweis auf das Startmenü und ein Programm am Standardplatz, damit jedes UEFI es findet.
func (d *redhat) grubEFI(in *Inside, esp string) error {
	if !d.fam.grub().signed {
		if err := d.installEFI(in, esp); err != nil || len(glob(d.root, "/usr/sbin", "shim-install")) == 0 {
			return err
		}
		// openSUSE legt die signierten Programme für Secure Boot mit einem eigenen Werkzeug dazu.
		// Einmal an die Stelle, auf die der Eintrag im UEFI-Menü zeigt, einmal für den Start ganz ohne Eintrag.
		for _, more := range [][]string{nil, {"--removable"}} {
			if out, err := in.Run(10*time.Minute, "shim-install", append([]string{"--no-nvram", "--config-file=/boot/grub2/grub.cfg"}, more...)...); err != nil {
				d.log("Ohne Secure Boot startet das System, mit Secure Boot vielleicht nicht: %s", tail(out))
			}
		}
		return nil
	}
	d.log("Ich richte GRUB für den Start über UEFI ein.")
	if err := d.txn.guardTree(esp + "/EFI"); err != nil {
		return err
	}
	if err := d.packagedEFI(esp); err != nil {
		return err
	}
	boot, cpu := esp+"/EFI/BOOT", d.fam.grub().cpu
	for _, f := range glob(d.root, esp+"/EFI", "*") {
		b, err := readFile(d.root, f+"/"+cpu.grub())
		if err != nil || !cpu.checkPE(b) {
			continue
		}
		dir := f
		if strings.EqualFold(path.Base(f), "BOOT") && !bytes.Contains(b, []byte("/EFI/BOOT")) {
			dir = esp + "/boot/grub2"
		}
		stub, err := d.stub()
		if err != nil {
			return err
		}
		if err := d.mkdirs(esp, strings.TrimPrefix(dir, esp)); err != nil {
			return err
		}
		if err := d.txn.WriteFile(dir+"/grub.cfg", strings.NewReader(stub), func(tmp string) error { return os.Chmod(tmp, 0o700) }); err != nil {
			return err
		}
		if !d.hasFallback(boot) {
			if err := d.mkdirs(esp, "/EFI/BOOT"); err != nil {
				return err
			}
			if err := d.txn.WriteFile(boot+"/"+cpu.boot(), bytes.NewReader(b), func(tmp string) error { return os.Chmod(tmp, 0o700) }); err != nil {
				return err
			}
		}
	}
	return nil
}

// packagedEFI: Seit Fedora 45 liegen die signierten Startprogramme unter /usr/lib/efi/PAKET/VERSION. Auf die EFI-Partition
// kopiert sie sonst das Paket beim Installieren.
func (d *redhat) packagedEFI(esp string) error {
	for _, p := range glob(d.root, "/usr/lib/efi", "*") {
		vers := glob(d.root, p, "*")
		if len(vers) == 0 {
			continue
		}
		for _, dir := range glob(d.root, vers[len(vers)-1]+"/EFI", "*") {
			for _, f := range glob(d.root, dir, "*") {
				b, err := readFile(d.root, f)
				if ext := strings.ToLower(path.Ext(f)); err != nil || ext != ".efi" && ext != ".csv" {
					continue
				}
				to := "/EFI/" + path.Base(dir)
				if old, err := readFile(d.root, esp+to+"/"+path.Base(f)); err == nil && bytes.Equal(old, b) {
					continue
				}
				if err := d.mkdirs(esp, to); err != nil {
					return err
				}
				if err := d.txn.WriteFile(esp+to+"/"+path.Base(f), bytes.NewReader(b), func(tmp string) error { return os.Chmod(tmp, 0o700) }); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// stub sucht das Dateisystem mit dem Startmenü und gibt dorthin weiter.
func (d *redhat) stub() (string, error) {
	v, dir := d.bootVolume()
	if v == nil || v.UUID == "" {
		return "", fmt.Errorf("das Dateisystem mit /boot hat keine Kennung")
	}
	// Ohne „root“ sucht das Startmenü die Einträge der Kernel auf der EFI-Partition und bleibt leer.
	return "search --no-floppy --fs-uuid --set=dev " + v.UUID + "\nset root=$dev\nset prefix=($dev)" + dir + "/grub2\nexport root prefix\nconfigfile $prefix/grub.cfg\n", nil
}
