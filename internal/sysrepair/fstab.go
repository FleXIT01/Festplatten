package sysrepair

import (
	"path"
	"strings"

	"github.com/flexit01/festplatten/internal/ui"
)

// FstabEntry ist eine Zeile aus /etc/fstab.
type FstabEntry struct {
	Line                 int // ab 0
	Spec, Dir, Type      string
	Options, Dump, Check string
}

func (e FstabEntry) option(name string) bool {
	for _, o := range strings.Split(e.Options, ",") {
		if o == name {
			return true
		}
	}
	return false
}

func (e FstabEntry) value(name string) string {
	for _, o := range strings.Split(e.Options, ",") {
		if strings.HasPrefix(o, name+"=") {
			return o[len(name)+1:]
		}
	}
	return ""
}

var fstabEscapes = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// ParseFstab liest die Einträge; unlesbare Zeilen fehlen.
func ParseFstab(b []byte) []FstabEntry {
	var out []FstabEntry
	for i, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		e := FstabEntry{Line: i, Spec: fstabEscapes.Replace(strings.ReplaceAll(f[0], `"`, "")), Dir: fstabEscapes.Replace(f[1]), Type: f[2], Options: "defaults", Dump: "0", Check: "0"}
		if len(f) > 3 {
			e.Options = f[3]
		}
		if len(f) > 4 {
			e.Dump = f[4]
		}
		if len(f) > 5 {
			e.Check = f[5]
		}
		if e.Dir != "none" && e.Dir != "swap" {
			if !strings.HasPrefix(e.Dir, "/") {
				continue
			}
			e.Dir = path.Clean(e.Dir)
		}
		out = append(out, e)
	}
	return out
}

// Ident sind die Namen, unter denen ein Dateisystem in der fstab stehen kann.
type Ident struct {
	Dev, Type, UUID, Label string
	PartUUID, PartLabel    string
	Names                  []string // weitere Namen: /dev/GRUPPE/VOLUME und was unter /dev/disk/by-id steht
}

// Is sagt, ob eine Angabe aus der fstab dieses Dateisystem meint. Namen wie /dev/sda1 ändern sich von Rechner zu Rechner,
// known ist dafür false.
func (v Ident) Is(spec string) (match, known bool) {
	eq := func(a, b string) bool { return a != "" && strings.EqualFold(a, b) }
	tag, val := "", ""
	if i := strings.IndexByte(spec, '='); i > 0 {
		tag, val = strings.ToUpper(spec[:i]), spec[i+1:]
	} else if strings.HasPrefix(spec, "/dev/disk/by-") {
		d, n := path.Split(spec)
		tag, val = strings.ToUpper(strings.TrimSuffix(strings.TrimPrefix(d, "/dev/disk/by-"), "/")), n
	}
	switch tag {
	case "UUID":
		return eq(v.UUID, val), true
	case "LABEL":
		return v.Label != "" && v.Label == val, true
	case "PARTUUID":
		return eq(v.PartUUID, val), true
	case "PARTLABEL":
		return v.PartLabel != "" && v.PartLabel == val, true
	case "ID":
		return containsStr(v.Names, val), strings.HasPrefix(val, "dm-") && v.Names != nil
	}
	if containsStr(v.Names, spec) {
		return true, true
	}
	if strings.HasPrefix(spec, "/dev/mapper/") {
		return v.Dev == spec, true
	}
	return v.Dev != "" && v.Dev == spec, false
}

// needed sind Ordner, ohne die ein System nicht startet oder sich nicht reparieren lässt.
func needed(dir string) bool {
	switch dir {
	case "/", "/usr", "/var", "/boot", "/boot/efi", "/boot/firmware", "/efi", "/var/lib", "/var/log", "/etc":
		return true
	}
	return strings.HasPrefix(dir, "/boot/grub") // openSUSE hat dafür eigene Subvolumes
}

func local(e FstabEntry) bool {
	switch e.Type {
	case "proc", "sysfs", "tmpfs", "devpts", "devtmpfs", "nfs", "nfs4", "cifs", "smbfs", "sshfs", "fuse", "overlay", "efivarfs", "debugfs", "securityfs", "cgroup", "cgroup2", "bind":
		return false
	}
	if e.option("bind") || e.option("rbind") || strings.HasPrefix(e.Type, "fuse.") {
		return false
	}
	return strings.Contains(e.Spec, "=") || strings.HasPrefix(e.Spec, "/dev/")
}

// FstabFault ist ein Eintrag, an dem der Start hängen bleibt.
type FstabFault struct {
	Entry FstabEntry
	Text  string
	Fix   string // neue Zeile, leer: fpt weiß keine sichere Lösung
}

// CheckFstab vergleicht die fstab mit dem, was es wirklich gibt. here sind die Dateisysteme, die das System tatsächlich
// benutzt (Ordner → Laufwerk), all alle gefundenen.
func CheckFstab(b []byte, here map[string]Ident, all []Ident) []FstabFault {
	var out []FstabFault
	for _, e := range ParseFstab(b) {
		if !local(e) || e.option("noauto") {
			continue
		}
		found, known := false, false
		for _, v := range all {
			m, k := v.Is(e.Spec)
			found, known = found || m, known || k
		}
		if found || !known {
			continue
		}
		f := FstabFault{Entry: e, Text: ui.Tf("%s für %s gibt es nicht mehr", e.Spec, e.Dir)}
		if v, ok := here[e.Dir]; ok && v.UUID != "" {
			n := e
			n.Spec = "UUID=" + v.UUID
			f.Fix = n.String()
		} else if e.option("nofail") {
			continue // fehlt, hält den Start aber nicht auf
		} else if !needed(e.Dir) {
			n := e
			n.Options += ",nofail"
			if e.Type != "swap" {
				n.Options += ",x-systemd.device-timeout=10s"
			}
			f.Fix = n.String()
		}
		out = append(out, f)
	}
	return out
}

func (e FstabEntry) String() string {
	esc := strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`)
	return strings.Join([]string{esc.Replace(e.Spec), esc.Replace(e.Dir), e.Type, e.Options, e.Dump, e.Check}, "\t")
}

// FixFstab ersetzt die fehlerhaften Zeilen; die alten bleiben als Kommentar stehen.
func FixFstab(b []byte, faults []FstabFault) []byte {
	l := strings.Split(string(b), "\n")
	for _, f := range faults {
		if f.Fix != "" && f.Entry.Line < len(l) {
			l[f.Entry.Line] = "# von fpt geändert, vorher: " + l[f.Entry.Line] + "\n" + f.Fix
		}
	}
	return []byte(strings.Join(l, "\n"))
}

// kernelFS übersetzt den erkannten Typ in den Namen beim Kernel, samt den Optionen, mit denen wirklich nichts geschrieben
// wird: Sonst spielt der Kernel auch bei „nur lesen“ das Journal zurück.
func kernelFS(typ string) (name, quiet string, ok bool) {
	switch strings.ToLower(typ) {
	case "ext2":
		return "ext4", "", true
	case "ext3", "ext4":
		return "ext4", "noload", true
	case "xfs":
		return "xfs", "norecovery", true
	case "btrfs":
		return "btrfs", "rescue=nologreplay", true
	case "f2fs":
		return "f2fs", "norecovery", true
	case "fat12", "fat16", "fat32":
		return "vfat", "", true
	}
	return "", "", false
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
