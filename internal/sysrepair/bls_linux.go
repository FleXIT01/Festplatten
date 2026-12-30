package sysrepair

import (
	"bytes"
	"os"
	"path"
	"strings"

	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Fedora und Verwandte schreiben je Kernel eine kleine Datei nach /boot/loader/entries. Das Startmenü liest sie beim
// Starten ein, statt die Kernel selbst aufzuzählen.

const blsDir = "/boot/loader/entries"

// bootVolume ist das Dateisystem mit /boot und der Pfad von /boot darauf, so wie ihn GRUB sieht.
func (d *repair) bootVolume() (*Volume, string) {
	if d.Mounted == nil {
		return nil, "/boot"
	}
	if v := d.Mounted.Where["/boot"]; v != nil {
		return v, ""
	}
	if d.Mounted.sub != "" {
		return d.Mounted.Where["/"], "/" + strings.Trim(d.Mounted.sub, "/") + "/boot"
	}
	return d.Mounted.Where["/"], "/boot"
}

// usesBLS: Das Startmenü dieses Systems lebt von den kleinen Dateien.
func usesBLS(root string) bool {
	if b, err := readFile(root, "/etc/default/grub"); err == nil && isText(b) {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && k == "GRUB_ENABLE_BLSCFG" {
				return strings.Trim(v, `"'`) == "true"
			}
		}
	}
	return len(glob(root, "/usr/lib/kernel/install.d", "20-grub.install")) > 0 && len(glob(root, "/usr/sbin", "grub2-switch-to-blscfg"))+len(glob(root, "/usr/bin", "grub2-switch-to-blscfg")) > 0
}

func blsFields(b []byte) map[string]string {
	out := map[string]string{}
	if !isText(b) {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), " ")
		if k != "" && !strings.HasPrefix(k, "#") {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// blsOK: Der Eintrag nennt einen Kernel, ein Startarchiv und ein Systemlaufwerk, und die Dateien gibt es.
func blsOK(root string, m map[string]string) bool {
	if m["linux"] == "" || !bootFileExists(root, m["linux"]) || !strings.Contains(m["options"], "root=") && !strings.Contains(m["options"], "$kernelopts") {
		return false
	}
	for _, i := range strings.Fields(m["initrd"]) {
		if !strings.HasPrefix(i, "$") && !bootFileExists(root, i) {
			return false
		}
	}
	return true
}

// blsFor sucht den Eintrag eines Kernels.
func blsFor(root, version string) (file string, m map[string]string) {
	for _, f := range glob(root, blsDir, "*.conf") {
		if b, err := readFile(root, f); err == nil && strings.HasSuffix(strings.TrimSuffix(path.Base(f), ".conf"), "-"+version) {
			return f, blsFields(b)
		}
	}
	return "", nil
}

// blsEntries legt fehlende oder kaputte Einträge neu an und entfernt die von gelöschten Kerneln.
func (d *repair) blsEntries() error {
	if !usesBLS(d.root) {
		return nil
	}
	for _, v := range d.dropped {
		if f, _ := blsFor(d.root, v); f != "" {
			if err := d.txn.Remove(f); err != nil {
				return err
			}
		}
	}
	for _, k := range d.kernels() {
		if _, m := blsFor(d.root, k.Version); !k.OK() || blsOK(d.root, m) {
			continue
		}
		if err := d.writeBLS(k); err != nil {
			return err
		}
		d.newKernel = true
	}
	return nil
}

func (d *repair) writeBLS(k *Kernel) error {
	f, _ := blsFor(d.root, k.Version)
	if f == "" {
		id, _ := readFile(d.root, "/etc/machine-id")
		if id = bytes.TrimSpace(id); len(id) != 32 || !isText(id) {
			id = []byte("fpt")
		}
		f = blsDir + "/" + string(id) + "-" + k.Version + ".conf"
	}
	rel := pkgrepo.OSRelease(d.root)
	_, at := d.bootVolume()
	text := "title " + rel["NAME"] + " (" + k.Version + ") " + rel["VERSION"] + "\nversion " + k.Version + "\nlinux " + at + "/" + path.Base(k.Image) +
		"\ninitrd " + at + "/" + path.Base(k.Initrd) + "\noptions " + d.kernelOptions() + "\ngrub_users $grub_users\ngrub_arg --unrestricted\ngrub_class " + rel["ID"] + "\n"
	d.log("Kernel %s: Ich lege den Eintrag im Startmenü neu an.", k.Version)
	if err := d.txn.Mkdir(blsDir, 0o700, 0, 0); err != nil {
		return err
	}
	return d.txn.WriteFile(f, strings.NewReader(text), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}

// kernelOptions: Am besten aus einem heilen Eintrag, dann aus der Vorgabe des Systems, sonst neu zusammengestellt.
func (d *repair) kernelOptions() string {
	for _, f := range glob(d.root, blsDir, "*.conf") {
		if b, err := readFile(d.root, f); err == nil {
			if o := blsFields(b)["options"]; strings.Contains(o, "root=") {
				return o
			}
		}
	}
	if b, err := readFile(d.root, "/etc/kernel/cmdline"); err == nil && isText(b) && bytes.Contains(b, []byte("root=")) {
		return strings.Join(strings.Fields(string(b)), " ")
	}
	o := "ro"
	if d.Mounted != nil && d.Mounted.Where["/"] != nil {
		o = "root=UUID=" + d.Mounted.Where["/"].UUID + " ro"
		if d.Mounted.sub != "" {
			o += " rootflags=subvol=" + strings.Trim(d.Mounted.sub, "/")
		}
	}
	if b, err := readFile(d.root, "/etc/default/grub"); err == nil && isText(b) {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && (k == "GRUB_CMDLINE_LINUX" || k == "GRUB_CMDLINE_LINUX_DEFAULT") {
				if v = strings.Trim(v, `"'`); v != "" && !strings.ContainsAny(v, "$`") {
					o += " " + v
				}
			}
		}
	}
	return o
}

// blsFaults meldet Kernel, die im Startmenü fehlen.
func (d *repair) blsFaults() []string {
	if !usesBLS(d.root) {
		return nil
	}
	var out []string
	for _, k := range d.kernels() {
		if _, m := blsFor(d.root, k.Version); k.OK() && !blsOK(d.root, m) {
			out = append(out, ui.Tf("im Startmenü fehlt der Eintrag für Kernel %s oder er ist beschädigt", k.Version))
		}
	}
	return out
}
