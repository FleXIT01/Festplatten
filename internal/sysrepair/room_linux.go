package sysrepair

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Ein volles /boot ist einer der häufigsten Gründe, warum ein Linux nach einem Update nicht mehr startet: Das Startarchiv
// des neuen Kernels passt nicht mehr hinein und bleibt halb geschrieben liegen.

const (
	bootLow  = 20 << 20 // darunter gelten die Laufwerke als voll
	rootLow  = 100 << 20
	rootRoom = 500 << 20 // so viel braucht eine große Reparatur
)

// bootNeed ist der Platz, den ein neues Startarchiv samt Kernel in /boot braucht.
func bootNeed(root string, ks []*Kernel) int64 {
	size := func(p string) int64 {
		if full, err := pkgrepo.Rooted(root, p); err == nil && p != "" {
			if st, err := os.Stat(full); err == nil {
				return st.Size()
			}
		}
		return 0
	}
	need, broken := int64(0), false
	for _, k := range ks {
		broken = broken || !k.OK()
		if n := (size(k.Image) + size(k.Initrd)) * 13 / 10; n > need {
			need = n
		}
	}
	if !broken {
		return bootLow
	}
	if need == 0 {
		need = 150 << 20
	}
	return need
}

func freeSpace(root, dir string) (int64, error) {
	full, err := pkgrepo.Rooted(root, dir)
	if err != nil {
		return 0, err
	}
	var s syscall.Statfs_t
	if err := syscall.Statfs(full, &s); err != nil {
		return 0, err
	}
	return int64(s.Bavail) * int64(s.Bsize), nil
}

// makeRoom schafft Platz, bevor irgendetwas geschrieben wird. Alles Entfernte liegt in der Sicherung.
func (d *repair) makeRoom() error {
	if free, err := freeSpace(d.root, "/"); err == nil && free < rootRoom {
		n := 0
		for _, f := range d.fam.clean() { // jederzeit wieder zu laden, eine Sicherung kostete nur Platz
			if full, err := pkgrepo.Rooted(d.root, f); err == nil && os.Remove(full) == nil {
				n++
			}
		}
		if n > 0 {
			d.log("Auf dem Systemlaufwerk war kaum Platz. Ich habe %d zwischengespeicherte Pakete gelöscht.", n)
		}
	}
	for _, pat := range []string{"*.new", "*.dpkg-new", "*.dpkg-tmp", "*.dpkg-bak", "*.old-dkms"} { // Reste abgebrochener Updates
		for _, f := range glob(d.root, "/boot", pat) {
			if err := d.txn.Remove(f); err != nil {
				return err
			}
		}
	}
	if d.Mounted == nil || d.Mounted.Where["/boot"] == nil {
		return nil
	}
	ks := d.kernels()
	need := bootNeed(d.root, ks)
	for _, last := range []bool{false, true} {
		for i := len(ks) - 1; i > 0; i-- {
			free, err := freeSpace(d.root, "/boot")
			if err != nil {
				return err
			}
			if free >= need {
				return nil
			}
			if !last && !spare(ks, i) { // der einzige heile Kernel geht erst, wenn der Platz sonst nicht reicht
				continue
			}
			d.log("/boot ist voll. Ich entferne den alten Kernel %s.", ks[i].Version)
			if err := d.dropKernel(ks[i]); err != nil {
				return err
			}
			ks = append(ks[:i:i], ks[i+1:]...)
		}
	}
	return nil
}

// spare: Der neueste Kernel bleibt immer, und wenn es einen heilen gibt, auch der neueste davon.
func spare(ks []*Kernel, i int) bool {
	if !ks[i].OK() {
		return true
	}
	for _, k := range ks[:i] {
		if k.OK() {
			return true
		}
	}
	return false
}

func (d *repair) dropKernel(k *Kernel) error {
	files := append(initrdNames(k.Version), "/boot/vmlinuz-"+k.name, "/boot/initramfs-"+k.name+".img", "/boot/initramfs-"+k.name+"-fallback.img", "/boot/vmlinuz-"+k.Version, "/boot/System.map-"+k.Version, "/boot/config-"+k.Version, "/boot/abi-"+k.Version)
	for _, f := range files {
		if err := d.txn.Remove(f); err != nil {
			return err
		}
	}
	d.dropped = append(d.dropped, k.Version)
	d.newKernel = true
	full, err := pkgrepo.Rooted(d.root, k.Modules)
	if err != nil {
		return err
	}
	var mods []string
	err = filepath.Walk(full, func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() {
			mods = append(mods, k.Modules+strings.TrimPrefix(p, full))
		}
		if os.IsNotExist(err) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, m := range mods {
		if err := d.txn.Remove(m); err != nil {
			return err
		}
	}
	return nil
}

// isDropped: Das Paket gehört zu einem Kernel, der gerade entfernt wurde.
func (d *repair) isDropped(p *Installed) bool {
	for _, v := range d.dropped {
		if d.fam.ownsKernel(p, v) {
			return true
		}
	}
	return false
}

// guardPackage sichert alles, was laut Dateiliste zu einem Paket gehört, samt den Ordnern.
func (d *debian) guardPackage(pkg string) error {
	for _, pat := range []string{pkg + ".list", pkg + ":*.list"} {
		for _, l := range glob(d.root, "/var/lib/dpkg/info", pat) {
			b, err := readFile(d.root, l)
			if err != nil {
				return err
			}
			if err := d.guardFiles(strings.Split(string(b), "\n")); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *repair) guardFiles(files []string) error {
	var dirs []string
	for _, f := range files {
		if f = path.Clean("/" + f); f == "/" {
			continue
		}
		dir, err := pkgrepo.Rooted(d.root, path.Dir(f))
		if err != nil {
			return err
		}
		st, err := os.Lstat(filepath.Join(dir, path.Base(f)))
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return err
		case st.IsDir():
			dirs = append(dirs, f)
		default:
			if err := d.txn.guardOne(f); err != nil {
				return err
			}
		}
	}
	// Zurückgenommen wird von hinten: Die obersten Ordner müssen deshalb zuletzt in die Liste.
	sort.Slice(dirs, func(i, j int) bool { return dirs[i] > dirs[j] })
	for _, f := range dirs {
		if err := d.txn.keepDir(f); err != nil {
			return err
		}
	}
	return nil
}

// forget trägt entfernte Kernel auch in der Paketverwaltung aus.
func (d *debian) forget(in *Inside) error {
	var pkgs []string
	for _, p := range d.pkgs {
		if d.isDropped(p) && (strings.HasPrefix(p.Name, "linux-image") || strings.HasPrefix(p.Name, "linux-modules")) {
			pkgs = append(pkgs, p.Name)
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	guard := []string{"/var/lib/dpkg/status", "/var/lib/dpkg/status-old"}
	for _, p := range pkgs {
		for _, pat := range []string{p + ".*", p + ":*.*"} {
			guard = append(guard, glob(d.root, "/var/lib/dpkg/info", pat)...)
		}
	}
	for _, v := range d.dropped { // legt das Startarchiv-Werkzeug daneben ab
		guard = append(guard, path.Join("/var/lib/initramfs-tools", v))
	}
	for _, pat := range []string{"vmlinuz*", "initrd.img*"} { // die Verknüpfungen auf den Standard-Kernel
		guard = append(guard, glob(d.root, "/boot", pat)...)
		guard = append(guard, glob(d.root, "/", pat)...)
	}
	for _, v := range d.dropped {
		guard = append(guard, glob(d.root, "/var/lib/dpkg/triggers", "*"+v)...)
	}
	if err := d.txn.guard(guard...); err != nil {
		return err
	}
	for _, p := range pkgs {
		if err := d.guardPackage(p); err != nil {
			return err
		}
	}
	if err := d.txn.guardTree("/boot/grub"); err != nil { // manche Pakete bauen beim Entfernen das Startmenü neu
		return err
	}
	// Das Startmenü baut fpt danach selbst, und zwar erst, wenn GRUB wieder heil ist.
	if out, err := in.Run(10*time.Minute, "dpkg", append([]string{"--purge", "--force-depends", "--no-triggers"}, pkgs...)...); err != nil {
		d.log("dpkg meldet: %s", tail(out)) // ob es am Ende stimmt, zeigt die Prüfung
	}
	return nil
}
