package fsx

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// APFSVolume beschreibt ein Volume eines APFS-Containers.
type APFSVolume struct {
	Index     int
	Name      string
	Role      string // System, Daten, Preboot …
	Encrypted bool
	Snapshots int
}

// APFSSnapshot ist ein Schnappschuss eines APFS-Volumes (z. B. lokale Time-Machine-Sicherung,
// Snapshot vor einem macOS-Update).
type APFSSnapshot struct {
	XID     uint64
	Name    string
	Created time.Time
	sblock  uint64 // physische Adresse des Volume-Superblocks zum Zeitpunkt des Snapshots
}

var apfsRoles = map[uint16]string{0x01: "System", 0x02: "Benutzer", 0x04: "Recovery", 0x08: "VM", 0x10: "Preboot",
	0x20: "Installer", 0x40: "Daten", 0x80: "Baseband", 0x100: "Update", 0x140: "Enterprise"}

func apfsRole(v uint16) string {
	if v == 0 {
		return ""
	}
	if r, ok := apfsRoles[v]; ok {
		return r
	}
	return fmt.Sprintf("Rolle %#x", v)
}

// volumeBlock liefert den Superblock des Volumes i (aktueller Stand).
func (a *APFS) volumeBlock(i int) []byte {
	paddr, _ := a.omapLookup(a.omapRoot, a.volumes[i], a.xid)
	vb := a.block(paddr)
	if vb == nil || string(vb[32:36]) != "APSB" {
		return nil
	}
	return vb
}

// VolumeList beschreibt alle Volumes des Containers.
func (a *APFS) VolumeList() []APFSVolume {
	var out []APFSVolume
	for i := range a.volumes {
		vb := a.volumeBlock(i)
		if vb == nil {
			continue
		}
		v := APFSVolume{Index: i, Name: cstr(vb[704 : 704+256]), Encrypted: le64(vb, 264)&1 == 0, Snapshots: int(le64(vb, 0xD8))}
		if len(vb) > 0x3C6 {
			v.Role = apfsRole(le16(vb, 0x3C4))
		}
		out = append(out, v)
	}
	return out
}

// preferDataVolume wählt beim Öffnen das Datenvolume, falls vorhanden: Seit macOS 10.15 liegen die
// Benutzerdaten dort, das erste Volume ist das schreibgeschützte System.
func (a *APFS) preferDataVolume() {
	for _, v := range a.VolumeList() {
		if v.Role == "Daten" && v.Index != a.volIdx {
			if a.selectVolume(v.Index) == nil {
				return
			}
		}
	}
}

// FindVolume wählt ein Volume nach Nummer (ab 0) oder Name (ohne Groß-/Kleinschreibung).
func (a *APFS) FindVolume(spec string) error {
	vols := a.VolumeList()
	if n, err := strconv.Atoi(spec); err == nil {
		for _, v := range vols {
			if v.Index == n {
				return a.SelectVolume(n)
			}
		}
	}
	for _, v := range vols {
		if strings.EqualFold(v.Name, spec) {
			return a.SelectVolume(v.Index)
		}
	}
	var names []string
	for _, v := range vols {
		names = append(names, fmt.Sprintf("%d %q", v.Index, v.Name))
	}
	return fmt.Errorf("APFS-Volume %q nicht gefunden – vorhanden: %s", spec, strings.Join(names, ", "))
}

// Snapshots liefert die Snapshots des gewählten Volumes, älteste zuerst.
func (a *APFS) Snapshots() ([]APFSSnapshot, error) {
	vb := a.volumeBlock(a.volIdx)
	if vb == nil {
		return nil, fmt.Errorf("Volume-Superblock nicht gefunden")
	}
	root := le64(vb, 0x98)
	typ := le32(vb, 0x7C)
	if root == 0 {
		return nil, nil
	}
	var out []APFSSnapshot
	var walk func(oid uint64, depth int)
	walk = func(oid uint64, depth int) {
		if depth > 16 {
			return
		}
		p := oid
		if typ&0x40000000 == 0 { // virtuell: über die Objekt-Map des Volumes
			p, _ = a.omapLookup(a.volOmap, oid, a.xid)
		}
		b := a.block(p)
		if b == nil || !validObj(b) {
			return
		}
		es, lvl, ok := nodeEntries(b, int(a.bs))
		if !ok {
			return
		}
		for _, e := range es {
			if lvl > 0 {
				if len(e.val) >= 8 {
					walk(le64(e.val, 0), depth+1)
				}
				continue
			}
			if len(e.key) < 8 || len(e.val) < 50 {
				continue
			}
			kh := le64(e.key, 0)
			if kh>>60 != 1 { // SNAP_METADATA
				continue
			}
			nl := int(le16(e.val, 48))
			name := ""
			if 50+nl <= len(e.val) {
				name = strings.TrimRight(string(e.val[50:50+nl]), "\x00")
			}
			ns := int64(le64(e.val, 16))
			out = append(out, APFSSnapshot{XID: kh & (1<<60 - 1), Name: name, Created: time.Unix(0, ns), sblock: le64(e.val, 8)})
		}
	}
	walk(root, 0)
	sort.Slice(out, func(i, j int) bool { return out[i].XID < out[j].XID })
	return out, nil
}

// SelectSnapshot zeigt das Volume so, wie es zum Zeitpunkt des Snapshots war (Name oder Transaktion).
// Danach listet List den Inhalt des Snapshots; die Suche nach Gelöschtem entfällt.
func (a *APFS) SelectSnapshot(spec string) (*APFSSnapshot, error) {
	snaps, err := a.Snapshots()
	if err != nil {
		return nil, err
	}
	for i := range snaps {
		s := &snaps[i]
		if s.Name != spec && strconv.FormatUint(s.XID, 10) != spec {
			continue
		}
		sb := a.block(s.sblock)
		if sb == nil || string(sb[32:36]) != "APSB" || !validObj(sb) {
			return nil, fmt.Errorf("Superblock des Snapshots %q beschädigt", spec)
		}
		a.rootTree = le64(sb, 136)
		a.viewXID = le64(sb, 16)
		a.snapName = s.Name
		a.DeepScan = false
		return s, nil
	}
	if len(snaps) == 0 {
		return nil, fmt.Errorf("Volume %q hat keine Snapshots", a.volName)
	}
	return nil, fmt.Errorf("Snapshot %q nicht gefunden (%d vorhanden, z. B. %q)", spec, len(snaps), snaps[len(snaps)-1].Name)
}

// lookupXID: Transaktion, deren Stand gelesen wird (Snapshot oder aktuell).
func (a *APFS) lookupXID() uint64 {
	if a.viewXID != 0 {
		return a.viewXID
	}
	return a.xid
}

// ListSnapshot liest den Inhalt des Snapshots spec und vergleicht ihn mit dem aktuellen Stand:
// Dateien, die es heute nicht mehr gibt, sind als gelöscht markiert, heute veränderte bekommen einen
// Hinweis. changedOnly liefert nur diese beiden Gruppen – das, was der Snapshot noch retten kann.
// Danach bleibt der Snapshot gewählt (Recover liest aus ihm).
func (a *APFS) ListSnapshot(spec string, changedOnly bool, progress func(done, total int64)) ([]*FileEntry, *APFSSnapshot, error) {
	deep := a.DeepScan
	a.DeepScan = false
	cur, err := a.List(false, nil)
	a.DeepScan = deep
	if err != nil {
		return nil, nil, err
	}
	type state struct {
		size int64
		mod  time.Time
	}
	now := map[string]state{}
	for _, f := range cur {
		if !f.Deleted && !f.Dir {
			now[f.Path] = state{f.Size, f.Modified}
		}
	}
	snap, err := a.SelectSnapshot(spec)
	if err != nil {
		return nil, nil, err
	}
	files, err := a.List(false, progress)
	if err != nil {
		return nil, snap, err
	}
	var out []*FileEntry
	for _, f := range files {
		if f.Dir {
			if !changedOnly {
				out = append(out, f)
			}
			continue
		}
		f.Chance = "gut (im Snapshot erhalten)"
		st, exists := now[f.Path]
		switch {
		case !exists:
			f.Deleted = true
			f.Chance, f.Note = "gut (seit dem Snapshot gelöscht)", "seit dem Snapshot gelöscht"
		case st.size != f.Size || !st.mod.Equal(f.Modified):
			f.Chance, f.Note = "gut (ältere Fassung im Snapshot)", "ältere Fassung – heute geändert"
		case changedOnly:
			continue
		}
		out = append(out, f)
	}
	return out, snap, nil
}
