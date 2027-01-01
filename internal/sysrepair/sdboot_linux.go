package sysrepair

import (
	"bytes"
	"os"
	"path"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// systemd-boot ist das zweite verbreitete Startprogramm: ein einzelnes Programm auf der EFI-Partition und je Kernel eine
// kleine Datei. Wer es benutzt, soll kein GRUB daneben bekommen.

const sdbootDir = "/usr/lib/systemd/boot/efi"

// usesSDBoot: Es gibt Spuren von systemd-boot und kein GRUB.
func (d *repair) usesSDBoot(esp string) bool {
	if esp == "" || len(glob(d.root, d.fam.grub().dir, "*")) > 0 {
		return false
	}
	for _, p := range d.pkgs {
		if strings.HasPrefix(p.Name, "grub") {
			return false
		}
	}
	return len(glob(d.root, esp+"/loader", "*")) > 0 || len(glob(d.root, esp+"/EFI/systemd", "*")) > 0 || len(glob(d.root, sdbootDir, "*")) > 0
}

func (d *repair) sdbootFaults(esp string) []string {
	var out []string
	cpu := machineOf(d.Arch)
	want, err := readFile(d.root, sdbootDir+"/"+cpu.sdboot())
	good := false
	for _, f := range []string{"/EFI/systemd/" + cpu.sdboot(), "/EFI/BOOT/" + cpu.boot()} {
		b, rerr := readFile(d.root, esp+f)
		good = good || rerr == nil && cpu.checkPE(b) && (err != nil || len(b) >= len(want)/2)
	}
	if !good {
		out = append(out, ui.T("auf der EFI-Partition fehlt systemd-boot oder es ist beschädigt"))
	}
	if d.unified(esp) {
		return out
	}
	entries := 0
	for _, f := range glob(d.root, esp+"/loader/entries", "*.conf") {
		b, rerr := readFile(d.root, f)
		m := blsFields(b)
		if rerr == nil && m["efi"] != "" { // ein anderes Programm, etwa die UEFI-Shell
			continue
		}
		if m["uki"] == "" && !d.sdbootEntryOK(esp, m) {
			out = append(out, ui.Tf("der Eintrag %s im Startmenü ist beschädigt", path.Base(f)))
			continue
		}
		entries++
	}
	if entries == 0 {
		out = append(out, ui.T("im Startmenü steht kein Kernel"))
	}
	return out
}

// unified: Kernel und Startarchiv stecken zusammen in einer Datei, die das Startmenü von selbst findet.
func (d *repair) unified(esp string) bool { return len(glob(d.root, esp+"/EFI/Linux", "*.efi")) > 0 }

// sdbootEntryOK: Hier zählen Pfade ab der EFI-Partition.
func (d *repair) sdbootEntryOK(esp string, m map[string]string) bool {
	if m["linux"] == "" || !strings.Contains(m["options"], "root=") {
		return false
	}
	for _, f := range append(strings.Fields(m["initrd"]), m["linux"]) {
		full, err := pkgrepo.Rooted(d.root, esp+"/"+f)
		if err != nil {
			return false
		}
		if st, err := os.Stat(full); err != nil || st.Size() == 0 {
			return false
		}
	}
	return true
}

func (d *repair) fixSDBoot(esp string) error {
	cpu := machineOf(d.Arch)
	b, err := readFile(d.root, sdbootDir+"/"+cpu.sdboot())
	if err != nil || !cpu.checkPE(b) {
		return errSDBoot
	}
	d.log("Ich richte systemd-boot neu ein.")
	exe := func(tmp string) error { return os.Chmod(tmp, 0o700) }
	files := []string{"/EFI/systemd/" + cpu.sdboot()}
	if !d.hasFallback(esp + "/EFI/BOOT") {
		files = append(files, "/EFI/BOOT/"+cpu.boot())
	}
	for _, f := range files {
		if err := d.mkdirs(esp, path.Dir(f)); err != nil {
			return err
		}
		if err := d.txn.WriteFile(esp+f, bytes.NewReader(b), exe); err != nil {
			return err
		}
	}
	if esp != "/boot" || d.unified(esp) { // sonst liegen die Kernel nicht dort, wo systemd-boot sie sucht
		return nil
	}
	if err := d.mkdirs(esp, "/loader/entries"); err != nil {
		return err
	}
	opts := d.sdbootOptions(esp)
	listed := map[string]bool{}
	for _, f := range glob(d.root, esp+"/loader/entries", "*.conf") {
		b, _ := readFile(d.root, f)
		m := blsFields(b)
		if m["efi"] != "" || m["uki"] != "" {
			continue
		}
		if !d.sdbootEntryOK(esp, m) {
			if err := d.txn.Remove(f); err != nil {
				return err
			}
			continue
		}
		listed[path.Clean("/"+m["linux"])] = true
	}
	for _, k := range d.kernels() {
		img := "/" + path.Base(k.Image)
		if !k.OK() || listed[img] {
			continue
		}
		initrd := ""
		for _, u := range []string{"/amd-ucode.img", "/intel-ucode.img"} {
			if len(glob(d.root, esp, path.Base(u))) > 0 {
				initrd += "initrd " + u + "\n"
			}
		}
		text := "title " + pkgrepo.OSRelease(d.root)["PRETTY_NAME"] + " (" + k.Version + ")\nlinux " + img + "\n" + initrd + "initrd /" + path.Base(k.Initrd) + "\noptions " + opts + "\n"
		if err := d.txn.WriteFile(esp+"/loader/entries/fpt-"+strings.TrimPrefix(img, "/vmlinuz-")+".conf", strings.NewReader(text), exe); err != nil {
			return err
		}
	}
	return nil
}

// sdbootOptions nimmt die Startangaben aus einem heilen Eintrag, sonst die üblichen.
func (d *repair) sdbootOptions(esp string) string {
	for _, f := range glob(d.root, esp+"/loader/entries", "*.conf") {
		if b, err := readFile(d.root, f); err == nil {
			if o := blsFields(b)["options"]; strings.Contains(o, "root=") {
				return o
			}
		}
	}
	return d.kernelOptions()
}

func (d *repair) mkdirs(base, p string) error {
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		base += "/" + s
		if err := d.txn.Mkdir(base, 0o700, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

// hasFallback: Am Standardplatz liegt schon ein Startprogramm, vielleicht das eines anderen Systems. Das bleibt.
func (d *repair) hasFallback(boot string) bool {
	cpu := machineOf(d.Arch)
	for _, f := range glob(d.root, boot, "*") {
		if strings.EqualFold(path.Base(f), cpu.boot()) {
			b, err := readFile(d.root, f)
			return err == nil && cpu.checkPE(b)
		}
	}
	return false
}
