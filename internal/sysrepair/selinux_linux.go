package sysrepair

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// selinuxPolicy liest, welche Regeln das System benutzt; leer: SELinux ist aus oder nicht da.
func selinuxPolicy(root string) string {
	b, err := readFile(root, "/etc/selinux/config")
	if err != nil || !isText(b) {
		return ""
	}
	mode, typ := "", ""
	for _, l := range strings.Split(string(b), "\n") {
		switch k, v, _ := strings.Cut(strings.TrimSpace(l), "="); k {
		case "SELINUX":
			mode = strings.TrimSpace(v)
		case "SELINUXTYPE":
			typ = strings.TrimSpace(v)
		}
	}
	if mode != "enforcing" && mode != "permissive" || typ == "" || strings.ContainsAny(typ, "/ ") {
		return ""
	}
	return typ
}

func (v *Volume) isFAT() bool {
	if v == nil {
		return false
	}
	n, _, _ := kernelFS(v.Type)
	return n == "vfat"
}

// onFAT: Auf der EFI-Partition gibt es keine Beschriftungen, setfiles bricht dort mit einem Fehler ab.
func (d *repair) onFAT(f string) bool {
	if d.Mounted == nil {
		return false
	}
	f = path.Join("/", f)
	for at, v := range d.Mounted.Where {
		if v.isFAT() && (f == at || strings.HasPrefix(f, strings.TrimSuffix(at, "/")+"/")) {
			return true
		}
	}
	return false
}

// relabel gibt allen neuen Dateien die Beschriftung, die SELinux verlangt. Ohne sie darf systemd nicht einmal starten.
func (d *repair) relabel(in *Inside) error {
	typ := selinuxPolicy(d.root)
	if typ == "" || d.txn.Changed() == 0 {
		return nil
	}
	contexts := "/etc/selinux/" + typ + "/contexts/files/file_contexts"
	d.log("Ich beschrifte die neuen Dateien für SELinux.")
	files := make([]string, 0, len(d.txn.done))
	for f := range d.txn.done {
		if !strings.Contains(f, "\n") && !d.onFAT(f) {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	list := filepath.Join(d.txn.Dir, "selinux")
	if err := os.WriteFile(list, []byte(strings.Join(files, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	defer os.Remove(list)
	// -m: Das Live-System kennt SELinux nicht, die Dateisysteme sehen für setfiles deshalb ungeeignet aus.
	args := []string{"-F", "-i", "-m"}
	if d.Mounted != nil {
		for at, v := range d.Mounted.Where {
			if v.isFAT() {
				args = append(args, "-e", at)
			}
		}
	}
	trees := append(append([]string{}, args...), contexts, "/boot", "/etc", "/usr/lib/modules")
	single := append(args, "-f", path.Join(BackupDir, filepath.Base(d.txn.Dir), "selinux"), contexts)
	var failed error
	for _, a := range [][]string{single, trees} {
		if out, err := in.Run(20*time.Minute, "setfiles", a...); err != nil {
			failed = fmt.Errorf("%w\n%s", err, tail(out))
		}
	}
	if failed == nil && !d.fresh {
		return nil
	}
	if failed != nil {
		d.log("Das ging nicht ganz: %v", failed)
	}
	d.log("Beim ersten Start beschriftet das System alle Dateien selbst. Das dauert ein paar Minuten, danach startet es von allein noch einmal.")
	return d.txn.WriteFile("/.autorelabel", strings.NewReader(""), func(tmp string) error { return os.Chmod(tmp, 0o644) })
}
