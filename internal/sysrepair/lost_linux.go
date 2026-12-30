package sysrepair

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Ist die fstab zerstört, muss die neue mehr nennen als das, was zum Starten nötig ist: Ohne /home startet das System zwar,
// die eigenen Dateien wären aber scheinbar weg.

// subDirs: übliche Namen von btrfs-Subvolumes und der Ordner dazu.
var subDirs = map[string]string{"@home": "/home", "@root": "/root", "@srv": "/srv", "@opt": "/opt", "@var": "/var", "@tmp": "/tmp", "@boot": "/boot",
	"@var_log": "/var/log", "@log": "/var/log", "@cache": "/var/cache", "@var_cache": "/var/cache", "@pkg": "/var/cache/pacman/pkg", "@swap": "/swap",
	"@snapshots": "/.snapshots", "@.snapshots": "/.snapshots", "@usr_local": "/usr/local"}

// subvolDir nennt den Ordner zu einem Subvolume; root ist das des Systems („“ = das voreingestellte).
func subvolDir(name, root string) string {
	if d := subDirs[name]; d != "" {
		return d
	}
	if root == "root" && name == "home" || root == "@rootfs" && name == "@home" { // Fedora, Debian
		return "/home"
	}
	if root == "" && strings.HasPrefix(name, "@/") && !strings.Contains(name, "/.snapshots/") { // openSUSE
		return strings.TrimPrefix(name, "@")
	}
	return ""
}

// lostEntries sucht, was in der zerstörten fstab gestanden haben muss.
func (m *Mounted) lostEntries(root *Volume, sub string) ([]FstabEntry, error) {
	var out []FstabEntry
	if root.Type == "btrfs" && root.UUID != "" {
		names, err := subvolumes(root)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if d := subvolDir(n, sub); d != "" && (m.vacant(d) || strings.HasPrefix(d, "/boot/grub") && m.missing(d)) {
				out = append(out, FstabEntry{Spec: "UUID=" + root.UUID, Dir: d, Type: "btrfs", Options: "defaults,subvol=" + n, Dump: "0", Check: "0"})
			}
		}
	}
	home := m.vacant("/home")
	for _, e := range out {
		home = home && e.Dir != "/home"
	}
	if home {
		v, err := m.findHome(root)
		if err != nil {
			return nil, err
		}
		if v != nil {
			typ, _, _ := kernelFS(v.Type)
			out = append(out, FstabEntry{Spec: "UUID=" + v.UUID, Dir: "/home", Type: typ, Options: "defaults", Dump: "0", Check: "0"})
		}
	}
	for _, v := range m.Vols {
		if v.Disk == root.Disk && strings.Contains(strings.ToLower(v.Type), "swap") && v.UUID != "" {
			out = append(out, FstabEntry{Spec: "UUID=" + v.UUID, Dir: "none", Type: "swap", Options: "sw", Dump: "0", Check: "0"})
		}
	}
	return out, nil
}

// vacant: Der Ordner ist da und leer, hier war also etwas eingehängt.
func (m *Mounted) vacant(dir string) bool {
	full, err := pkgrepo.Rooted(m.Root, dir)
	if err != nil {
		return false
	}
	l, err := os.ReadDir(full)
	return err == nil && len(l) == 0
}

// missing: Den Ordner gibt es nicht. Wer /boot leerräumt, nimmt bei openSUSE auch die Ordner für die GRUB-Subvolumes mit.
func (m *Mounted) missing(dir string) bool {
	full, err := pkgrepo.Rooted(m.Root, dir)
	if err != nil {
		return false
	}
	_, err = os.Lstat(full)
	return os.IsNotExist(err)
}

// withMounted hängt v kurz nur lesend ein.
func withMounted(v *Volume, sub string, f func(dir string) error) error {
	dir, err := os.MkdirTemp("", "fpt-blick")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	if err := mountFS(v, dir, sub, false); err != nil {
		return err
	}
	err = f(dir)
	if e := unmountRetry(dir); err == nil {
		err = e
	}
	return err
}

// subvolumes: alle Subvolumes bis zur vierten Ebene. Ihr oberster Ordner hat immer die Nummer 256.
func subvolumes(v *Volume) (names []string, err error) {
	err = withMounted(v, "/", func(dir string) error {
		var walk func(rel string, depth int)
		walk = func(rel string, depth int) {
			l, _ := os.ReadDir(filepath.Join(dir, rel))
			for _, e := range l {
				p := path.Join(rel, e.Name())
				if !e.IsDir() {
					continue
				}
				var st syscall.Stat_t
				if syscall.Lstat(filepath.Join(dir, p), &st) == nil && st.Ino == 256 {
					names = append(names, p)
				}
				// nur dort weiter hinunter, wo Subvolumes in Ordnern liegen (@/usr/local); im System selbst nicht
				if rel == "" && e.Name() == "@" || strings.HasPrefix(p, "@/") && depth < 4 && e.Name() != ".snapshots" && st.Ino != 256 {
					walk(p, depth+1)
				}
			}
		}
		walk("", 1)
		return nil
	})
	sort.Strings(names)
	return names, err
}

// findHome sucht die eigene Partition für /home: genau eine, in der Benutzerordner liegen.
func (m *Mounted) findHome(root *Volume) (*Volume, error) {
	var hit *Volume
	for _, v := range m.Vols {
		if n, _, ok := kernelFS(v.Type); !ok || n == "vfat" || v == root || v.UUID == "" {
			continue
		}
		found := false
		err := withMounted(v, "", func(dir string) error {
			l, _ := os.ReadDir(dir)
			system := false
			for _, e := range l {
				if e.Name() == "etc" || e.Name() == "usr" {
					system = true
				}
				for _, f := range []string{".bashrc", ".profile", ".bash_history", ".config", ".local", ".zshrc"} {
					if _, err := os.Lstat(filepath.Join(dir, e.Name(), f)); err == nil && e.IsDir() {
						found = true
					}
				}
			}
			found = found && !system
			return nil
		})
		if err != nil || !found { // nicht lesbar: kommt nicht infrage
			continue
		}
		if hit != nil {
			return nil, nil // raten wäre falsch
		}
		hit = v
	}
	return hit, nil
}
