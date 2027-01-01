package fsx

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/num"
)

// APFS ist ein geöffneter APFS-Container (erstes bzw. gewähltes Volume).
type APFS struct {
	r         ReaderAt
	off       int64
	bs        int64
	blocks    uint64
	xid       uint64
	omapRoot  uint64 // Container-Objekt-Map (B-Baum-Wurzel, physisch)
	volumes   []uint64
	volName   string
	volOmap   uint64
	rootTree  uint64 // virtuell
	encrypted bool
	cache     map[uint64][]byte // gelesene Blöcke, nur beim gezielten Lesen (browse.go)
	DeepScan  bool              // alle Blöcke nach alten Knoten durchsuchen (Standard: an)

	nxUUID    []byte
	volUUID   []byte
	keylocker [2]uint64 // Container-Schlüsselbund: Block, Anzahl
	volIdx    int
	vek       crypt.SectorCipher // entschlüsselter Volume-Schlüssel (FileVault)
	hint      string
	viewXID   uint64 // ≠ 0: Stand eines Snapshots lesen
	snapName  string
	fusion    *apFusion // Fusion Drive: schnelle + langsame Stufe
}

// fletcher64 nach Apple-Spezifikation (über Bytes 8..Ende).
func fletcher64(b []byte) uint64 {
	var s1, s2 uint64
	for i := 8; i+4 <= len(b); i += 4 {
		s1 = (s1 + uint64(binary.LittleEndian.Uint32(b[i:]))) % 0xFFFFFFFF
		s2 = (s2 + s1) % 0xFFFFFFFF
	}
	c1 := 0xFFFFFFFF - (s1+s2)%0xFFFFFFFF
	c2 := 0xFFFFFFFF - (s1+c1)%0xFFFFFFFF
	return c2<<32 | c1
}

func validObj(b []byte) bool {
	return len(b) >= 32 && binary.LittleEndian.Uint64(b) == fletcher64(b) && binary.LittleEndian.Uint64(b) != 0
}

func (a *APFS) block(n uint64) []byte {
	if n == 0 || (a.blocks > 0 && n >= a.blocks && !a.fusionBlock(n)) {
		return nil
	}
	if b, ok := a.cache[n]; ok {
		return b
	}
	b := read(a.r, a.off+int64(n)*a.bs, int(a.bs))
	if a.cache != nil {
		a.cache[n] = b
	}
	return b
}

// OpenAPFS öffnet einen APFS-Container ab off.
func OpenAPFS(r ReaderAt, off int64) (*APFS, error) {
	return openAPFS(r, off, nil)
}

// openAPFS: t2 ist bei einem Fusion Drive die schon bekannte langsame Stufe.
func openAPFS(r ReaderAt, off int64, t2 ReaderAt) (*APFS, error) {
	b0 := read(r, off, 4096)
	if len(b0) < 4096 || string(b0[32:36]) != "NXSB" {
		return nil, fmt.Errorf("kein APFS-Container")
	}
	a := &APFS{r: r, off: off, bs: int64(le32(b0, 36)), blocks: le64(b0, 40), DeepScan: true}
	if a.bs < 4096 || a.bs > 65536 {
		return nil, fmt.Errorf("unplausible APFS-Blockgröße")
	}
	// neuesten gültigen Checkpoint suchen
	best := b0
	if a.bs != 4096 {
		best = read(r, off, int(a.bs))
	}
	descBase, descBlocks := le64(best, 112), uint64(le32(best, 104)&0x7FFFFFFF)
	if descBlocks > 0 && descBlocks < 1<<16 {
		for i := uint64(0); i < descBlocks; i++ {
			b := a.block(descBase + i)
			if b != nil && string(b[32:36]) == "NXSB" && validObj(b) && le64(b, 16) > le64(best, 16) {
				best = b
			}
		}
	}
	a.xid = le64(best, 16)
	a.blocks = le64(best, 40)
	if le64(best, 64)&apfsIncompatFusion != 0 && len(best) >= 1384 {
		main, err := a.setupFusion(best, t2)
		if err != nil {
			return nil, err
		}
		if main != nil { // die langsame Stufe wurde angegeben – mit der schnellen öffnen
			return openAPFS(main, 0, &offR{a.r, a.off})
		}
	}
	a.nxUUID = append([]byte(nil), best[72:88]...)
	if len(best) >= 1312 {
		a.keylocker = [2]uint64{le64(best, 1296), le64(best, 1304)}
	}
	om := a.block(le64(best, 160))
	if om == nil || !validObj(om) {
		return nil, fmt.Errorf("Container-Objekt-Map beschädigt")
	}
	a.omapRoot = le64(om, 48)
	for i := 0; i < 100; i++ {
		if v := le64(best, 184+8*i); v != 0 {
			a.volumes = append(a.volumes, v)
		}
	}
	if len(a.volumes) == 0 {
		return nil, fmt.Errorf("APFS-Container ohne Volumes")
	}
	if err := a.selectVolume(0); err != nil {
		return nil, err
	}
	a.preferDataVolume()
	return a, nil
}

func (a *APFS) selectVolume(i int) error {
	paddr, _ := a.omapLookup(a.omapRoot, a.volumes[i], a.xid)
	vb := a.block(paddr)
	if vb == nil || string(vb[32:36]) != "APSB" {
		return fmt.Errorf("Volume-Superblock nicht gefunden")
	}
	a.volOmap = 0
	if om := a.block(le64(vb, 128)); om != nil && validObj(om) {
		a.volOmap = le64(om, 48)
	}
	a.rootTree = le64(vb, 136)
	a.encrypted = le64(vb, 264)&1 == 0 // APFS_FS_UNENCRYPTED nicht gesetzt
	a.volName = cstr(vb[704 : 704+256])
	a.volUUID = append([]byte(nil), vb[240:256]...)
	a.volIdx, a.vek = i, nil
	a.viewXID, a.snapName = 0, ""
	return nil
}

// Volumes liefert die Anzahl der Volumes.
func (a *APFS) Volumes() int { return len(a.volumes) }

// Kind liefert "APFS".
func (a *APFS) Kind() string {
	name := a.volName
	if a.fusion != nil {
		name += ", Fusion Drive"
		if a.fusion.t2 == nil {
			name += " ohne HDD-Stufe"
		}
	}
	if a.snapName != "" {
		return "APFS (" + name + ", Snapshot „" + a.snapName + "“)"
	}
	return "APFS (" + name + ")"
}

type btEntry struct{ key, val []byte }

// nodeEntries liest Schlüssel/Werte eines B-Baum-Knotens.
func nodeEntries(b []byte, bs int) (entries []btEntry, level int, ok bool) {
	return nodeEntriesSized(b, bs, 16, 16)
}

// nodeEntriesSized wie nodeEntries, mit den festen Schlüssel-/Wertgrößen des Baums
// (Objekt-Map: 16/16, Fusion-Mittelbaum: 8/16).
func nodeEntriesSized(b []byte, bs, fixedKey, fixedVal int) (entries []btEntry, level int, ok bool) {
	if len(b) < 56 {
		return nil, 0, false
	}
	flags := le16(b, 32)
	level = int(le16(b, 34))
	n := num.Len(le32(b, 36))
	tOff, tLen := int(le16(b, 40)), int(le16(b, 42))
	toc := 56 + tOff
	keyStart := 56 + tOff + tLen
	valEnd := bs
	if flags&1 != 0 {
		valEnd = bs - 40
	}
	fixed := flags&4 != 0
	if n > 10000 || keyStart > len(b) || valEnd > len(b) {
		return nil, 0, false
	}
	for i := 0; i < n; i++ {
		var ko, kl, vo, vl int
		if fixed {
			e := toc + 4*i
			if e+4 > len(b) {
				return nil, 0, false
			}
			ko, vo = int(le16(b, e)), int(le16(b, e+2))
			kl, vl = fixedKey, fixedVal
			if level > 0 {
				vl = 8
			}
		} else {
			e := toc + 8*i
			if e+8 > len(b) {
				return nil, 0, false
			}
			ko, kl, vo, vl = int(le16(b, e)), int(le16(b, e+2)), int(le16(b, e+4)), int(le16(b, e+6))
		}
		ks, vs := keyStart+ko, valEnd-vo
		if ks+kl > len(b) || vs < 0 || vs+vl > len(b) || vo == 0xFFFF {
			continue
		}
		entries = append(entries, btEntry{b[ks : ks+kl], b[vs : vs+vl]})
	}
	return entries, level, true
}

// omapLookup liefert physische Adresse und Flags von oid (neueste Version ≤ xid).
func (a *APFS) omapLookup(root, oid, xid uint64) (uint64, uint32) {
	node := root
	for depth := 0; depth < 16; depth++ {
		b := a.block(node)
		if b == nil || !validObj(b) {
			return 0, 0
		}
		es, lvl, ok := nodeEntries(b, int(a.bs))
		if !ok {
			return 0, 0
		}
		var cand []byte
		for _, e := range es {
			if len(e.key) < 16 {
				continue
			}
			ko, kx := le64(e.key, 0), le64(e.key, 8)
			if ko < oid || (ko == oid && kx <= xid) {
				cand = e.val
			} else {
				break
			}
		}
		if cand == nil {
			return 0, 0
		}
		if lvl == 0 {
			// Blattwert: flags u32, size u32, paddr u64 – passenden Schlüssel prüfen
			for _, e := range es {
				if le64(e.key, 0) == oid && le64(e.key, 8) <= xid {
					cand = e.val
				}
			}
			if len(cand) < 16 {
				return 0, 0
			}
			return le64(cand, 8), le32(cand, 0)
		}
		node = le64(cand, 0)
	}
	return 0, 0
}

// ---------- Dateisystem-Datensätze ----------

type apInode struct {
	id, parent, dstream uint64
	name                string
	mode                uint16
	size                int64
	mtime               time.Time
	atime, ctime, crt   time.Time
	xid                 uint64
	bsdFlags            uint32
}

type apExtent struct {
	logical, length, phys uint64
	xid                   uint64
	crypto                uint64 // XTS-Tweak-Basis (verschlüsselte Volumes)
}

// apXattr ist ein erweitertes Attribut (eingebettet oder als eigener Datenstrom).
type apXattr struct {
	data   []byte
	stream uint64 // Objekt-ID des Datenstroms (0 = eingebettet)
	size   int64
	xid    uint64
}

type apDrec struct {
	parent, file uint64
	name         string
	xid          uint64
}

type apIndex struct {
	versions map[uint64][]*apInode // alle gesehenen Inode-Versionen
	extVers  map[uint64][]apExtent // dstream → alle Extent-Versionen
	inodes   map[uint64]*apInode
	extents  map[uint64]map[uint64]apExtent // dstream → logisch → Extent
	drecs    map[uint64]*apDrec             // file id → Name
	xattrs   map[uint64]map[string]*apXattr // Objekt → Attributname → Wert
}

func newIndex() *apIndex {
	return &apIndex{versions: map[uint64][]*apInode{}, extVers: map[uint64][]apExtent{}, inodes: map[uint64]*apInode{}, extents: map[uint64]map[uint64]apExtent{}, drecs: map[uint64]*apDrec{}, xattrs: map[uint64]map[string]*apXattr{}}
}

func (ix *apIndex) addRecord(k, v []byte, xid uint64) {
	if len(k) < 8 {
		return
	}
	hdr := le64(k, 0)
	id := hdr & (1<<60 - 1)
	typ := hdr >> 60
	switch typ {
	case 3: // Inode
		if len(v) < 92 {
			return
		}
		in := &apInode{id: id, parent: le64(v, 0), dstream: le64(v, 8), mode: le16(v, 80), xid: xid, bsdFlags: le32(v, 68)}
		in.crt, in.mtime = time.Unix(0, int64(le64(v, 16))), time.Unix(0, int64(le64(v, 24)))
		in.ctime, in.atime = time.Unix(0, int64(le64(v, 32))), time.Unix(0, int64(le64(v, 40)))
		// erweiterte Felder: Name (4) und Datenstrom (8)
		n := int(le16(v, 92))
		data := 96 + 4*n
		for i := 0; i < n && 96+4*i+4 <= len(v); i++ {
			t := v[96+4*i]
			sz := int(le16(v, 96+4*i+2))
			if data+sz > len(v) {
				break
			}
			switch t {
			case 4:
				in.name = cstr(v[data : data+sz])
			case 8:
				if sz >= 8 {
					in.size = int64(le64(v, data))
				}
			}
			data += (sz + 7) &^ 7
		}
		if old, ok := ix.inodes[id]; !ok || old.xid <= xid {
			ix.inodes[id] = in
		}
		dup := false
		for _, v := range ix.versions[id] {
			if v.xid == xid {
				dup = true
			}
		}
		if !dup {
			ix.versions[id] = append(ix.versions[id], in)
		}
	case 8: // Datei-Extent
		if len(k) < 16 || len(v) < 16 {
			return
		}
		e := apExtent{logical: le64(k, 8), length: le64(v, 0) & (1<<56 - 1), phys: le64(v, 8), xid: xid}
		if len(v) >= 24 {
			e.crypto = le64(v, 16)
		}
		ix.extVers[id] = append(ix.extVers[id], e)
		m := ix.extents[id]
		if m == nil {
			m = map[uint64]apExtent{}
			ix.extents[id] = m
		}
		if old, ok := m[e.logical]; !ok || old.xid <= xid {
			m[e.logical] = e
		}
	case 4: // erweitertes Attribut
		if len(k) < 10 || len(v) < 4 {
			return
		}
		nl := int(le16(k, 8))
		if 10+nl > len(k) {
			return
		}
		name := cstr(k[10 : 10+nl])
		flags, dl := le16(v, 0), int(le16(v, 2))
		if 4+dl > len(v) {
			return
		}
		x := &apXattr{xid: xid}
		if flags&1 != 0 && dl >= 16 { // XATTR_DATA_STREAM: Objekt-ID + j_dstream
			x.stream = le64(v, 4)
			x.size = int64(le64(v, 12))
		} else {
			x.data = append([]byte(nil), v[4:4+dl]...)
			x.size = int64(dl)
		}
		m := ix.xattrs[id]
		if m == nil {
			m = map[string]*apXattr{}
			ix.xattrs[id] = m
		}
		if old, ok := m[name]; !ok || old.xid <= xid {
			m[name] = x
		}
	case 9: // Verzeichniseintrag (gehasht oder einfach)
		if len(v) < 8 || len(k) < 12 {
			return
		}
		var name string
		if nl := int(le32(k, 8) & 0x3FF); 12+nl <= len(k) && nl > 0 {
			name = cstr(k[12 : 12+nl])
		} else if nl := int(le16(k, 8)); 10+nl <= len(k) {
			name = cstr(k[10 : 10+nl])
		}
		fid := le64(v, 0)
		if old, ok := ix.drecs[fid]; !ok || old.xid <= xid {
			ix.drecs[fid] = &apDrec{parent: id, file: fid, name: name, xid: xid}
		}
	}
}

// treeNode liest und prüft einen Knoten des Dateisystem-Baums.
func (a *APFS) treeNode(oid uint64) []byte {
	p, fl := a.omapLookup(a.volOmap, oid, a.lookupXID())
	b := a.block(p)
	if b != nil && fl&4 != 0 && a.vek != nil { // OMAP_VAL_ENCRYPTED
		b = a.decryptMeta(b, p)
	}
	if b == nil || !validObj(b) {
		return nil
	}
	return b
}

// walkTree liest alle Datensätze des aktuellen Dateisystem-Baums.
func (a *APFS) walkTree(ix *apIndex) {
	var walk func(oid uint64, depth int)
	walk = func(oid uint64, depth int) {
		if depth > 16 {
			return
		}
		b := a.treeNode(oid)
		if b == nil {
			return
		}
		es, lvl, ok := nodeEntries(b, int(a.bs))
		if !ok {
			return
		}
		xid := le64(b, 16)
		for _, e := range es {
			if lvl > 0 {
				if len(e.val) >= 8 {
					walk(le64(e.val, 0), depth+1)
				}
				continue
			}
			ix.addRecord(e.key, e.val, xid)
		}
	}
	walk(a.rootTree, 0)
}

// scanAll durchsucht alle Blöcke nach (auch veralteten) Dateisystem-Knoten.
func (a *APFS) scanAll(ix *apIndex, progress func(int64, int64)) {
	const batch = 256
	for blk := uint64(1); blk < a.blocks; blk += batch {
		n := uint64(batch)
		if blk+n > a.blocks {
			n = a.blocks - blk
		}
		buf := read(a.r, a.off+int64(blk)*a.bs, int(int64(n)*a.bs))
		for i := 0; int64(i+1)*a.bs <= int64(len(buf)); i++ {
			b := buf[int64(i)*a.bs : int64(i+1)*a.bs]
			if a.vek != nil && !validObj(b) {
				b = a.decryptMeta(b, blk+uint64(i))
			}
			typ := le32(b, 24) & 0xFFFF
			sub := le32(b, 28)
			if (typ != 2 && typ != 3) || sub != 0x0E || !validObj(b) {
				continue
			}
			es, lvl, ok := nodeEntries(b, int(a.bs))
			if !ok || lvl != 0 {
				continue
			}
			xid := le64(b, 16)
			for _, e := range es {
				ix.addRecord(e.key, e.val, xid)
			}
		}
		if progress != nil && blk%(batch*64) == 1 {
			progress(int64(blk), int64(a.blocks))
		}
	}
}

// List liefert Dateien; gelöschte und frühere Versionen aus alten Knoten.
func (a *APFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	if a.encrypted && a.vek == nil {
		if err := a.unlockInteractive(); err != nil {
			return nil, err
		}
	}
	live := newIndex()
	a.walkTree(live)
	hist := newIndex()
	if a.DeepScan {
		a.scanAll(hist, progress)
	}
	nameOf := func(id uint64) (string, uint64) {
		if d := live.drecs[id]; d != nil {
			return d.name, d.parent
		}
		if in := live.inodes[id]; in != nil && in.name != "" {
			return in.name, in.parent
		}
		if d := hist.drecs[id]; d != nil {
			return d.name, d.parent
		}
		if in := hist.inodes[id]; in != nil {
			return in.name, in.parent
		}
		return "", 0
	}
	pathOf := func(id uint64) string {
		var parts []string
		for k := 0; k < 64 && id > 2; k++ {
			n, p := nameOf(id)
			if n == "" {
				parts = append([]string{fmt.Sprintf("$Verwaist/obj_%d", id)}, parts...)
				break
			}
			parts = append([]string{n}, parts...)
			id = p
		}
		return "/" + strings.Join(parts, "/")
	}
	var out []*FileEntry
	var addWith func(in *apInode, ix *apIndex, del bool, note string, exts map[uint64]apExtent)
	add := func(in *apInode, ix *apIndex, del bool, note string) {
		addWith(in, ix, del, note, nil)
	}
	_ = add
	addWith = func(in *apInode, ix *apIndex, del bool, note string, exts map[uint64]apExtent) {
		if in.mode&0xF000 != 0x8000 {
			return
		}
		fe := &FileEntry{ID: in.id, Deleted: del, Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.crt, Size: in.size, Note: note, fs: a}
		info := &apFile{}
		fe.extra = info
		fe.Name, _ = nameOf(in.id)
		if fe.Name == "" {
			fe.Name = fmt.Sprintf("obj_%d", in.id)
		}
		fe.Path = pathOf(in.id)
		if exts == nil {
			exts = ix.extents[in.dstream]
		}
		if len(exts) == 0 {
			exts = live.extents[in.dstream]
		}
		fe.setAPFSExtents(info, exts)
		a.attachCompression(fe, info, in, ix, live)
		if !del {
			fe.Chance = "vorhanden"
		} else if len(fe.Runs) == 0 && fe.Size > 0 && info.cmp == nil {
			fe.Chance = "verloren (keine Extents gefunden)"
		} else {
			fe.Chance = "gut (Copy-on-Write-Kopie)"
		}
		out = append(out, fe)
	}
	if !deletedOnly {
		for _, in := range live.inodes {
			add(in, live, false, "")
		}
	}
	for id, vers := range hist.versions {
		cur := live.inodes[id]
		sort.Slice(vers, func(i, j int) bool { return vers[i].xid < vers[j].xid })
		seenContent := map[string]bool{}
		for vi, in := range vers {
			// Extents zum Zeitpunkt dieser Version: je logischer Adresse die neueste mit xid ≤ Version
			exts := map[uint64]apExtent{}
			limit := uint64(1<<63 - 1)
			if vi+1 < len(vers) {
				limit = vers[vi+1].xid - 1
			}
			for _, e := range hist.extVers[in.dstream] {
				if e.xid > limit {
					continue
				}
				if old, ok := exts[e.logical]; !ok || old.xid < e.xid {
					exts[e.logical] = e
				}
			}
			sig := fmt.Sprintf("%d/%v", in.size, exts)
			if seenContent[sig] {
				continue
			}
			seenContent[sig] = true
			if cur == nil {
				if vi == len(vers)-1 {
					addWith(in, hist, true, "gelöscht – aus veraltetem B-Baum-Knoten", exts)
				} else {
					addWith(in, hist, true, fmt.Sprintf("frühere Version einer gelöschten Datei (Transaktion %d)", in.xid), exts)
				}
				continue
			}
			if in.xid >= cur.xid {
				continue // aktueller Stand
			}
			addWith(in, hist, true, fmt.Sprintf("frühere Version (Transaktion %d)", in.xid), exts)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	a.markFusionMissing(out)
	return out, nil
}

func (fe *FileEntry) setAPFSExtents(info *apFile, exts map[uint64]apExtent) {
	for _, e := range sortedExtents(exts) {
		fe.Runs = append(fe.Runs, Run{LCN: int64(e.phys), Length: int64(e.length)}) // Länge in Bytes
		fe.xfsExt = append(fe.xfsExt, xfsExt{off: e.logical, block: e.phys, count: e.length})
		info.exts = append(info.exts, e)
	}
}

// Recover schreibt eine Datei – entschlüsselt (FileVault) und dekomprimiert
// (zlib, LZVN, LZFSE) bei Bedarf.
func (a *APFS) Recover(f *FileEntry, w io.Writer) error {
	if f.Size < 0 || f.Size > int64(a.blocks)*a.bs*64 {
		return fmt.Errorf("unplausible Dateigröße")
	}
	info, _ := f.extra.(*apFile)
	if info == nil { // z. B. aus Carving/Fremdquelle: nur Extents
		info = &apFile{}
		for _, e := range f.xfsExt {
			info.exts = append(info.exts, apExtent{logical: e.off, phys: e.block, length: e.count})
		}
	}
	if info.cmp != nil {
		return a.decompress(info, f.Size, w)
	}
	s := a.stream(info.exts, f.Size)
	if err := copyStream(w, s, f.Size); err != nil {
		return err
	}
	return gapErr(s.missing)
}

func init() {
	extraOpeners["APFS"] = func(r ReaderAt, off int64) (Lister, error) { return OpenAPFS(r, off) }
}
