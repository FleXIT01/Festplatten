package sysrepair

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Alpine startet über das BIOS mit EXTLINUX statt GRUB: Der Startbereich des Laufwerks sucht die aktive Partition, deren
// Anfang lädt ldlinux.sys aus /boot, und das liest /boot/extlinux.conf.

const (
	extConf   = "/boot/extlinux.conf"
	extSource = "/etc/update-extlinux.conf"
	extDir    = "/usr/share/syslinux"
)

func (d *repair) usesExtlinux(l Layout) bool {
	if _, ok := d.fam.(*alpine); !ok || l.ESP != "" || l.hasGrub() || len(glob(d.root, "/boot/grub", "i386-pc")) > 0 {
		return false
	}
	return d.installed("syslinux") || len(glob(d.root, "/boot", "ldlinux.sys")) > 0 || len(glob(d.root, "/boot", "extlinux.conf")) > 0
}

// extBoot ist der Startbereich, der zur Partitionstabelle gehört.
func (d *repair) extBoot(l Layout) []byte {
	n := "mbr.bin"
	if l.Table == "gpt" {
		n = "gptmbr.bin"
	}
	b, err := readFile(d.root, extDir+"/"+n)
	if err != nil || len(b) == 0 || len(b) > 440 {
		return nil
	}
	return b
}

func (d *repair) extlinuxFaults(l Layout) []string {
	var out []string
	if b := d.extBoot(l); b != nil && !bytes.HasPrefix(l.BootCode, b) {
		out = append(out, ui.T("im Startbereich des Laufwerks fehlt EXTLINUX"))
	}
	bad := 0
	for _, f := range append(glob(d.root, "/boot", "*.c32"), "/boot/ldlinux.c32") {
		a, err := readFile(d.root, extDir+"/"+path.Base(f))
		if err != nil {
			continue
		}
		if b, err := readFile(d.root, f); err != nil || !bytes.Equal(a, b) {
			bad++
		}
	}
	if b, err := readFile(d.root, "/boot/ldlinux.sys"); err != nil || !bytes.Contains(b, []byte("SYSLINUX")) {
		bad++
	}
	if bad > 0 {
		out = append(out, ui.Tf("%d Teile von EXTLINUX unter /boot fehlen oder sind beschädigt", bad))
	}
	return append(out, d.extMenu()...)
}

// extMenu prüft, ob alles da ist, worauf das Startmenü zeigt.
func (d *repair) extMenu() []string {
	b, err := readFile(d.root, extConf)
	if err != nil || !isText(b) {
		return []string{ui.T("das Startmenü (extlinux.conf) fehlt oder ist beschädigt")}
	}
	var out []string
	kernels, roots := 0, []string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch strings.ToUpper(f[0]) {
		case "LINUX", "KERNEL":
			if strings.HasSuffix(f[1], ".c32") {
				continue
			}
			kernels++
		case "APPEND":
			for _, o := range f[1:] {
				if strings.HasPrefix(o, "root=") {
					roots = append(roots, strings.TrimPrefix(o, "root="))
				}
			}
			continue
		case "INITRD":
		default:
			continue
		}
		for _, p := range strings.Split(f[1], ",") {
			if p = path.Join("/boot", strings.TrimPrefix(p, "/boot")); !d.hasFile(p) {
				out = append(out, ui.Tf("das Startmenü zeigt auf %s, das es nicht gibt", p))
			}
		}
	}
	if kernels == 0 {
		out = append(out, ui.T("im Startmenü steht kein Kernel"))
	} else if !d.extRootOK(roots) {
		out = append(out, ui.T("das Startmenü nennt dem Kernel nicht das richtige System"))
	}
	return out
}

func (d *repair) hasFile(p string) bool {
	full, err := pkgrepo.Rooted(d.root, p)
	if err != nil {
		return false
	}
	st, err := os.Stat(full)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func (d *repair) fixExtlinux(in *Inside, dev string, l Layout) error {
	if len(glob(d.root, extDir, "*mbr.bin")) == 0 {
		d.redo = []string{"syslinux"}
		if err := d.fam.reinstall(in); err != nil {
			return err
		}
	}
	d.log("Ich installiere EXTLINUX für den Start über das BIOS neu.")
	if err := d.extSettings(); err != nil {
		return err
	}
	// EXTLINUX macht seine Datei unveränderlich. So ließe sie sich weder sichern noch zurückspielen.
	unlock := func() {
		if d.hasFile("/boot/ldlinux.sys") {
			_, _ = in.Run(time.Minute, "chattr", "-i", "/boot/ldlinux.sys")
		}
	}
	unlock()
	files := []string{"/boot/ldlinux.sys", "/boot/ldlinux.c32", extConf}
	for _, f := range glob(d.root, extDir, "*.c32") {
		files = append(files, "/boot/"+path.Base(f))
	}
	if err := d.txn.guard(files...); err != nil {
		return err
	}
	at, err := d.bootStart(dev)
	if err != nil {
		return err
	}
	if err := d.txn.guardArea(dev, Area{at, 1024}); err != nil { // hierhin schreibt EXTLINUX seinen Lader
		return err
	}
	if err := d.txn.guardArea(dev, Area{0, 440}); err != nil {
		return err
	}
	if out, err := in.Run(5*time.Minute, "extlinux", "--install", "/boot"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	unlock()
	if out, err := in.Run(5*time.Minute, "update-extlinux"); err != nil {
		return fmt.Errorf("%w\n%s", err, tail(out))
	}
	b := d.extBoot(l)
	if b == nil {
		return fmt.Errorf("%s: kein Startbereich darin", extDir)
	}
	f, err := os.OpenFile(dev, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(append(b, make([]byte, 440-len(b))...), 0)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// bootStart: wo auf dem Laufwerk die Partition mit /boot beginnt.
func (d *repair) bootStart(dev string) (int64, error) {
	v, _ := d.bootVolume()
	f, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return 0, err
	}
	defer f.Close()
	t, err := part.Read(f)
	if err != nil {
		return 0, err
	}
	for _, p := range t.Partitions {
		if v != nil && p.Index == v.Part {
			return int64(p.StartLBA) * int64(f.SectorSize()), nil
		}
	}
	return 0, fmt.Errorf("%s: die Partition mit /boot steht nicht in der Partitionstabelle", dev)
}

var (
	extRootLine = regexp.MustCompile(`(?m)^root=.*$`)
	extOptsLine = regexp.MustCompile(`(?m)^default_kernel_opts=(.*)$`)
)

// extRoot liest root= aus den Einstellungen für update-extlinux, false: nichts eingetragen.
func extRoot(b []byte) (string, bool) {
	v := strings.Trim(strings.TrimPrefix(extRootLine.FindString(string(b)), "root="), "\"' \t\r")
	return v, v != ""
}

// wrongRoot: Die Angabe meint sicher ein anderes Dateisystem. Gerätenamen sind von hier aus nicht zu beurteilen.
func (d *repair) wrongRoot(spec string) bool {
	if d.Mounted == nil || d.Mounted.Where["/"] == nil || strings.HasPrefix(spec, "/dev/") && !strings.HasPrefix(spec, "/dev/disk/by-uuid/") {
		return false
	}
	match, known := d.Mounted.Where["/"].Ident.Is(spec)
	return known && !match
}

// extRootOK: Mindestens ein Eintrag im Startmenü führt zu diesem System. Die anderen dürfen zu weiteren Systemen gehören.
func (d *repair) extRootOK(roots []string) bool {
	for _, r := range roots {
		if !d.wrongRoot(r) {
			return true
		}
	}
	return false
}

// extSettings: Aus dieser Datei baut update-extlinux das Startmenü.
func (d *repair) extSettings() error {
	a, ok := d.fam.(*alpine)
	if !ok || d.Mounted == nil || d.Mounted.Where["/"] == nil {
		return nil
	}
	root := "root=UUID=" + d.Mounted.Where["/"].UUID
	b, err := readFile(d.root, extSource)
	if err != nil || !isText(b) {
		b = nil
	}
	// Ohne root= trägt update-extlinux den Gerätenamen ein, den das System im Rettungssystem hat. So steht es auch in der
	// Vorlage aus dem Paket. Am eigenen Rechner heißt es anders, und der Kernel findet es nicht.
	if old, ok := extRoot(b); ok && !d.wrongRoot(old) {
		return nil
	} else if ok {
		d.log("%s zeigt auf das falsche System. Ich berichtige das.", extSource)
		s := extRootLine.ReplaceAllString(string(b), root)
		return d.txn.WriteFile(extSource, strings.NewReader(s), func(tmp string) error { return os.Chmod(tmp, 0o644) })
	} else if o := extOptsLine.FindSubmatch(b); o != nil && strings.Trim(string(o[1]), "\"' \t\r") != "quiet" { // eigene Einstellungen bleiben
		d.log("In %s fehlt, wo das System liegt. Ich trage es ein.", extSource)
		s := strings.TrimRight(extRootLine.ReplaceAllString(string(b), ""), "\n") + "\n" + root + "\n"
		return d.txn.WriteFile(extSource, strings.NewReader(s), func(tmp string) error { return os.Chmod(tmp, 0o644) })
	}
	mods, opts, _ := strings.Cut(a.bootOptions(), " ")
	kind := "lts"
	for _, n := range d.fam.kernelNames() {
		kind = strings.TrimPrefix(n, "linux-")
		break
	}
	d.log("%s war zerstört. Ich lege sie neu an.", extSource)
	s := "# Von fpt neu angelegt, weil die alte Datei zerstört war.\noverwrite=1\nvesa_menu=0\ndefault_kernel_opts=\"" + opts + "\"\n" + mods + "\n" + root +
		"\nverbose=0\nhidden=1\ntimeout=3\ndefault=" + kind + "\nserial_port=\nserial_baud=115200\nxen_opts=dom0_mem=384M\npassword=''\n"
	return d.txn.WriteFile(extSource, strings.NewReader(s), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}
