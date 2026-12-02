//go:build linux

package app

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// mountForCerts hängt ein USB-Laufwerk (bzw. eine seiner Partitionen) zum Sichern der Zertifikate ein.
// Ist es bereits eingehängt (z. B. vom Desktop), wird dieser Ort verwendet. Aus Sicherheitsgründen nur
// USB-/Wechseldatenträger – eine infizierte interne Platte soll hier nie eingehängt werden.
func mountForCerts(target string, force bool) (string, func() error, error) {
	st, err := os.Stat(target)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %v", target, err)
	}
	if st.Mode()&os.ModeDevice == 0 {
		return "", nil, fmt.Errorf("%s ist weder ein Ordner noch ein Laufwerk", target)
	}
	if runningLive() && isLiveMedium(target) {
		return "", nil, fmt.Errorf("%s ist der Live-Stick (nur lesbar) – bitte einen zweiten USB-Stick anstecken", target)
	}

	var parent *disk.Info
	list, _ := disk.List()
	for i := range list {
		d := &list[i]
		if d.Path == target {
			parent = d
		}
		for _, p := range d.Partitions {
			if p.Path == target {
				parent = d
			}
		}
	}
	if !force {
		switch {
		case parent == nil:
			return "", nil, fmt.Errorf("%s wurde in der Laufwerksliste nicht gefunden – zur Sicherheit nicht eingehängt (bewusst: --force)", target)
		case parent.System:
			return "", nil, fmt.Errorf("%s ist ein Systemlaufwerk – bitte einen USB-Stick wählen", target)
		case parent.Transport != "usb" && !parent.Removable:
			return "", nil, fmt.Errorf("%s ist kein USB-Stick oder Wechseldatenträger – zur Sicherheit wird es nicht eingehängt (bewusst: --force)", target)
		}
	}

	cands := []string{target}
	if parent != nil && parent.Path == target && len(parent.Partitions) > 0 {
		cands = nil
		for _, p := range parent.Partitions {
			cands = append(cands, p.Path)
		}
	}
	mounts := procMounts()
	for _, c := range cands {
		if mp, ok := mounts[c]; ok {
			ui.Info("%s ist bereits eingehängt unter %s – wird dort gesichert.", c, mp)
			return mp, nil, nil // jede Datei wird ohnehin einzeln mit fsync geschrieben
		}
	}
	dir, err := os.MkdirTemp("", "fpt-stick-")
	if err != nil {
		return "", nil, err
	}
	for _, c := range cands {
		for _, fstype := range []string{"vfat", "exfat", "ntfs3"} {
			if err := syscall.Mount(c, dir, fstype, syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, "iocharset=utf8"); err == nil {
				ui.Info("%s eingehängt (%s).", c, fstype)
				return dir, func() error {
					syscall.Sync()
					if err := syscall.Unmount(dir, 0); err != nil {
						return err
					}
					return os.Remove(dir)
				}, nil
			}
		}
	}
	os.Remove(dir)
	return "", nil, fmt.Errorf("auf %s kein FAT32-, exFAT- oder NTFS-Dateisystem gefunden – den Stick vorher als FAT32 oder exFAT formatieren", target)
}

// procMounts liefert Gerät → Einhängepunkt aus /proc/mounts.
func procMounts() map[string]string {
	m := map[string]string{}
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) >= 2 && strings.HasPrefix(fl[0], "/dev/") {
			if _, ok := m[fl[0]]; !ok {
				m[fl[0]] = strings.ReplaceAll(fl[1], `\040`, " ")
			}
		}
	}
	return m
}
