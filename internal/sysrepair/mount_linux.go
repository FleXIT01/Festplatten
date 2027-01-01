package sysrepair

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/loopdev"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/pkgrepo"
	"github.com/flexit01/festplatten/internal/ui"
)

// Volume ist ein Dateisystem auf einem der untersuchten Laufwerke.
type Volume struct {
	Ident
	Disk string // Laufwerk oder Abbild-Datei
	Part int    // 0: ohne Partitionstabelle
	// Crypt: Der Teil liegt in einem LUKS-Bereich.
	Crypt  *Crypt
	loop   bool
	mapper string // Name beim Device-Mapper
	opened bool   // LUKS oder LVM: schon versucht
}

// Volumes sind alle Dateisysteme; Close löst, was dafür angelegt wurde.
type Volumes []*Volume

func (vs Volumes) Close() error {
	first := vs.closeMapped()
	for _, v := range vs {
		if v.loop {
			if err := loopdev.Detach(v.Dev); err != nil && first == nil {
				first = err
			}
			v.loop = false
		}
	}
	return first
}

func (vs Volumes) idents() []Ident {
	var out []Ident
	for _, v := range vs {
		out = append(out, v.Ident)
	}
	return out
}

func (vs Volumes) find(spec string) *Volume {
	for _, v := range vs {
		if m, _ := v.Is(spec); m {
			return v
		}
	}
	return nil
}

// Scan sucht die Dateisysteme auf Laufwerken oder Abbild-Dateien. Gelesen wird nur.
func Scan(paths []string, readOnly bool) (Volumes, error) {
	var out Volumes
	for _, p := range paths {
		v, err := scanOne(p, readOnly)
		out = append(out, v...)
		if err != nil {
			out.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	return out, nil
}

func scanOne(p string, readOnly bool) (out Volumes, err error) {
	d, err := disk.Open(p, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	defer d.Close()
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	image := st.Mode().IsRegular()
	add := func(n int, off, size int64, id Ident) error {
		fs := fsx.Detect(d, off)
		if fs == nil {
			return nil
		}
		id.Type, id.UUID, id.Label = fs.Type, fs.UUID, fs.Label
		v := &Volume{Ident: id, Disk: p, Part: n}
		switch {
		case image:
			dev, err := loopdev.Attach(p, off, size, readOnly)
			if err != nil {
				return err
			}
			v.Dev, v.loop = dev, true
		case n == 0:
			v.Dev = p
		default:
			v.Dev = PartNode(p, n)
		}
		out = append(out, v)
		return nil
	}
	t, err := part.Read(d)
	if err != nil || t.Kind == "none" || len(t.Partitions) == 0 {
		return out, add(0, 0, d.Size(), Ident{})
	}
	ss := int64(d.SectorSize())
	for i := range t.Partitions {
		q := &t.Partitions[i]
		id := Ident{PartLabel: q.Name, PartUUID: strings.ToLower(q.GUIDStr)}
		if t.Kind == "mbr" && t.MBRSig != 0 { // so nennt sie auch der Kernel
			id.PartUUID = fmt.Sprintf("%08x-%02x", t.MBRSig, q.Index)
		}
		if err := add(q.Index, int64(q.StartLBA)*ss, int64(q.Sectors())*ss, id); err != nil {
			return out, err
		}
	}
	return out, nil
}

// PartNode ist der Gerätename einer Partition: /dev/sda3, /dev/nvme0n1p3.
func PartNode(dev string, n int) string {
	if c := dev[len(dev)-1]; c >= '0' && c <= '9' {
		return fmt.Sprintf("%sp%d", dev, n)
	}
	return fmt.Sprintf("%s%d", dev, n)
}

func mountFS(v *Volume, dir, subvol string, write bool) error {
	name, quiet, ok := kernelFS(v.Type)
	if !ok {
		return fmt.Errorf("%s kann hier niemand einhängen", v.Type)
	}
	var opts []string
	flags := uintptr(0)
	if !write {
		flags = syscall.MS_RDONLY
		if quiet != "" {
			opts = append(opts, quiet)
		}
	}
	if subvol != "" {
		opts = append(opts, "subvol="+subvol)
	}
	if err := syscall.Mount(v.Dev, dir, name, flags, strings.Join(opts, ",")); err != nil {
		return fmt.Errorf("%s einhängen: %w", v.Dev, err)
	}
	return syscall.Mount("", dir, "", syscall.MS_PRIVATE, "")
}

// Candidate ist ein gefundenes Linux-System.
type Candidate struct {
	Vol    *Volume
	Subvol string // bei btrfs
	Name   string // aus os-release
	ID     string
	Sealed bool // schreibgeschützter Kern: nicht reparierbar
}

// linuxMarks: Auch von einem schwer beschädigten System ist fast immer noch etwas davon da.
var linuxMarks = []string{"usr/lib/os-release", "etc/os-release", "etc/fstab", "etc/passwd", "var/lib/dpkg", "var/lib/rpm", "usr/lib/sysimage/rpm",
	"var/lib/pacman", "usr/lib/systemd", "lib/systemd", "etc/default", "usr/share"}

// FindSystems hängt jedes Linux-Dateisystem kurz nur lesend ein und sucht darauf ein System.
func FindSystems(vs Volumes, tmp string) ([]Candidate, error) {
	var out []Candidate
	dir, err := os.MkdirTemp(tmp, "fpt-suche")
	if err != nil {
		return nil, err
	}
	defer os.Remove(dir)
	for _, v := range vs {
		if n, _, ok := kernelFS(v.Type); !ok || n == "vfat" {
			continue
		}
		subs := []string{""}
		if v.Type == "btrfs" {
			subs = append(subs, "@", "root", "@rootfs")
		}
		seen := map[syscall.Fsid]bool{} // btrfs: Das Standard-Subvolume kann zugleich eines der bekannten Namen sein
		for _, sub := range subs {
			if mountFS(v, dir, sub, false) != nil { // kaputtes Dateisystem oder anderes Subvolume
				continue
			}
			var st syscall.Statfs_t
			again := syscall.Statfs(dir, &st) == nil && v.Type == "btrfs" && seen[st.Fsid]
			seen[st.Fsid] = true
			c := Candidate{Vol: v, Subvol: sub}
			hits := 0
			for _, m := range linuxMarks {
				if _, err := os.Lstat(filepath.Join(dir, m)); err == nil {
					hits++
				}
			}
			rel := pkgrepo.OSRelease(dir)
			c.Name, c.ID = rel["PRETTY_NAME"], rel["ID"]
			if n, ok := sealed(dir); ok {
				c.Name, c.Sealed = n, true
			}
			if err := syscall.Unmount(dir, 0); err != nil {
				return nil, fmt.Errorf("%s aushängen: %w", v.Dev, err)
			}
			if (hits >= 4 || c.Sealed) && !again {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

// Mounted ist ein ganz eingehängtes System.
type Mounted struct {
	Root  string
	Where map[string]*Volume // Ordner → Dateisystem
	Vols  Volumes
	Notes []string // was nicht eingehängt werden konnte
	// wantsESP: Das System hat einen Platz für die EFI-Partition.
	wantsESP bool
	points   []string
	sub      string       // btrfs: Subvolume des Systems
	lost     []FstabEntry // was in der zerstörten fstab gestanden haben muss
}

// Mount hängt ein System samt /boot, EFI und allem ein, was die fstab nennt und zum Reparieren nötig ist.
func Mount(c Candidate, vs Volumes, dir string, write bool) (*Mounted, error) {
	m := &Mounted{Root: dir, Vols: vs, Where: map[string]*Volume{}, sub: c.Subvol}
	if err := mountFS(c.Vol, dir, c.Subvol, write); err != nil {
		return nil, err
	}
	m.points, m.Where["/"] = []string{dir}, c.Vol
	if b, err := readFile(dir, "/etc/crypttab"); err == nil {
		if err := vs.nameLikeSystem(b); err != nil {
			m.Close()
			return nil, err
		}
	}
	b, _ := readFile(dir, "/etc/fstab")
	entries := ParseFstab(b)
	gone := len(entries) == 0
	if gone {
		var err error
		if m.lost, err = m.lostEntries(c.Vol, c.Subvol); err != nil {
			m.Notes = append(m.Notes, err.Error())
		}
		entries = append(entries, m.lost...)
	}
	sort.SliceStable(entries, func(i, j int) bool { return len(entries[i].Dir) < len(entries[j].Dir) })
	for _, e := range entries {
		if e.Dir == "/" || !needed(e.Dir) || !local(e) || m.Where[e.Dir] != nil {
			continue
		}
		m.wantsESP = m.wantsESP || e.Dir == espDirs[0] || e.Dir == espDirs[1]
		v := vs.find(e.Spec)
		if v == nil {
			v = m.guess(e.Dir)
		}
		if v == nil {
			m.Notes = append(m.Notes, ui.Tf("%s (%s) wurde nicht gefunden", e.Dir, e.Spec))
			continue
		}
		if err := m.add(v, e.Dir, e.value("subvol"), write); err != nil {
			m.Notes = append(m.Notes, err.Error())
		}
	}
	if gone && m.Where["/boot"] == nil {
		if v, err := m.guessBoot(); err != nil {
			m.Close()
			return nil, err
		} else if v != nil {
			if err := m.add(v, "/boot", "", write); err != nil {
				m.Notes = append(m.Notes, err.Error())
			}
		}
	}
	if m.Where[piBoot] == nil && isRaspberry(dir) {
		if v, err := m.guessPi(); err != nil {
			m.Notes = append(m.Notes, err.Error())
		} else if v != nil {
			if err := m.add(v, piBoot, "", write); err != nil {
				m.Notes = append(m.Notes, err.Error())
			}
		}
		return m, nil
	}
	if !m.hasESP() { // die fstab ist weg oder stimmt nicht mehr
		if d := m.espDir(gone); d != "" {
			m.wantsESP = true
			if v := m.guess(d); v != nil {
				if err := m.add(v, d, "", write); err != nil {
					m.Notes = append(m.Notes, err.Error())
				}
			}
		}
	}
	return m, nil
}

func (m *Mounted) add(v *Volume, at, subvol string, write bool) error {
	full, err := pkgrepo.Rooted(m.Root, at)
	if err != nil {
		return err
	}
	if _, err := os.Stat(full); err != nil {
		if !write {
			return fmt.Errorf("der Ordner %s fehlt", at)
		}
		if err := os.MkdirAll(full, 0o755); err != nil {
			return err
		}
	}
	if err := mountFS(v, full, subvol, write); err != nil {
		return err
	}
	m.points = append(m.points, full)
	m.Where[at] = v
	return nil
}

// guess findet /boot und EFI auch dann, wenn die fstab nicht mehr stimmt. Nur wenn auf dem Laufwerk des Systems genau eine
// Partition infrage kommt; raten wäre gefährlich.
// bootIsESP: Manche Systeme hängen die EFI-Partition gleich als /boot ein.
func (m *Mounted) bootIsESP() bool { v := m.Where["/boot"]; return v != nil && v.isESP() }

// guessBoot sucht ohne fstab eine eigene Partition für /boot. Ist sie leergeräumt, verrät sie sich nur noch dadurch, dass
// ein verschlüsseltes System ohne sie nicht starten könnte oder dass das BIOS von ihr startet.
func (m *Mounted) guessBoot() (*Volume, error) {
	marks := func(dir string) (hits, files int, err error) {
		l, err := os.ReadDir(dir)
		if err != nil {
			return 0, 0, err
		}
		for _, e := range l {
			n := e.Name()
			switch {
			case n == "lost+found" || n == "efi":
				continue
			case strings.HasPrefix(n, "vmlinuz"), strings.HasPrefix(n, "initr"), n == "grub", n == "grub2", n == "loader":
				hits++
			}
			files++
		}
		return hits, files, nil
	}
	own, err := pkgrepo.Rooted(m.Root, "/boot")
	if err != nil {
		return nil, err
	}
	hits, files, err := marks(own)
	if err == nil && hits > 0 { // /boot liegt im System selbst
		return nil, nil
	}
	bare := err != nil || files == 0
	dir, err := os.MkdirTemp("", "fpt-boot")
	if err != nil {
		return nil, err
	}
	defer os.Remove(dir)
	root := m.Where["/"]
	var sure, empty []*Volume
	for _, v := range m.Vols {
		if _, _, ok := kernelFS(v.Type); !ok || v == root || v.Disk != root.Disk || v.mapper != "" || v.isESP() || mountFS(v, dir, "", false) != nil {
			continue
		}
		hits, files, err := marks(dir)
		if uerr := syscall.Unmount(dir, 0); uerr != nil {
			return nil, fmt.Errorf("%s aushängen: %w", v.Dev, uerr)
		}
		switch {
		case err != nil:
		case hits > 0:
			sure = append(sure, v)
		case files == 0:
			empty = append(empty, v)
		}
	}
	switch {
	case len(sure) == 1:
		return sure[0], nil
	case len(sure) == 0 && len(empty) == 1 && (root.Crypt != nil || bare && empty[0].isActive()):
		return empty[0], nil
	}
	return nil, nil
}

func (m *Mounted) guess(dir string) *Volume {
	if dir != "/boot/efi" && dir != "/efi" {
		return nil
	}
	var hit *Volume
	for _, v := range m.Vols {
		if v.Disk != m.Where["/"].Disk || !strings.HasPrefix(v.Type, "FAT") || !v.isESP() {
			continue
		}
		if hit != nil {
			return nil
		}
		hit = v
	}
	return hit
}

// isActive: In einer MBR-Tabelle ist die Partition markiert, von der das BIOS startet.
func (v *Volume) isActive() bool {
	t, err := readTable(v.Disk)
	if err != nil || t.Kind != "mbr" {
		return false
	}
	for _, p := range t.Partitions {
		if p.Index == v.Part {
			return p.Bootable
		}
	}
	return false
}

func (v *Volume) isESP() bool {
	d, err := disk.Open(v.Disk, disk.OpenOptions{})
	if err != nil {
		return false
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return false
	}
	for _, p := range t.Partitions {
		if p.Index == v.Part {
			return p.Type == 0xEF || strings.EqualFold(p.TypeID, "C12A7328-F81F-11D2-BA4B-00A0C93EC93B")
		}
	}
	return false
}

// Idents sagt, welches Dateisystem wirklich hinter welchem Ordner steckt.
func (m *Mounted) Idents() map[string]Ident {
	out := map[string]Ident{}
	for d, v := range m.Where {
		out[d] = v.Ident
	}
	return out
}

// Close hängt alles wieder aus, das Innerste zuerst. Mit einem Fehler darf niemand das Laufwerk abstecken.
func (m *Mounted) Close() error {
	var first error
	for i := len(m.points) - 1; i >= 0; i-- {
		if err := unmountRetry(m.points[i]); err != nil && first == nil {
			first = err
		}
	}
	m.points = nil
	return first
}

func unmountRetry(p string) error {
	var err error
	for i := 0; i < 30; i++ {
		if err = syscall.Unmount(p, 0); !errors.Is(err, syscall.EBUSY) {
			break
		}
		sleepShort()
	}
	if err != nil {
		return fmt.Errorf("%s aushängen: %w", p, err)
	}
	return nil
}
