package sysrepair

import (
	"path"
	"strings"
)

// Ubuntu startet den Raspberry Pi wie Raspberry Pi OS, nur heißt alles anders: Der Kernel liegt als vmlinuz auf der
// Startpartition, die Originale kommen aus linux-firmware-raspi und linux-modules-…-raspi. Seit 25.10 liegen Kernel,
// Startarchiv und Startzeile im Ordner current. Neue Kernel kommen zuerst nach new und werden einmal probeweise gestartet.

const (
	piCurrent = "/current"
	piGood    = "good\n" // Inhalt von current/state: Dieser Kernel ist schon gestartet
)

// ubuntuFirmware: bis 20.04 hieß das Paket anders.
var ubuntuFirmware = []string{"/usr/lib/linux-firmware-raspi", "/usr/lib/linux-firmware-raspi2"}

func isPiUbuntu(root string) bool {
	if isPiOS(root) {
		return false
	}
	for _, f := range ubuntuFirmware {
		if exists(root, f) || len(glob(root, "/var/lib/dpkg/info", path.Base(f)+"*.list")) > 0 {
			return true
		}
	}
	return len(glob(root, "/usr/lib/modules", "*-raspi")) > 0
}

// piDir ist der Ordner mit Kernel, Startarchiv und cmdline.txt.
func (d *repair) piDir() string {
	if !isPiUbuntu(d.root) {
		return piBoot
	}
	b, err := readFile(d.root, piBoot+"/config.txt")
	if err == nil && isText(b) && len(strings.TrimSpace(string(b))) > 0 {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(l) == "os_prefix=current/" {
				return piBoot + piCurrent
			}
		}
		return piBoot
	}
	if exists(d.root, piBoot+piCurrent) || exists(d.root, "/usr/share/flash-kernel/functions-piboot") {
		return piBoot + piCurrent
	}
	return piBoot
}

// ubuntuKernel ist der Kernel, der auf der Startpartition liegen soll: der dort schon liegt, denn ein neuerer wartet
// vielleicht noch auf seinen Probestart, sonst der neueste.
func (d *repair) ubuntuKernel(dir string) *Kernel {
	var best *Kernel
	for _, k := range d.kernels() {
		if !strings.HasSuffix(k.Version, "-raspi") || k.Image == "" {
			continue
		}
		if sameContent(d.root, k.Image, dir+"/vmlinuz") {
			return k
		}
		if best == nil {
			best = k
		}
	}
	return best
}

func (d *repair) ubuntuCopies() []piCopy {
	var out []piCopy
	for _, dir := range ubuntuFirmware {
		for _, f := range glob(d.root, dir, "*") {
			out = append(out, piCopy{piBoot + "/" + path.Base(f), f})
		}
	}
	dir := d.piDir()
	k := d.ubuntuKernel(dir)
	if k == nil {
		return firstCopies(out)
	}
	lib := "/usr/lib/firmware/" + k.Version + "/device-tree"
	for _, f := range append(glob(d.root, lib, "*.dtb"), glob(d.root, lib+"/broadcom", "*.dtb")...) {
		out = append(out, piCopy{dir + "/" + path.Base(f), f})
	}
	for _, f := range append(glob(d.root, lib+"/overlays", "*.dtb*"), glob(d.root, lib+"/overlays", "README")...) {
		out = append(out, piCopy{dir + "/overlays/" + path.Base(f), f})
	}
	return firstCopies(append(out, piCopy{dir + "/initrd.img", k.Initrd}, piCopy{dir + "/vmlinuz", k.Image}))
}

// ubuntuState: Der Vermerk fehlt, dass der Kernel in current schon gelaufen ist. Ohne ihn hängen spätere Updates.
func (d *repair) ubuntuState() bool {
	if !isPiUbuntu(d.root) || d.piDir() != piBoot+piCurrent {
		return false
	}
	b, err := readFile(d.root, piBoot+piCurrent+"/state")
	return err != nil || !isText(b) || strings.TrimSpace(string(b)) == ""
}

// newPiConfig legt config.txt neu an.
func (d *repair) newPiConfig(dir string, plain func(string) error) error {
	text := piConfig
	if isPiUbuntu(d.root) {
		text = ubuntuConfig
		if dir != piBoot {
			text = strings.Replace(text, "[all]\n", "[all]\nos_prefix=current/\n\n[tryboot]\nos_prefix=new/\n\n[all]\n", 1)
			if err := d.txn.WriteFile(piBoot+"/autoboot.txt", strings.NewReader("[all]\ntryboot_a_b=1\n"), plain); err != nil {
				return err
			}
		}
	}
	return d.txn.WriteFile(piBoot+"/config.txt", strings.NewReader(text), plain)
}

// ubuntuConfig ist die config.txt, wie sie Ubuntu ausliefert, ohne Kommentare.
const ubuntuConfig = `# Von fpt neu angelegt, weil die alte Datei fehlte oder zerstört war.
[all]
arm_64bit=1
kernel=vmlinuz
cmdline=cmdline.txt
initramfs initrd.img followkernel
dtparam=audio=on
dtparam=i2c_arm=on
dtparam=spi=on
disable_overscan=1
dtoverlay=vc4-kms-v3d
disable_fw_kms_setup=1
enable_uart=1
camera_auto_detect=1
display_auto_detect=1
dtoverlay=dwc2

[pi4]
max_framebuffers=2
arm_boost=1

[pi3+]
dtoverlay=vc4-kms-v3d,cma-128

[pi02]
dtoverlay=vc4-kms-v3d,cma-128

[cm4]
dtoverlay=dwc2,dr_mode=host

[all]
`
