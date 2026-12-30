package sysrepair

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// bootDisk ist das Laufwerk, von dem das System startet, leer bei einer Abbild-Datei oder ohne Angaben.
func (d *debian) bootDisk() string {
	if d.Mounted == nil {
		return ""
	}
	v := d.Mounted.Where["/boot"]
	if v == nil {
		v = d.Mounted.Where["/"]
	}
	if v == nil || v.loop {
		return ""
	}
	return v.Disk
}

func (d *debian) layout(dev string) (Layout, error) {
	f, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return Layout{}, err
	}
	defer f.Close()
	t, err := part.Read(f)
	if err != nil {
		return Layout{}, err
	}
	l, err := ReadLayout(f, t, int64(f.SectorSize()))
	for _, e := range []string{"/boot/efi", "/efi", "/boot"} {
		if v := d.Mounted.Where[e]; v != nil && strings.HasPrefix(v.Type, "FAT") && l.ESP == "" {
			l.ESP = e
		}
	}
	return l, err
}

func (d *debian) installed(name string) bool {
	for _, p := range d.pkgs {
		if p.Name == name {
			return true
		}
	}
	return false
}

// loaderState sagt, wo GRUB hingehört und was daran nicht stimmt.
func (d *debian) loaderState(dev string) (l Layout, bios, uefi bool, faults []string, err error) {
	if l, err = d.layout(dev); err != nil {
		return
	}
	bios, uefi = l.Targets(d.installed, func(t string) bool {
		full, err := pkgrepo.Rooted(d.root, "/boot/grub/"+t)
		if err == nil {
			_, err = os.Stat(full)
		}
		return err == nil
	})
	f, err := os.Open(dev)
	if err != nil {
		return
	}
	defer f.Close()
	faults = loaderFaults(d.root, l, f, bios, uefi)
	return
}

// loader bringt GRUB und das Startmenü in Ordnung.
func (d *debian) loader(in *Inside) error {
	dev := d.bootDisk()
	if dev == "" {
		return nil
	}
	l, bios, uefi, faults, err := d.loaderState(dev)
	if err != nil || len(faults) == 0 && !d.newKernel {
		return err
	}
	if !bios && !uefi {
		d.log("Auf dem Laufwerk ist kein Platz für GRUB. Den Start lasse ich, wie er ist.")
		return nil
	}
	for _, f := range faults {
		d.log("Startprogramm: %s.", f)
	}
	if err := d.txn.guardTree("/boot/grub"); err != nil {
		return err
	}
	if err := d.grubPackages(in, bios, uefi); err != nil {
		return err
	}
	if bios {
		d.log("Ich installiere GRUB für den Start über das BIOS neu.")
		for _, a := range l.Areas {
			if err := d.txn.guardArea(dev, a); err != nil {
				return err
			}
		}
		if out, err := in.Run(10*time.Minute, "grub-install", "--target=i386-pc", "--recheck", dev); err != nil {
			return fmt.Errorf("%w\n%s", err, tail(out))
		}
	}
	if uefi {
		if err := d.grubEFI(in, l.ESP); err != nil {
			return err
		}
	}
	if out, err := in.Run(10*time.Minute, "update-grub"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *debian) grubEFI(in *Inside, esp string) error {
	d.log("Ich installiere GRUB für den Start über UEFI neu.")
	if err := d.txn.guardTree(esp + "/EFI"); err != nil {
		return err
	}
	args := []string{"--target=x86_64-efi", "--efi-directory=" + esp, "--recheck"}
	help, _ := in.Run(time.Minute, "grub-install", "--help")
	if strings.Contains(help, "--force-extra-removable") { // damit der Rechner auch ohne Eintrag im UEFI-Menü startet
		args = append(args, "--force-extra-removable")
	}
	if _, err := os.Stat("/sys/firmware/efi/efivars"); err != nil {
		args = append(args, "--no-nvram")
	} else if out, err := in.Run(10*time.Minute, "grub-install", args...); err == nil {
		return nil
	} else { // manche UEFI lassen sich nicht beschreiben, die Dateien allein reichen meistens
		d.log("Der Eintrag im UEFI-Menü ging nicht: %s", tail(out))
		args = append(args, "--no-nvram")
	}
	if out, err := in.Run(10*time.Minute, "grub-install", args...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

// grubPackages holt GRUB, falls es für eine Startart gar nicht installiert ist.
func (d *debian) grubPackages(in *Inside, bios, uefi bool) error {
	var miss []string
	for _, g := range []struct {
		need bool
		dir  string
		pkgs []string
	}{{bios, "i386-pc", []string{"grub-pc-bin", "grub2-common"}}, {uefi, "x86_64-efi", []string{"grub-efi-amd64-bin", "grub-efi-amd64-signed", "shim-signed", "grub2-common"}}} {
		if g.need && len(glob(d.root, "/usr/lib/grub/"+g.dir, "*.mod")) == 0 {
			miss = append(miss, g.pkgs...)
		}
	}
	if len(miss) == 0 {
		return nil
	}
	d.redo = miss
	return d.reinstall(in)
}

// etcFiles ersetzt Dateien, ohne die kein System startet, wenn sie fehlen oder nur noch Müll enthalten. Alles andere
// unter /etc bleibt unberührt.
func (d *debian) etcFiles() error {
	bad := func(p string) bool {
		b, err := readFile(d.root, p)
		return errors.Is(err, os.ErrNotExist) || err == nil && (!isText(b) || len(bytes.TrimSpace(b)) == 0)
	}
	for _, f := range []struct {
		name string
		mode os.FileMode
	}{{"/etc/passwd", 0o644}, {"/etc/group", 0o644}, {"/etc/shadow", 0o640}, {"/etc/gshadow", 0o640}} {
		if !bad(f.name) || bad(f.name+"-") {
			continue
		}
		b, err := readFile(d.root, f.name+"-") // die Sicherung, die das System selbst anlegt
		if err != nil {
			return err
		}
		d.log("%s war zerstört. Ich nehme die Sicherung des Systems.", f.name)
		shadow := readOwners(d.root).group["shadow"]
		if err := d.txn.WriteFile(f.name, bytes.NewReader(b), func(tmp string) error {
			if f.mode == 0o640 {
				if err := os.Lchown(tmp, 0, shadow); err != nil {
					return err
				}
			}
			return os.Chmod(tmp, f.mode)
		}); err != nil {
			return err
		}
	}
	world := func(tmp string) error { return os.Chmod(tmp, 0o644) }
	if b, err := readFile(d.root, "/etc/default/grub"); err == nil && !isText(b) {
		d.log("%s war zerstört.", "/etc/default/grub")
		if err := d.txn.WriteFile("/etc/default/grub", strings.NewReader("# Von fpt neu angelegt, weil die alte Datei zerstört war.\nGRUB_DEFAULT=0\nGRUB_TIMEOUT=5\n"+
			"GRUB_DISTRIBUTOR=`. /etc/os-release 2>/dev/null; echo ${NAME:-Linux}`\nGRUB_CMDLINE_LINUX_DEFAULT=\"quiet\"\nGRUB_CMDLINE_LINUX=\"\"\n"), world); err != nil {
			return err
		}
	}
	if d.Mounted == nil {
		return nil
	}
	if t := d.Mounted.newCrypttab(); t != nil && bad("/etc/crypttab") {
		d.log("%s war zerstört. Ich lege sie aus den gefundenen Partitionen neu an.", "/etc/crypttab")
		if err := d.txn.WriteFile("/etc/crypttab", bytes.NewReader(t), world); err != nil {
			return err
		}
	}
	if bad("/etc/fstab") {
		d.log("%s war zerstört. Ich lege sie aus den gefundenen Partitionen neu an.", "/etc/fstab")
		return d.txn.WriteFile("/etc/fstab", bytes.NewReader(NewFstab(d.Mounted.Idents(), d.Mounted.sub, d.Mounted.lost)), world)
	}
	b, err := readFile(d.root, "/etc/fstab")
	if err != nil {
		return err
	}
	fix := CheckFstab(b, d.Mounted.Idents(), d.Mounted.Vols.idents())
	n := 0
	for _, f := range fix {
		if f.Fix != "" {
			d.log("fstab: %s. Ich ändere die Zeile.", f.Text)
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return d.txn.WriteFile("/etc/fstab", bytes.NewReader(FixFstab(b, fix)), world)
}

// guardTree sichert einen ganzen Ordner, in den gleich ein Programm des Systems schreibt. Beim Zurücknehmen verschwinden
// auch die Dateien, die es neu angelegt hat.
func (t *Txn) guardTree(p string) error {
	full, err := pkgrepo.Rooted(t.Root, p)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(t.Root, full)
	if err != nil {
		return err
	}
	rel = "/" + rel
	if t.done[rel+"/"] {
		return nil
	}
	if err := t.note(record{Path: rel, Tree: true}); err != nil {
		return err
	}
	t.done[rel+"/"] = true
	return filepath.Walk(full, func(f string, st os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if st.IsDir() {
			return nil
		}
		r, err := filepath.Rel(t.Root, f)
		if err != nil {
			return err
		}
		return t.guardOne("/" + r)
	})
}

// guardArea sichert einen Bereich des Laufwerks außerhalb der Dateisysteme.
func (t *Txn) guardArea(dev string, a Area) error {
	f, err := os.Open(dev)
	if err != nil {
		return err
	}
	defer f.Close()
	t.n++
	name := fmt.Sprintf("bereich-%d", t.n)
	out, err := os.OpenFile(filepath.Join(t.Dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.NewSectionReader(f, a.Off, a.Len))
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = syncDir(t.Dir)
	}
	if err != nil {
		return err
	}
	return t.note(record{Path: "/", Backup: name, Area: &a})
}
