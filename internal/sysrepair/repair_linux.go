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
	"github.com/flexit01/festplatten/internal/ui"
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

// family ist, was die Distributionen unterscheidet. Alles andere erledigt repair.
type family interface {
	list() (pkgs []*Installed, from string, err error) // installierte Pakete; from: benutzte Sicherung, leer: keine nötig
	restore(from string) error                         // Sicherung der Paketliste zurückspielen
	verify(pkgs []*Installed) []Damage
	open() error // Paketquellen laden, beim zweiten Mal nichts
	find(name, version string) (*pkgrepo.Package, error)
	ownsKernel(p *Installed, version string) bool // das Paket gehört zu genau diesem Kernel
	reinstall(in *Inside) error                   // redo von der Paketverwaltung neu eintragen lassen
	forget(in *Inside) error                      // entfernte Kernel austragen
	kernelNames() []string                        // Pakete, die einen Kernel mitbringen, das übliche zuerst
	initrd(in *Inside, k *Kernel) error
	bootDone(in *Inside) error // nach allen Startarchiven
	grub() grubNames
	grubEFI(in *Inside, esp string) error
	adopt(pkgs []*Installed)   // die Liste nach rebuild
	register(in *Inside) error // neue Paketdatenbank aus den Paketen in keep
	clean() (files []string)   // zwischengespeicherte Pakete, die jederzeit wieder zu laden sind
}

// linker sind Systeme, bei denen wichtige Befehle Verknüpfungen sind, die in keiner Dateiliste stehen. applets legt sie an.
type linker interface{ applets(in *Inside) error }

// guide findet Pakete, wo Abhängigkeiten nicht nach Paketen heißen. companions: was von selbst dazukommt.
type guide interface {
	provider(what string) *pkgrepo.Package
	companions(have []*pkgrepo.Package) []*pkgrepo.Package
}

// repair ist eine laufende Reparatur oder Untersuchung.
type repair struct {
	*Options
	fam   family
	root  string
	txn   *Txn
	cache string
	pkgs  []*Installed
	// newKernel: Ein Kernel oder Startarchiv ist neu, das Startmenü muss davon erfahren.
	newKernel bool
	dropped   []string // alte Kernel, die Platz machen mussten
	fresh     bool     // die Paketverwaltung hat selbst Dateien angelegt
	redo      []string // Pakete, die danach noch richtig eingetragen werden müssen
	traced    bool     // die Paketdatenbank ist weg, die Liste stammt aus den Protokollen
	piGuarded bool     // die Startpartition des Raspberry Pi ist gesichert
	keep      []string // geladene Pakete für die neue Datenbank
}

// newRepair erkennt die Distribution; nil: Diese Art kennt fpt nicht.
func newRepair(root string, o *Options) *repair {
	r := &repair{Options: o, root: root}
	switch Family(root) {
	case "debian":
		r.fam = &debian{repair: r}
	case "rpm":
		r.fam = &redhat{repair: r}
	case "pacman":
		if machineOf(o.Arch) == arm64 { // Arch Linux ARM ist ein eigenes Projekt mit anderen Quellen und Schlüsseln
			return nil
		}
		r.fam = &arch{repair: r}
	case "apk":
		r.fam = &alpine{repair: r}
	case "xbps":
		r.fam = &void{repair: r}
	default:
		return nil
	}
	return r
}

// Result sagt, was die Reparatur erreicht hat.
type Result struct {
	Backup  string   // Ordner mit den alten Dateien, leer: nichts geändert
	Files   int      // ersetzte Dateien
	Remains []string // was danach noch nicht stimmt; leer: alles in Ordnung
	Boots   bool     // starten sollte es trotzdem, auch wenn noch etwas offen ist
}

// ErrUnknownSystem: Diese Linux-Art kann fpt nicht reparieren.
var ErrUnknownSystem = errors.New("diese Linux-Art kann fpt noch nicht reparieren")

// Repair bringt Programme, Kernel und Startarchiv in Ordnung. Das System muss unter root ganz eingehängt sein, samt
// /boot. Ein Fehler heißt: abgebrochen, der Stand bis dahin lässt sich mit Undo zurücknehmen.
func Repair(root string, o Options) (*Result, error) {
	if o.Client == nil {
		o.Client = distro.NewClient()
	}
	if _, ok := sealed(root); ok {
		return nil, ErrSealed
	}
	d := newRepair(root, &o)
	if d == nil {
		return nil, ErrUnknownSystem
	}
	if err := checkMachine(root, o.Arch); err != nil {
		return nil, err
	}
	if err := checkPiAge(root); err != nil {
		return nil, err
	}
	if err := fixClock(&o, time.Now(), setClock); err != nil {
		return nil, err
	}
	pkgs, from, err := d.fam.list()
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
	if from != "" {
		o.log("Die Liste der installierten Pakete war zerstört. Ich nehme die Sicherung %s.", from)
		if err := d.fam.restore(from); err != nil {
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
	if d.Mounted != nil {
		err = in.links("/dev", d.Mounted.Vols)
	}
	if err == nil {
		err = d.inside(in)
	}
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

// packages ersetzt alle beschädigten Dateien aus Originalpaketen, ohne ein Programm des Systems zu benutzen.
func (d *repair) packages() (int, error) {
	if d.traced {
		return d.rebuild()
	}
	keep := d.pkgs[:0:0]
	for _, p := range d.pkgs {
		if !d.isDropped(p) {
			keep = append(keep, p)
		}
	}
	bad := d.fam.verify(keep)
	if len(bad) == 0 {
		d.log("Alle Programmdateien stimmen.")
		return 0, nil
	}
	sort.SliceStable(bad, func(i, j int) bool {
		a, b := damageOrder(bad[i].Pkg.Name), damageOrder(bad[j].Pkg.Name)
		return a < b || a == b && bad[i].Pkg.Name < bad[j].Pkg.Name
	})
	d.log("In %d Paketen sind Dateien beschädigt oder weg. Ich hole die Originale.", len(bad))
	if err := d.fam.open(); err != nil {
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
func (d *repair) useOlderKernel(bad []Damage) bool {
	good, broken := false, []string{}
	for _, k := range d.kernels() {
		if good = good || k.OK(); !k.OK() {
			broken = append(broken, k.Version)
		}
	}
	for _, b := range bad {
		mine := false
		for _, v := range broken {
			mine = mine || d.fam.ownsKernel(b.Pkg, v)
		}
		good = good && mine
	}
	return good
}

// hideBrokenKernels nimmt kaputte Kernel aus /boot, damit das Startmenü den heilen anbietet. Sie liegen in der Sicherung.
func (d *repair) hideBrokenKernels() error {
	for _, k := range d.kernels() {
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
func (d *repair) boots() bool {
	good := false
	for _, k := range d.kernels() {
		good = good || k.OK()
	}
	if good && d.isPi() {
		return len(d.piFaults()) == 0
	}
	if dev := d.bootDisk(); good && dev != "" {
		_, _, _, faults, err := d.loaderState(dev)
		return err == nil && len(faults) == 0
	}
	return good
}

func (d *repair) replace(b Damage) (int, error) {
	p, err := d.fam.find(b.Pkg.Name, b.Pkg.Version)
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
	moved := readDiversions(d.root)
	d.txn.Where = func(p string) string { return moved.path(b.Pkg.Name, p) }
	info, n, err := Install(d.txn, f, pick)
	d.txn.Where = nil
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
func (d *repair) inside(in *Inside) error {
	if a, ok := d.fam.(linker); ok {
		if err := a.applets(in); err != nil {
			return err
		}
	}
	if out, err := in.Run(time.Minute, "/bin/sh", "-c", "exit 0"); err != nil {
		return fmt.Errorf("im reparierten System läuft noch kein Programm: %w\n%s", err, tail(out))
	}
	if err := d.txn.guard("/etc/ld.so.cache", "/var/cache/ldconfig/aux-cache"); err != nil {
		return err
	}
	if len(glob(d.root, "/lib", "ld-musl-*")) == 0 { // musl sucht Bibliotheken ohne Liste
		if out, err := in.Run(5*time.Minute, "ldconfig"); err != nil {
			return fmt.Errorf("%w\n%s", err, tail(out))
		}
	}
	forget := d.fam.forget
	if d.traced {
		forget = d.fam.register
		d.log("Ich lege die Paketdatenbank neu an.")
	}
	if err := forget(in); err != nil {
		return err
	}
	if len(d.redo) > 0 {
		if err := d.fam.reinstall(in); err != nil {
			return err
		}
	}
	if err := d.kernelImages(); err != nil {
		return err
	}
	if err := d.kernelPackage(in); err != nil {
		return err
	}
	if err := d.bootFiles(in); err != nil {
		return err
	}
	if err := d.loader(in); err != nil {
		return err
	}
	return d.relabel(in)
}

// kernelPackage: Ist gar kein Kernel installiert, holt die Paketverwaltung den üblichen der Distribution.
func (d *repair) kernelPackage(in *Inside) error {
	for _, k := range d.kernels() {
		if !k.noImage {
			return nil
		}
	}
	if err := d.fam.open(); err != nil {
		return err
	}
	var names []string
	for _, group := range d.fam.kernelNames() {
		for _, n := range strings.Fields(group) {
			if _, err := d.fam.find(n, ""); err == nil {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			break
		}
	}
	if len(names) == 0 {
		return errors.New("in den Paketquellen gibt es keinen Kernel für dieses System")
	}
	d.log("Es ist kein brauchbarer Kernel da. Ich installiere %s.", strings.Join(names, ", "))
	d.redo, d.newKernel = names, true
	if err := d.fam.reinstall(in); err != nil {
		return err
	}
	return d.kernelImages()
}

// bootFiles baut Treiberliste und Startarchiv für jeden Kernel neu, bei dem etwas fehlt.
func (d *repair) bootFiles(in *Inside) error {
	for _, k := range d.kernels() {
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
		if err := d.fam.initrd(in, k); err != nil {
			return err
		}
	}
	return d.fam.bootDone(in)
}

// depmodFiles sind die Listen, die depmod schreibt.
func depmodFiles(dir string) []string {
	var out []string
	for _, n := range []string{"dep", "dep.bin", "alias", "alias.bin", "softdep", "weakdep", "symbols", "symbols.bin", "builtin.bin", "builtin.alias.bin", "devname"} {
		out = append(out, dir+"/modules."+n)
	}
	return out
}

// remains prüft am Ende alles noch einmal.
func (d *repair) remains() []string {
	return append(d.packageFaults(), d.bootFaults()...)
}

func (d *repair) packageFaults() []string {
	var out []string
	pkgs, _, err := d.fam.list()
	if err != nil {
		return []string{err.Error()}
	}
	if d.traced {
		return []string{ui.Tf("die Liste der installierten Pakete ist zerstört, aus den Protokollen sind noch %d Pakete bekannt", len(pkgs))}
	}
	for _, b := range d.fam.verify(pkgs) {
		if b.Unknown {
			out = append(out, ui.Tf("%s: nicht prüfbar, die Prüfsummen fehlen", b.Pkg.Name))
		} else {
			out = append(out, ui.Tf("%s: %d Dateien stimmen nicht, z. B. /%s", b.Pkg.Name, len(b.Files), b.Files[0]))
		}
	}
	return out
}

func (d *repair) bootFaults() []string {
	var out []string
	good := false
	for _, k := range d.kernels() {
		good = good || k.OK()
		if !k.OK() {
			out = append(out, "Kernel "+k.Version+": "+strings.Join(k.Faults, "; "))
		} else if src := d.original(k); src != "" && !sameContent(d.root, src, k.Image) {
			out = append(out, ui.Tf("Kernel %s: die Datei in /boot ist nicht mehr das Original", k.Version))
		}
	}
	if !good {
		out = append(out, ui.T("es gibt noch keinen Kernel, der starten kann"))
	}
	if d.isPi() {
		out = append(out, d.piFaults()...)
	} else if dev := d.bootDisk(); dev != "" {
		_, _, _, faults, err := d.loaderState(dev)
		if err != nil {
			faults = append(faults, err.Error())
		}
		out = append(out, faults...)
	}
	out = append(out, d.blsFaults()...)
	if _, ok := d.fam.(linker); ok {
		out = append(out, d.initFaults()...)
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

// kernels sind alle Kernel des Systems. Übrig gebliebene Ordner mit einzelnen Treibern, zu denen kein Paket gehört, zählen nicht.
func (d *repair) kernels() []*Kernel {
	var out []*Kernel
	for _, k := range Kernels(d.root) {
		keep := k.Image != ""
		for _, p := range d.pkgs {
			keep = keep || d.fam.ownsKernel(p, k.Version)
		}
		if keep {
			out = append(out, k)
		}
	}
	return out
}

// original ist der Kernel, wie ihn das Paket mitbringt. Fedora, openSUSE und Arch legen ihn zu den Modulen, in /boot liegt
// nur eine Kopie. Debian hat ihn nur in /boot, dort ist das Ergebnis leer.
func (d *repair) original(k *Kernel) string {
	for _, p := range glob(d.root, k.Modules, "vmlinuz") {
		if full, err := pkgrepo.Rooted(d.root, p); err == nil && checkImage(full) == nil {
			return p
		}
	}
	return ""
}

func sameContent(root, a, b string) bool {
	x, err1 := readFile(root, a)
	y, err2 := readFile(root, b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// kernelImages bringt die Kopien in /boot auf den Stand der Originale.
func (d *repair) kernelImages() error {
	for _, k := range d.kernels() {
		src := d.original(k)
		if src == "" || k.Image != "" && sameContent(d.root, src, k.Image) {
			continue
		}
		dst := k.Image
		if dst == "" {
			dst = "/boot/vmlinuz-" + k.name
		}
		d.log("Kernel %s: Ich lege ihn wieder nach /boot.", k.Version)
		d.newKernel = true
		for _, f := range [][2]string{{src, dst}, {k.Modules + "/.vmlinuz.hmac", "/boot/.vmlinuz-" + k.Version + ".hmac"},
			{k.Modules + "/config", "/boot/config-" + k.Version}, {k.Modules + "/System.map", "/boot/System.map-" + k.Version}} {
			b, err := readFile(d.root, f[0])
			if err != nil && f[0] != src {
				continue
			}
			if err != nil {
				return err
			}
			if err := d.txn.WriteFile(f[1], bytes.NewReader(b), func(tmp string) error { return os.Chmod(tmp, 0o600|0o111*bit(f[0] == src)|0o044*bit(f[0] == src)) }); err != nil {
				return err
			}
		}
	}
	return nil
}

func bit(b bool) os.FileMode {
	if b {
		return 1
	}
	return 0
}
