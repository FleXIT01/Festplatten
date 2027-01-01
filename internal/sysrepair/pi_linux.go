package sysrepair

import (
	"bytes"
	"errors"
	"os"
	"path"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Ein Raspberry Pi hat weder BIOS noch GRUB. Er liest alles von einer FAT-Partition: seine Firmware, eine Kopie des
// Kernels und des Startarchivs, config.txt und cmdline.txt. Die Originale dazu liegen im System.

const (
	piBoot     = "/boot/firmware"
	piFirmware = "/usr/lib/raspi-firmware"
	piMarker   = piBoot + "/.firmware_revision" // von rpi-update: Vorabversion, zu der es kein Paket gibt
)

// errOldPi: Bis Version 11 lag alles anders, und die Pakete dafür gibt es nicht mehr lange.
var errOldPi = errors.New("dieses Raspberry Pi OS ist zu alt für die Reparatur (sie geht ab Version 12). Zuerst die Daten retten und dann neu installieren")

// isPiOS: Auf root liegt ein Raspberry Pi OS.
func isPiOS(root string) bool {
	for _, p := range []string{"/etc/rpi-issue", "/etc/default/raspi-firmware"} {
		if exists(root, p) {
			return true
		}
	}
	return len(glob(root, "/etc/apt/sources.list.d", "raspi.*"))+len(glob(root, "/usr/lib/modules", "*-rpi-*")) > 0
}

func exists(root, p string) bool {
	full, err := pkgrepo.Rooted(root, p)
	if err == nil {
		_, err = os.Stat(full)
	}
	return err == nil
}

func checkPiAge(root string) error {
	if isPiOS(root) && exists(root, "/var/lib/dpkg/info/raspberrypi-kernel.list") && !exists(root, piFirmware) {
		return errOldPi
	}
	return nil
}

func (d *repair) isPi() bool { return machineOf(d.Arch) == arm64 && isRaspberry(d.root) }

// isRaspberry: Auf root liegt ein System für den Raspberry Pi, Raspberry Pi OS oder Ubuntu.
func isRaspberry(root string) bool { return isPiOS(root) || isPiUbuntu(root) }

// piLabel ist der Name, unter dem das System seine Startpartition sucht. Leer: kein Raspberry Pi.
func piLabel(root string) string {
	switch {
	case isPiOS(root):
		return "bootfs"
	case isPiUbuntu(root):
		return "system-boot"
	}
	return ""
}

// guessPi findet die Startpartition eines Raspberry Pi: die einzige mit FAT auf demselben Laufwerk, oder die einzige mit
// config.txt darauf.
func (m *Mounted) guessPi() (*Volume, error) {
	var fat, sure []*Volume
	for _, v := range m.Vols {
		if v.Disk != m.Where["/"].Disk || !strings.HasPrefix(v.Type, "FAT") {
			continue
		}
		fat = append(fat, v)
		err := withMounted(v, "", func(dir string) error {
			if exists(dir, "/config.txt") || exists(dir, "/overlays") || exists(dir, piCurrent) {
				sure = append(sure, v)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	switch {
	case len(sure) == 1:
		return sure[0], nil
	case len(fat) == 1:
		return fat[0], nil
	}
	return nil, nil
}

// piCopy ist eine Datei der Startpartition und ihr Original im System.
type piCopy struct{ dst, src string }

// piNames: So heißen Kernel und Startarchiv auf der Startpartition. Ein Pi 5 nimmt zuerst die Dateien mit _2712.
func piNames(version string) (kernel, initrd string) {
	i := strings.LastIndex(version, "-rpi-")
	if i < 0 {
		return "", ""
	}
	var n string
	switch f := version[i+5:]; f {
	case "v8":
		n = "8"
	case "v8-rt":
		n = "8_rt"
	case "2712":
		n = "_2712"
	default:
		return "", ""
	}
	return "kernel" + n + ".img", "initramfs" + n
}

// piCopies ist alles, was auf der Startpartition liegen muss.
func (d *repair) piCopies() []piCopy {
	if isPiUbuntu(d.root) {
		return d.ubuntuCopies()
	}
	var out []piCopy
	for _, f := range glob(d.root, piFirmware, "*") {
		out = append(out, piCopy{piBoot + "/" + path.Base(f), f})
	}
	conf, _ := readFile(d.root, "/etc/default/raspi-firmware")
	own := func(key string) bool { // der Nutzer kümmert sich selbst darum
		for _, l := range strings.Split(string(conf), "\n") {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, key+"=") && strings.Trim(l[len(key)+1:], `"'`) != "auto" {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for _, k := range d.kernels() { // der neueste zuerst
		kernel, initrd := piNames(k.Version)
		if kernel == "" || seen[kernel] || own("KERNEL") {
			continue
		}
		seen[kernel] = true
		lib := "/usr/lib/linux-image-" + k.Version
		for _, f := range glob(d.root, lib+"/broadcom", "bcm27*.dtb") {
			out = append(out, piCopy{piBoot + "/" + path.Base(f), f})
		}
		for _, f := range append(glob(d.root, lib+"/overlays", "*.dtb*"), glob(d.root, lib+"/overlays", "README")...) {
			out = append(out, piCopy{piBoot + "/overlays/" + path.Base(f), f})
		}
		out = append(out, piCopy{piBoot + "/" + kernel, k.Image})
		if k.Initrd != "" && !own("INITRAMFS") {
			out = append(out, piCopy{piBoot + "/" + initrd, k.Initrd})
		}
	}
	return firstCopies(out) // Beide Kernel bringen dieselben Gerätebeschreibungen mit. Es zählt die des ersten.
}

// firstCopies behält je Ziel das erste Original.
func firstCopies(out []piCopy) []piCopy {
	first := map[string]bool{}
	n := 0
	for _, c := range out {
		if c.src != "" && !first[c.dst] {
			first[c.dst] = true
			out[n] = c
			n++
		}
	}
	return out[:n]
}

// piStale sind die Dateien der Startpartition, die fehlen oder nicht stimmen.
func (d *repair) piStale() []piCopy {
	all := d.piCopies()
	same := func(c piCopy) bool { return sameContent(d.root, c.src, c.dst) }
	if exists(d.root, piMarker) {
		same = func(c piCopy) bool {
			full, err := pkgrepo.Rooted(d.root, c.dst)
			if err != nil {
				return false
			}
			switch b := path.Base(c.dst); {
			case strings.HasPrefix(b, "kernel"):
				return checkImage(full) == nil
			case strings.HasPrefix(b, "initramfs"):
				return true // gehört zu einem Kernel, den kein Paket kennt
			}
			st, err := os.Stat(full)
			return err == nil && st.Size() > 0
		}
	}
	var out []piCopy
	for _, c := range all {
		if !same(c) {
			out = append(out, c)
		}
	}
	if d.ubuntuState() {
		out = append([]piCopy{{dst: d.piDir() + "/state"}}, out...)
	}
	return out
}

// piConfig ist die config.txt, wie sie Raspberry Pi OS ausliefert, ohne Kommentare.
const piConfig = `# Von fpt neu angelegt, weil die alte Datei fehlte oder zerstört war.
dtparam=audio=on
camera_auto_detect=1
display_auto_detect=1
auto_initramfs=1
dtoverlay=vc4-kms-v3d
max_framebuffers=2
disable_fw_kms_setup=1
arm_64bit=1
disable_overscan=1
arm_boost=1

[cm4]
otg_mode=1

[cm5]
dtoverlay=dwc2,dr_mode=host

[all]
`

// piCmdline prüft die Startzeile des Kernels. fixed ist die richtige, wenn sie nicht stimmt.
func piCmdline(b []byte, root Ident) (fixed, fault string) {
	spec := "PARTUUID=" + root.PartUUID
	if root.PartUUID == "" {
		spec = "UUID=" + root.UUID
	}
	line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0]) // weiter liest der Pi nicht
	if !isText(b) || line == "" {
		typ, _, _ := kernelFS(root.Type)
		return "console=serial0,115200 console=tty1 root=" + spec + " rootfstype=" + typ + " fsck.repair=yes rootwait\n", ui.Tf("%s fehlt oder ist zerstört", "cmdline.txt")
	}
	words := strings.Fields(line)
	for i, w := range words {
		if !strings.HasPrefix(w, "root=") {
			continue
		}
		if ok, known := root.Is(w[5:]); ok || !known {
			return "", ""
		}
		words[i] = "root=" + spec
		return strings.Join(words, " ") + "\n", ui.Tf("%s nennt ein Laufwerk, das es nicht gibt", "cmdline.txt")
	}
	return line + " root=" + spec + " rootwait\n", ui.Tf("%s nennt kein Systemlaufwerk", "cmdline.txt")
}

func (d *repair) piMounted() bool { return d.Mounted == nil || d.Mounted.Where[piBoot] != nil }

// piFaults sagt, was am Start eines Raspberry Pi nicht stimmt.
func (d *repair) piFaults() []string {
	if !d.piMounted() {
		return []string{ui.Tf("die Startpartition des Raspberry Pi (%s) fehlt", piBoot)}
	}
	var out []string
	if bad := d.piStale(); len(bad) > 0 {
		out = append(out, ui.Tf("auf der Startpartition des Raspberry Pi stimmen %d Dateien nicht, z. B. %s", len(bad), path.Base(bad[len(bad)-1].dst)))
	}
	if b, err := readFile(d.root, piBoot+"/config.txt"); err != nil || !isText(b) || len(bytes.TrimSpace(b)) == 0 {
		out = append(out, ui.Tf("%s fehlt oder ist zerstört", "config.txt"))
	}
	if v := d.rootVolume(); v != nil {
		b, _ := readFile(d.root, d.piDir()+"/cmdline.txt")
		if _, fault := piCmdline(b, v.Ident); fault != "" {
			out = append(out, fault)
		}
	}
	return out
}

func (d *repair) rootVolume() *Volume {
	if d.Mounted == nil {
		return nil
	}
	return d.Mounted.Where["/"]
}

// guardPi sichert die Startpartition, bevor ein Programm des Systems darauf schreibt.
func (d *repair) guardPi() error {
	if d.piGuarded || !d.isPi() {
		return nil
	}
	if !d.piMounted() {
		return errors.New(ui.Tf("die Startpartition des Raspberry Pi (%s) fehlt", piBoot))
	}
	d.piGuarded = true
	return d.txn.guardTree(piBoot)
}

// fixPi bringt die Startpartition eines Raspberry Pi in Ordnung.
func (d *repair) fixPi() error {
	faults := d.piFaults()
	if len(faults) == 0 {
		return nil
	}
	if err := d.guardPi(); err != nil {
		return err
	}
	for _, f := range faults {
		d.log("Startpartition: %s.", f)
	}
	plain := func(string) error { return nil } // FAT kennt keine Rechte
	dir := d.piDir()                           // gilt auch nachher, wenn config.txt neu ist
	for _, n := range []string{dir, dir + "/overlays"} {
		if err := d.txn.Mkdir(n, 0o755, 0, 0); err != nil {
			return err
		}
	}
	for _, c := range d.piStale() {
		if c.src == "" {
			if err := d.txn.WriteFile(c.dst, strings.NewReader(piGood), plain); err != nil {
				return err
			}
			continue
		}
		full, err := pkgrepo.Rooted(d.root, c.src)
		if err != nil {
			return err
		}
		f, err := os.Open(full)
		if err != nil {
			return err
		}
		err = d.txn.WriteFile(c.dst, f, plain)
		f.Close()
		if err != nil {
			return err
		}
	}
	if exists(d.root, piMarker) && len(d.piStale()) == 0 && d.piReplaced() {
		if err := d.txn.Remove(piMarker); err != nil {
			return err
		}
	}
	if b, err := readFile(d.root, piBoot+"/config.txt"); err != nil || !isText(b) || len(bytes.TrimSpace(b)) == 0 {
		if err := d.newPiConfig(dir, plain); err != nil {
			return err
		}
	}
	v := d.rootVolume()
	if v == nil {
		return nil
	}
	b, _ := readFile(d.root, dir+"/cmdline.txt")
	if fixed, fault := piCmdline(b, v.Ident); fault != "" {
		return d.txn.WriteFile(dir+"/cmdline.txt", strings.NewReader(fixed), plain)
	}
	return nil
}

// piReplaced: Auf der Startpartition liegt wieder der Kernel aus dem Paket, die Vorabversion ist also Geschichte.
func (d *repair) piReplaced() bool {
	for _, c := range d.piCopies() {
		if strings.HasPrefix(path.Base(c.dst), "kernel") && !sameContent(d.root, c.src, c.dst) {
			return false
		}
	}
	return true
}
