package sysrepair

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// debian repariert Debian, Ubuntu und Abkömmlinge.
type debian struct {
	*repair
	apt    *pkgrepo.Apt
	traces []*tracedDeb // die Paketliste ist samt allen Sicherungen weg
}

func (d *debian) list() ([]*Installed, string, error) {
	p, from, err := ReadDpkg(d.root)
	if from == "/var/lib/dpkg/status" {
		from = ""
	}
	if err != nil {
		if d.traces = traceDpkg(d.root, d.Arch); d.traces == nil {
			return nil, "", err
		}
		from = dpkgInfo
		for _, t := range d.traces {
			p = append(p, &t.Installed)
		}
		err = nil
	}
	return p, from, err
}

func (d *debian) verify(p []*Installed) []Damage { return VerifyDpkg(d.root, p, nil) }

func (d *debian) find(name, version string) (*pkgrepo.Package, error) {
	return d.apt.Find(name, version)
}

func (d *debian) ownsKernel(p *Installed, v string) bool {
	return strings.HasPrefix(p.Name, "linux-") && strings.HasSuffix(p.Name, "-"+v)
}

// kernelNames: Was in einer Zeile steht, gehört zusammen.
func (d *debian) kernelNames() []string {
	if d.isPi() && isPiUbuntu(d.root) {
		return []string{"linux-raspi", "linux-image-raspi"}
	}
	if d.isPi() {
		return []string{"linux-image-rpi-v8 linux-image-rpi-2712"}
	}
	return []string{"linux-generic", "linux-image-generic", "linux-image-" + d.Arch}
}

func (d *debian) clean() []string { return glob(d.root, "/var/cache/apt/archives", "*.deb") }

func (d *debian) grub() grubNames {
	m := machineOf(d.Arch)
	return grubNames{cpu: m, dir: "/boot/grub", install: "grub-install", config: []string{"update-grub"}, bios: []string{"grub-pc-bin", "grub2-common"},
		uefi: []string{"grub-efi-" + m.deb + "-bin", "grub-efi-" + m.deb + "-signed", "shim-signed", "grub2-common"}}
}

func (d *debian) initrd(in *Inside, k *Kernel) error {
	if err := d.guardPi(); err != nil {
		return err
	}
	if err := d.txn.guard(initrdNames(k.Version)[0], "/var/lib/initramfs-tools/"+k.Version); err != nil {
		return err
	}
	if out, err := in.Run(20*time.Minute, "update-initramfs", "-c", "-k", k.Version); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

func (d *debian) restore(from string) error {
	if from == dpkgInfo {
		return d.restoreTraces()
	}
	b, err := readFile(d.root, from)
	if err == nil && strings.HasSuffix(from, ".gz") {
		b, err = gunzip(b)
	}
	if err != nil {
		return err
	}
	return d.txn.WriteFile("/var/lib/dpkg/status", bytes.NewReader(b), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}

// restoreTraces schreibt die Paketliste aus den Spuren und den Paketquellen neu.
func (d *debian) restoreTraces() error {
	if err := d.open(); err != nil {
		return err
	}
	text, redo := dpkgStatus(d.traces, d.Arch, func(n, v string) *pkgrepo.Package {
		q, err := d.apt.Find(n, v)
		if err != nil {
			return nil
		}
		return q
	})
	d.log("Ich habe %d Pakete wieder eingetragen, bei %d davon richtet die Paketverwaltung nachher alles neu ein.", len(d.traces), len(redo))
	d.redo = append(d.redo, redo...)
	return d.txn.WriteFile("/var/lib/dpkg/status", strings.NewReader(text), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}

func (d *debian) open() error {
	if d.apt != nil {
		return nil
	}
	have := map[string]bool{}
	for _, p := range d.pkgs {
		have[p.Name] = true
	}
	a, err := pkgrepo.OpenApt(d.Client, d.root, d.Arch, func(n string) bool { return have[n] || strings.HasPrefix(n, "linux-") }, func(n string) bool { return d.traces != nil && have[n] })
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, p := range a.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", p)
	}
	d.apt = a
	return nil
}

// reinstall lässt die Paketverwaltung Pakete neu einrichten, deren Eintrag nicht mehr stimmt.
func (d *debian) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.guardPi(); err != nil {
		return err
	}
	if err := d.aptFiles(); err != nil {
		return err
	}
	if out, err := in.Run(10*time.Minute, "dpkg", "--configure", "-a", "--force-confold"); err != nil {
		d.log("dpkg meldet: %s", tail(out))
	}
	done, err := d.moreSources()
	if err != nil {
		return err
	}
	if out, err := in.Run(10*time.Minute, "apt-get", "update"); err != nil {
		// Für sehr alte Systeme gibt es manche offizielle Quelle nicht mehr. Dann nur mit den eigenen.
		if err := done(); err != nil {
			return err
		}
		done = func() error { return nil }
		if _, err2 := in.Run(10*time.Minute, "apt-get", "update"); err2 != nil {
			return fmt.Errorf("%w\n%s", err, tail(out))
		}
	}
	if err := d.aptInstall(in); err != nil {
		_ = done() // der erste Fehler zählt
		return err
	}
	return done()
}

// moreSources trägt die offiziellen Quellen, die im System fehlen, für die Dauer der Reparatur ein: fpt holt auch von dort
// Pakete, und apt muss dieselben Fassungen finden. done nimmt sie wieder heraus.
func (d *debian) moreSources() (done func() error, err error) {
	const file = "/etc/apt/sources.list.d/fpt-voruebergehend.list"
	list, suites := pkgrepo.MissingAptList(d.root, d.Arch)
	if list == "" {
		return func() error { return nil }, nil
	}
	d.log("Für die Reparatur nehme ich die offiziellen Paketquellen dazu, die hier fehlen: %s.", strings.Join(suites, ", "))
	if err := d.txn.Mkdir(path.Dir(file), 0o755, 0, 0); err != nil {
		return nil, err
	}
	text := "# Von fpt für die Reparatur angelegt, kann gelöscht werden.\n" + list
	if err := d.txn.WriteFile(file, strings.NewReader(text), func(tmp string) error { return os.Chmod(tmp, 0o644) }); err != nil {
		return nil, err
	}
	return func() error { return d.txn.Remove(file) }, nil
}

func (d *debian) aptInstall(in *Inside) error {
	args := []string{"-y", "-o", "Dpkg::Options::=--force-confold", "-o", "Dpkg::Options::=--force-confmiss", "--allow-downgrades", "--reinstall", "install"}
	if out, err := in.Run(time.Hour, "apt-get", append(args, d.redo...)...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

// aptFiles ersetzt Quellenlisten, die nur noch Müll enthalten.
func (d *debian) aptFiles() error {
	files, list := pkgrepo.BrokenAptFiles(d.root, d.Arch)
	r := pkgrepo.Replacement{Broken: files}
	if len(files) > 0 && list != "" {
		r.File, r.Text = "/etc/apt/sources.list.d/fpt-reparatur.list", "# Von fpt angelegt, weil die Quellenliste zerstört war.\n"+list
	}
	return d.newSources(r)
}

// newSources setzt Ersatz für zerstörte Quellenlisten ein. Die alten liegen danach in der Sicherung.
func (d *repair) newSources(list ...pkgrepo.Replacement) error {
	for _, r := range list {
		for _, f := range r.Broken {
			d.log("%s war zerstört.", f)
			if f == r.File {
				continue // wird gleich ersetzt
			}
			if err := d.txn.Remove(f); err != nil {
				return err
			}
		}
		if r.File == "" {
			continue
		}
		d.log("Ich trage die offiziellen Paketquellen neu ein: %s.", r.File)
		if err := d.txn.Mkdir(path.Dir(r.File), 0o755, 0, 0); err != nil {
			return err
		}
		if err := d.txn.WriteFile(r.File, strings.NewReader(r.Text), func(tmp string) error { return os.Chmod(tmp, 0o644) }); err != nil {
			return err
		}
	}
	return nil
}

// bootDone stellt /boot/vmlinuz und /boot/initrd.img wieder her, falls sie ins Leere zeigen.
func (d *debian) bootDone(*Inside) error {
	if d.isPi() && isPiOS(d.root) { // gibt es dort nicht
		return nil
	}
	var best *Kernel
	for _, k := range Kernels(d.root) {
		if k.OK() {
			best = k
			break
		}
	}
	if best == nil {
		return nil
	}
	for l, target := range map[string]string{"/boot/vmlinuz": best.Image, "/boot/initrd.img": best.Initrd} {
		full, _, err := d.txn.locate(l)
		if err != nil {
			return err
		}
		if _, err := os.Stat(full); err == nil {
			continue
		}
		if err := d.txn.Symlink(filepath.Base(target), l); err != nil {
			return err
		}
	}
	return nil
}

func (d *debian) grubEFI(in *Inside, esp string) error { return d.installEFI(in, esp) }
