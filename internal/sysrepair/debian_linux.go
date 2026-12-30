package sysrepair

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/distro"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Options steuern eine Reparatur.
type Options struct {
	Client *distro.Client
	Arch   string                        // Schreibweise der Distribution, z. B. amd64
	Log    func(format string, a ...any) // Fortschritt in ganzen Sätzen
	Now    time.Time
	// Mounted: wo die Teile des Systems liegen. Ohne diese Angabe bleiben fstab und Startprogramm unangetastet.
	Mounted *Mounted
}

func (o *Options) log(f string, a ...any) {
	if o.Log != nil {
		o.Log(f, a...)
	}
}

// debian repariert Debian, Ubuntu und Abkömmlinge.
type debian struct {
	*Options
	root  string
	txn   *Txn
	cache string
	pkgs  []*Installed
	apt   *pkgrepo.Apt
	// newKernel: Ein Kernel oder Startarchiv ist neu, das Startmenü muss davon erfahren.
	newKernel bool
	dropped   []string // alte Kernel, die Platz machen mussten
	redo      []string // Pakete, die danach noch richtig eingetragen werden müssen
}

// Result sagt, was die Reparatur erreicht hat.
type Result struct {
	Backup  string   // Ordner mit den alten Dateien, leer: nichts geändert
	Files   int      // ersetzte Dateien
	Remains []string // was danach noch nicht stimmt; leer: alles in Ordnung
	Boots   bool     // starten sollte es trotzdem, auch wenn noch etwas offen ist
}

// RepairDebian bringt Programme, Kernel und Startarchiv in Ordnung. Das System muss unter root ganz eingehängt sein, samt
// /boot. Ein Fehler heißt: abgebrochen, der Stand bis dahin lässt sich mit Undo zurücknehmen.
func RepairDebian(root string, o Options) (*Result, error) {
	if o.Client == nil {
		o.Client = distro.NewClient()
	}
	d := &debian{Options: &o, root: root}
	pkgs, from, err := ReadDpkg(root)
	if err != nil {
		return nil, err
	}
	d.pkgs = pkgs
	if d.txn, err = Begin(root, o.Now); err != nil {
		return nil, err
	}
	res := &Result{Backup: d.txn.Dir}
	d.cache = filepath.Join(d.txn.Dir, "pakete")
	defer os.RemoveAll(d.cache)
	defer d.txn.Close()
	if from != "/var/lib/dpkg/status" {
		o.log("Die Liste der installierten Pakete war zerstört. Ich nehme die Sicherung %s.", from)
		if err := d.restoreStatus(from); err != nil {
			return res, err
		}
	}
	if err := repairMergedDirs(d.txn); err != nil {
		return res, err
	}
	if err := d.etcFiles(); err != nil {
		return res, err
	}
	if err := d.makeRoom(); err != nil {
		return res, err
	}
	if res.Files, err = d.packages(); err != nil {
		return res, err
	}
	in, err := Enter(root)
	if err != nil {
		return res, err
	}
	err = d.inside(in)
	if cerr := in.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return res, err
	}
	res.Remains = d.remains()
	res.Boots = d.boots()
	return res, nil
}

func (d *debian) restoreStatus(from string) error {
	b, err := readFile(d.root, from)
	if err == nil && strings.HasSuffix(from, ".gz") {
		b, err = gunzip(b)
	}
	if err != nil {
		return err
	}
	return d.txn.WriteFile("/var/lib/dpkg/status", bytes.NewReader(b), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}

// packages ersetzt alle beschädigten Dateien aus Originalpaketen, ohne ein Programm des Systems zu benutzen.
func (d *debian) packages() (int, error) {
	keep := d.pkgs[:0:0]
	for _, p := range d.pkgs {
		if !d.isDropped(p.Name) {
			keep = append(keep, p)
		}
	}
	bad := VerifyDpkg(d.root, keep, nil)
	if len(bad) == 0 {
		d.log("Alle Programmdateien stimmen.")
		return 0, nil
	}
	sort.SliceStable(bad, func(i, j int) bool {
		a, b := damageOrder(bad[i].Pkg.Name), damageOrder(bad[j].Pkg.Name)
		return a < b || a == b && bad[i].Pkg.Name < bad[j].Pkg.Name
	})
	d.log("In %d Paketen sind Dateien beschädigt oder weg. Ich hole die Originale.", len(bad))
	if err := d.sources(); err != nil {
		if errors.Is(err, pkgrepo.ErrOffline) && d.useOlderKernel(bad) {
			return 0, d.hideBrokenKernels()
		}
		return 0, err
	}
	n := 0
	for _, b := range bad {
		k, err := d.replace(b)
		n += k
		if errors.Is(err, pkgrepo.ErrNotFound) {
			d.log("%s gibt es in den Paketquellen nicht mehr, das Paket bleibt, wie es ist.", b.Pkg.Name)
			continue
		}
		if err != nil {
			return n, fmt.Errorf("%s: %w", b.Pkg.Name, err)
		}
	}
	return n, nil
}

// useOlderKernel: Ohne Internet hilft ein älterer Kernel, wenn einer heil ist und sonst nichts kaputt.
func (d *debian) useOlderKernel(bad []Damage) bool {
	good, broken := false, []string{}
	for _, k := range Kernels(d.root) {
		if good = good || k.OK(); !k.OK() {
			broken = append(broken, k.Version)
		}
	}
	for _, b := range bad {
		mine := false
		for _, v := range broken {
			mine = mine || strings.HasPrefix(b.Pkg.Name, "linux-") && strings.HasSuffix(b.Pkg.Name, "-"+v)
		}
		good = good && mine
	}
	return good
}

// hideBrokenKernels nimmt kaputte Kernel aus /boot, damit das Startmenü den heilen anbietet. Sie liegen in der Sicherung.
func (d *debian) hideBrokenKernels() error {
	for _, k := range Kernels(d.root) {
		if k.OK() {
			continue
		}
		d.log("Ohne Internet lässt sich Kernel %s nicht ersetzen. Ich stelle auf einen älteren um.", k.Version)
		for _, f := range []string{k.Image, k.Initrd} {
			if f == "" {
				continue
			}
			if err := d.txn.Remove(f); err != nil {
				return err
			}
		}
		d.newKernel = true
	}
	return nil
}

// boots: Es gibt einen heilen Kernel, und das Startprogramm ist in Ordnung.
func (d *debian) boots() bool {
	good := false
	for _, k := range Kernels(d.root) {
		good = good || k.OK()
	}
	if dev := d.bootDisk(); good && dev != "" {
		_, _, _, faults, err := d.loaderState(dev)
		return err == nil && len(faults) == 0
	}
	return good
}

func (d *debian) sources() error {
	if d.apt != nil {
		return nil
	}
	have := map[string]bool{}
	for _, p := range d.pkgs {
		have[p.Name] = true
	}
	a, err := pkgrepo.OpenApt(d.Client, d.root, d.Arch, func(n string) bool { return have[n] || strings.HasPrefix(n, "linux-") })
	if err != nil {
		return fmt.Errorf("Paketquellen: %w", err)
	}
	for _, p := range a.Problems {
		d.log("Eine Paketquelle lasse ich aus: %v", p)
	}
	d.apt = a
	return nil
}

func (d *debian) replace(b Damage) (int, error) {
	p, err := d.apt.Find(b.Pkg.Name, b.Pkg.Version)
	if err != nil {
		return 0, err
	}
	want := map[string]bool{}
	for _, f := range b.Files {
		want[f] = true
	}
	pick := func(f string) bool { return want[f] }
	if b.Unknown || p.Version != b.Pkg.Version {
		pick = nil // ganzes Paket, und die Paketverwaltung muss davon erfahren
		d.redo = append(d.redo, p.Name+"="+p.Version)
	}
	file, err := p.Fetch(d.Client, d.cache)
	if err != nil {
		return 0, err
	}
	defer os.Remove(file)
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, n, err := Install(d.txn, f, pick)
	if err != nil {
		return n, err
	}
	if info.Name != p.Name || info.Version != p.Version {
		return n, fmt.Errorf("im Paket steckt %s %s statt %s", info.Name, info.Version, p.Version)
	}
	d.log("%s: %d Dateien ersetzt.", p.Name, n)
	return n, nil
}

// inside erledigt den Rest mit den Werkzeugen des Systems, die jetzt wieder laufen.
func (d *debian) inside(in *Inside) error {
	if out, err := in.Run(time.Minute, "/bin/sh", "-c", "exit 0"); err != nil {
		return fmt.Errorf("im reparierten System läuft noch kein Programm: %w\n%s", err, tail(out))
	}
	if err := d.txn.guard("/etc/ld.so.cache", "/var/cache/ldconfig/aux-cache"); err != nil {
		return err
	}
	if out, err := in.Run(5*time.Minute, "ldconfig"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	if err := d.forgetDropped(in); err != nil {
		return err
	}
	if len(d.redo) > 0 {
		if err := d.reinstall(in); err != nil {
			return err
		}
	}
	if err := d.kernelPackage(in); err != nil {
		return err
	}
	if err := d.bootFiles(in); err != nil {
		return err
	}
	return d.loader(in)
}

// reinstall lässt die Paketverwaltung Pakete neu einrichten, deren Eintrag nicht mehr stimmt.
func (d *debian) reinstall(in *Inside) error {
	d.log("Die Paketverwaltung trägt neu ein: %s.", strings.Join(d.redo, ", "))
	if err := d.aptFiles(); err != nil {
		return err
	}
	if out, err := in.Run(10*time.Minute, "dpkg", "--configure", "-a", "--force-confold"); err != nil {
		d.log("dpkg meldet: %s", tail(out))
	}
	if out, err := in.Run(10*time.Minute, "apt-get", "update"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	args := []string{"-y", "-o", "Dpkg::Options::=--force-confold", "-o", "Dpkg::Options::=--force-confmiss", "--allow-downgrades", "--reinstall", "install"}
	if out, err := in.Run(time.Hour, "apt-get", append(args, d.redo...)...); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	return nil
}

// aptFiles ersetzt Quellenlisten, die nur noch Müll enthalten.
func (d *debian) aptFiles() error {
	files, list := pkgrepo.BrokenAptFiles(d.root)
	for _, f := range files {
		d.log("%s war zerstört.", f)
		if err := d.txn.Remove(f); err != nil {
			return err
		}
	}
	if len(files) == 0 || list == "" {
		return nil
	}
	return d.txn.WriteFile("/etc/apt/sources.list.d/fpt-reparatur.list", strings.NewReader("# Von fpt angelegt, weil die Quellenliste zerstört war.\n"+list),
		func(tmp string) error { return os.Chmod(tmp, 0o644) })
}

// kernelPackage: Ist gar kein Kernel installiert, holt die Paketverwaltung den üblichen der Distribution.
func (d *debian) kernelPackage(in *Inside) error {
	for _, k := range Kernels(d.root) {
		if k.Image != "" && !strings.Contains(strings.Join(k.Faults, " "), "der Kernel") {
			return nil
		}
	}
	if err := d.sources(); err != nil {
		return err
	}
	name := ""
	for _, n := range []string{"linux-generic", "linux-image-generic", "linux-image-" + d.Arch} {
		if _, err := d.apt.Find(n, ""); err == nil {
			name = n
			break
		}
	}
	if name == "" {
		return errors.New("in den Paketquellen gibt es keinen Kernel für dieses System")
	}
	d.log("Es ist kein brauchbarer Kernel da. Ich installiere %s.", name)
	d.redo, d.newKernel = []string{name}, true
	return d.reinstall(in)
}

// bootFiles baut Treiberliste und Startarchiv für jeden Kernel neu, bei dem etwas fehlt.
func (d *debian) bootFiles(in *Inside) error {
	for _, k := range Kernels(d.root) {
		if k.OK() || k.Image == "" {
			continue
		}
		d.log("Kernel %s: Ich baue Treiberliste und Startarchiv neu.", k.Version)
		d.newKernel = true
		if err := d.txn.guard(depmodFiles(k.Modules)...); err != nil {
			return err
		}
		if out, err := in.Run(5*time.Minute, "depmod", "-a", k.Version); err != nil {
			return fmt.Errorf("%w\n%s", err, tail(out))
		}
		if err := d.txn.guard(initrdNames(k.Version)[0], "/var/lib/initramfs-tools/"+k.Version); err != nil {
			return err
		}
		if out, err := in.Run(20*time.Minute, "update-initramfs", "-c", "-k", k.Version); err != nil {
			return fmt.Errorf("%w\n%s", err, tail(out))
		}
	}
	return d.kernelLinks()
}

// depmodFiles sind die Listen, die depmod schreibt.
func depmodFiles(dir string) []string {
	var out []string
	for _, n := range []string{"dep", "dep.bin", "alias", "alias.bin", "softdep", "weakdep", "symbols", "symbols.bin", "builtin.bin", "builtin.alias.bin", "devname"} {
		out = append(out, dir+"/modules."+n)
	}
	return out
}

// kernelLinks stellt /boot/vmlinuz und /boot/initrd.img wieder her, falls sie ins Leere zeigen.
func (d *debian) kernelLinks() error {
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

// remains prüft am Ende alles noch einmal.
func (d *debian) remains() []string {
	var out []string
	pkgs, _, err := ReadDpkg(d.root)
	if err != nil {
		return []string{err.Error()}
	}
	for _, b := range VerifyDpkg(d.root, pkgs, nil) {
		if b.Unknown {
			out = append(out, b.Pkg.Name+": nicht prüfbar, die Prüfsummen fehlen")
		} else {
			out = append(out, fmt.Sprintf("%s: %d Dateien stimmen nicht, z. B. /%s", b.Pkg.Name, len(b.Files), b.Files[0]))
		}
	}
	good := false
	for _, k := range Kernels(d.root) {
		good = good || k.OK()
		if !k.OK() {
			out = append(out, "Kernel "+k.Version+": "+strings.Join(k.Faults, "; "))
		}
	}
	if !good {
		out = append(out, "es gibt noch keinen Kernel, der starten kann")
	}
	if dev := d.bootDisk(); dev != "" {
		_, _, _, faults, err := d.loaderState(dev)
		if err != nil {
			faults = append(faults, err.Error())
		}
		out = append(out, faults...)
	}
	if d.Mounted != nil {
		b, _ := readFile(d.root, "/etc/fstab")
		for _, f := range CheckFstab(b, d.Mounted.Idents(), d.Mounted.Vols.idents()) {
			out = append(out, "fstab: "+f.Text)
		}
	}
	return out
}

// tail kürzt die Ausgabe eines Programms auf das Ende, dort steht der Fehler.
func tail(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > 12 {
		l = l[len(l)-12:]
	}
	return strings.Join(l, "\n")
}
