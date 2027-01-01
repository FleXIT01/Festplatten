package fsx

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// DirEntry ist ein vorhandener Eintrag in einem Ordner.
type DirEntry struct {
	Name string
	ID   uint64
	File bool // sicher kein Ordner
}

// Browser öffnet gezielt einzelne Ordner und Dateien. List liest dagegen das ganze Dateisystem samt den Spuren gelöschter
// Dateien, das dauert auf großen Laufwerken Minuten.
type Browser interface {
	Root() uint64
	ReadDir(id uint64) ([]DirEntry, error) // ErrNoDir: kein Ordner; sonst beschädigt
	File(id uint64, name, path string) (*FileEntry, error)
}

// ErrNoDir: Der Eintrag ist kein Ordner.
var ErrNoDir = errors.New("kein Ordner")

var errNoEntry = errors.New("Eintrag nicht lesbar")

// LiveOnly schaltet die Suche nach gelöschten Dateien ab, wo sie List verlangsamt.
func LiveOnly(l Lister) {
	switch x := l.(type) {
	case *APFS:
		x.DeepScan = false
	case *Btrfs:
		x.DeepScan = false
	}
}

func dots(name string) bool { return name == "." || name == ".." }

// ---------- ext2/3/4 ----------

// Root liefert die Kennung des Wurzelordners.
func (e *Ext) Root() uint64 { return 2 }

// ReadDir liest einen Ordner.
func (e *Ext) ReadDir(id uint64) ([]DirEntry, error) {
	in := parseInode(e.inode(uint32(id)))
	if in == nil || id > uint64(e.inodes) {
		return nil, errNoEntry
	}
	if !in.isDir {
		return nil, ErrNoDir
	}
	runs, ok := e.runs(in)
	if !ok {
		return nil, errNoEntry
	}
	var out []DirEntry
	left := 1 << 16
	for _, r := range runs {
		for b := int64(0); r.LCN >= 0 && b < r.Length && left > 0; b++ {
			left--
			blk := read(e.r, e.off+(r.LCN+b)*e.bs, int(e.bs))
			if int64(len(blk)) < e.bs {
				return out, errNoEntry
			}
			for _, d := range e.parseDirBlock(blk) {
				if !d.deleted && !dots(d.name) {
					out = append(out, DirEntry{d.name, uint64(d.ino), d.ftype != 0 && d.ftype != 2})
				}
			}
		}
	}
	return out, nil
}

// File liefert eine vorhandene Datei.
func (e *Ext) File(id uint64, name, path string) (*FileEntry, error) {
	if fe := e.entry(uint32(id), name, path, false); fe != nil {
		return fe, nil
	}
	return nil, errNoEntry
}

// ---------- XFS ----------

// Root liefert die Kennung des Wurzelordners.
func (x *XFS) Root() uint64 { return x.rootIno }

// ReadDir liest einen Ordner.
func (x *XFS) ReadDir(id uint64) ([]DirEntry, error) {
	in := x.readInode(id)
	if in == nil {
		return nil, errNoEntry
	}
	if in.mode&0xF000 != 0x4000 {
		return nil, ErrNoDir
	}
	var out []DirEntry
	for _, d := range x.dirEntries(in) {
		if !d.deleted && !dots(d.name) {
			out = append(out, DirEntry{Name: d.name, ID: d.ino})
		}
	}
	if len(out) == 0 && in.format != 1 {
		return nil, errNoEntry
	}
	return out, nil
}

// File liefert eine vorhandene Datei.
func (x *XFS) File(id uint64, name, path string) (*FileEntry, error) {
	in := x.readInode(id)
	if in == nil || in.mode == 0 {
		return nil, errNoEntry
	}
	return x.entry(id, in, name, path, false), nil
}

// ---------- F2FS ----------

// Root liefert die Kennung des Wurzelordners.
func (f *F2FS) Root() uint64 { return uint64(f.rootIno) }

// ReadDir liest einen Ordner.
func (f *F2FS) ReadDir(id uint64) ([]DirEntry, error) {
	in := f.readInode(uint32(id))
	if in == nil {
		return nil, errNoEntry
	}
	if in.mode&0xF000 != 0x4000 {
		return nil, ErrNoDir
	}
	var out []DirEntry
	for _, d := range f.dirEntries(in) {
		if !dots(d.name) && d.ino != 0 {
			out = append(out, DirEntry{Name: d.name, ID: uint64(d.ino), File: d.typ == 1})
		}
	}
	return out, nil
}

// File liefert eine vorhandene Datei.
func (f *F2FS) File(id uint64, name, path string) (*FileEntry, error) {
	in := f.readInode(uint32(id))
	if in == nil {
		return nil, errNoEntry
	}
	return f.entry(in, name, path, false, f.liveNode), nil
}

// ---------- NTFS ----------

// Root liefert die Kennung des Wurzelordners.
func (n *NTFS) Root() uint64 { return 5 }

// allAttrs liefert die Attribute eines Datensatzes samt denen aus Erweiterungsdatensätzen (Attributliste).
func (n *NTFS) allAttrs(id uint64) (base, ext []attr, err error) {
	rec, err := n.record(int64(id))
	if err != nil {
		return nil, nil, err
	}
	base = attrs(rec)
	for i := range base {
		if base[i].typ != 0x20 {
			continue
		}
		list, err := n.attrBytes([]attr{base[i]}, 1<<20)
		if err != nil {
			return nil, nil, err
		}
		seen := map[uint64]bool{id: true}
		for p := 0; p+26 <= len(list); {
			l := int(le16(list, p+4))
			if l < 26 || p+l > len(list) {
				break
			}
			ref := le64(list, p+16) & 0xFFFFFFFFFFFF
			p += l
			if seen[ref] {
				continue
			}
			seen[ref] = true
			r, err := n.record(int64(ref))
			if err != nil {
				return nil, nil, err
			}
			if le64(r, 32)&0xFFFFFFFFFFFF == id {
				ext = append(ext, attrs(r)...)
			}
		}
	}
	return base, ext, nil
}

// attrBytes liest ein Attribut, das auch in mehrere Teile zerlegt sein kann.
func (n *NTFS) attrBytes(parts []attr, max int64) ([]byte, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	sort.SliceStable(parts, func(a, b int) bool { return parts[a].startVCN < parts[b].startVCN })
	size := parts[0].realSize
	if size < 0 || size > max {
		return nil, fmt.Errorf("unplausible Attributgröße %d", size)
	}
	if !parts[0].nonRes {
		return parts[0].value, nil
	}
	var runs []Run
	for _, p := range parts {
		runs = append(runs, p.runs...)
	}
	var b strings.Builder
	err := n.readRuns(n.validRuns(runs), &b, size, 0)
	return []byte(b.String()), err
}

// ReadDir liest einen Ordner über seinen Index ($I30).
func (n *NTFS) ReadDir(id uint64) ([]DirEntry, error) {
	base, ext, err := n.allAttrs(id)
	if err != nil {
		return nil, err
	}
	var root []byte
	var alloc, bitmap []attr
	for _, a := range append(base, ext...) {
		if a.name != "$I30" {
			continue
		}
		switch a.typ {
		case 0x90:
			root = a.value
		case 0xA0:
			alloc = append(alloc, a)
		case 0xB0:
			bitmap = append(bitmap, a)
		}
	}
	if root == nil {
		return nil, ErrNoDir
	}
	if len(root) < 32 {
		return nil, errNoEntry
	}
	out, ok := ntfsIndex(nil, root, 16)
	if len(alloc) > 0 && ok {
		out, ok = n.indexBlocks(out, int64(le32(root, 8)), alloc, bitmap)
	}
	if !ok {
		return out, errNoEntry
	}
	return out, nil
}

// indexBlocks liest die belegten Blöcke eines großen Ordners.
func (n *NTFS) indexBlocks(out []DirEntry, size int64, alloc, bitmap []attr) ([]DirEntry, bool) {
	if size < 512 || size > 1<<16 || size%512 != 0 {
		return out, false
	}
	data, err := n.attrBytes(alloc, 256<<20)
	used, err2 := n.attrBytes(bitmap, 1<<20)
	ok := err == nil && err2 == nil
	for i := int64(0); (i+1)*size <= int64(len(data)); i++ {
		if i/8 < int64(len(used)) && used[i/8]&(1<<uint(i%8)) == 0 || i/8 >= int64(len(used)) && len(used) > 0 {
			continue
		}
		b := data[i*size : (i+1)*size]
		if ntfsFixup(b, "INDX") != nil {
			ok = false
			continue
		}
		var fine bool
		out, fine = ntfsIndex(out, b, 24)
		ok = ok && fine
	}
	return out, ok
}

// ntfsIndex liest die Einträge hinter dem Indexkopf an Stelle h. Kurze DOS-Namen (8.3) zählen nicht.
func ntfsIndex(out []DirEntry, b []byte, h int) ([]DirEntry, bool) {
	from, to := int64(le32(b, h)), int64(le32(b, h+4))
	if from < 16 || to > int64(len(b)-h) || from > to {
		return out, false
	}
	b = b[h+int(from) : h+int(to)]
	for p := 0; p+16 <= len(b); {
		l, key, flags := int(le16(b, p+8)), int(le16(b, p+10)), le16(b, p+12)
		if flags&2 != 0 { // letzter Eintrag
			return out, true
		}
		if l < 16 || p+l > len(b) || key < 66 || 16+key > l {
			return out, false
		}
		k := b[p+16 : p+16+key]
		id := le64(b, p) & 0xFFFFFFFFFFFF
		if nl := int(k[64]); 66+2*nl <= len(k) && k[65] != 2 && id >= 16 {
			out = append(out, DirEntry{UTF16(k[66 : 66+2*nl]), id, le32(k, 56)&0x10000000 == 0})
		}
		p += l
	}
	return out, false
}

// File liefert eine vorhandene Datei.
func (n *NTFS) File(id uint64, name, path string) (*FileEntry, error) {
	rec, err := n.record(int64(id))
	if err != nil {
		return nil, err
	}
	base, ext, err := n.allAttrs(id)
	if err != nil {
		return nil, err
	}
	flags := le16(rec, 22)
	_, fe, data := ntfsRecord(base, flags&1 != 0, flags&2 != 0, le16(rec, 16))
	fe.ID, fe.Name, fe.Path, fe.fs = id, name, path, n
	fe.setNTFSData(data)
	var xs []ntfsPart
	for _, a := range ext {
		if a.typ == 0x80 && a.name == "" && a.nonRes {
			xs = append(xs, ntfsPart{a.runs, a.startVCN, a.realSize, a.initSize, a.flags, a.compUnit})
		}
	}
	if fe.Resident == nil {
		fe.addParts(xs)
	}
	return fe, nil
}

// ---------- btrfs ----------

func (k btrfsKey) less(o btrfsKey) bool {
	if k.obj != o.obj {
		return k.obj < o.obj
	}
	if k.typ != o.typ {
		return k.typ < o.typ
	}
	return k.off < o.off
}

// cachedNode hebt Knoten auf: Schnappschüsse teilen sich fast alle.
func (b *Btrfs) cachedNode(logical uint64) []byte {
	if n, ok := b.nodes[logical]; ok {
		return n
	}
	if b.nodes == nil || len(b.nodes) >= 2048 {
		b.nodes = map[uint64][]byte{}
	}
	n := b.node(logical)
	b.nodes[logical] = n
	return n
}

// search ruft f für alle Einträge von lo bis hi auf und liest dafür nur die nötigen Knoten.
func (b *Btrfs) search(root uint64, lo, hi btrfsKey, depth int, f func(k btrfsKey, v []byte)) bool {
	n := b.cachedNode(root)
	if n == nil || depth > 10 {
		return false
	}
	if n[0x64] == 0 {
		b.leafItems(n, func(k btrfsKey, v []byte) {
			if !k.less(lo) && !hi.less(k) {
				f(k, v)
			}
		})
		return true
	}
	cnt, ok := int(le32(n, 0x60)&0xFFFF), true
	for i := 0; i < cnt && 0x65+33*(i+1) <= len(n); i++ {
		if hi.less(parseKey(n[0x65+33*i:])) {
			break
		}
		if i+1 < cnt && 0x65+33*(i+2) <= len(n) && !lo.less(parseKey(n[0x65+33*(i+1):])) {
			continue
		}
		ok = b.search(le64(n, 0x65+33*i+17), lo, hi, depth+1, f) && ok
	}
	return ok
}

// Root steht für das Hauptvolume, in dem ReadDir wie List auch alle Subvolumes zeigt.
func (b *Btrfs) Root() uint64 { return 0 }

// tree liefert den Baum eines Subvolumes.
func (b *Btrfs) tree(id uint64) (uint64, bool) {
	if b.subs == nil {
		b.subs = b.subvolumes()
	}
	r, ok := b.subs[id]
	return r, ok
}

// ReadDir liest einen Ordner.
func (b *Btrfs) ReadDir(id uint64) ([]DirEntry, error) {
	var out []DirEntry
	if id == 0 {
		id = btFSTree<<40 | 256
		b.tree(btFSTree)
		for s := range b.subs {
			if s != btFSTree {
				out = append(out, DirEntry{Name: fmt.Sprintf("@subvol_%d", s), ID: s<<40 | 256})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	}
	root, ok := b.tree(id >> 40)
	if !ok {
		return out, errNoEntry
	}
	dir := id & (1<<40 - 1)
	isDir := false
	ok = b.search(root, btrfsKey{dir, btInodeItem, 0}, btrfsKey{dir, btDirIndex, 1<<64 - 1}, 0, func(k btrfsKey, v []byte) {
		if k.typ == btInodeItem && len(v) >= 160 {
			isDir = le32(v, 52)&0xF000 == 0x4000
		}
		if k.typ != btDirIndex {
			return
		}
		if len(v) < 30 || v[8] != btInodeItem || 30+int(le16(v, 27)) > len(v) {
			return // v[8] zeigt sonst auf ein Subvolume, das steht schon oben
		}
		out = append(out, DirEntry{string(v[30 : 30+int(le16(v, 27))]), id&^(1<<40-1) | le64(v, 0), v[29] != 2})
	})
	if !ok {
		return out, errNoEntry
	}
	if !isDir {
		return out, ErrNoDir
	}
	return out, nil
}

// File liefert eine vorhandene Datei.
func (b *Btrfs) File(id uint64, name, path string) (*FileEntry, error) {
	tree, obj := id>>40, id&(1<<40-1)
	root, ok := b.tree(tree)
	if !ok {
		return nil, errNoEntry
	}
	ix := newBtIndex()
	b.search(root, btrfsKey{obj, 0, 0}, btrfsKey{obj, btExtentData, 1<<64 - 1}, 0, func(k btrfsKey, v []byte) { ix.add(tree, 0, k, v) })
	in := ix.inodes[id]
	if in == nil || in.mode&0xF000 != 0x8000 {
		return nil, errNoEntry
	}
	fe := b.fileEntry(id, in, path, ix.extents[id])
	fe.Name, fe.Chance = name, "vorhanden"
	return fe, nil
}

// ---------- APFS ----------

// apKey ordnet wie der Baum: zuerst die Objektnummer, dann die Art.
func apKey(k []byte) (id, typ uint64) {
	if len(k) < 8 {
		return 0, 0
	}
	h := le64(k, 0)
	return h & (1<<60 - 1), h >> 60
}

func apLess(id, typ, id2, typ2 uint64) bool { return id < id2 || id == id2 && typ < typ2 }

// search liest alle Datensätze eines Objekts von Art lo bis hi.
func (a *APFS) search(oid uint64, id, lo, hi uint64, depth int, f func(k, v []byte)) bool {
	if depth > 16 {
		return false
	}
	b := a.treeNode(oid)
	if b == nil {
		return false
	}
	es, lvl, ok := nodeEntries(b, int(a.bs))
	if !ok {
		return false
	}
	for i, e := range es {
		ki, kt := apKey(e.key)
		if apLess(id, hi, ki, kt) {
			break
		}
		if lvl == 0 {
			if !apLess(ki, kt, id, lo) {
				f(e.key, e.val)
			}
			continue
		}
		if i+1 < len(es) {
			if ni, nt := apKey(es[i+1].key); apLess(ni, nt, id, lo) {
				continue
			}
		}
		ok = len(e.val) >= 8 && a.search(le64(e.val, 0), id, lo, hi, depth+1, f) && ok
	}
	return ok
}

// Root liefert die Kennung des Wurzelordners.
func (a *APFS) Root() uint64 { return 2 }

// browse hebt ab jetzt gelesene Blöcke auf.
func (a *APFS) browse() {
	if a.cache == nil || len(a.cache) > 8192 {
		a.cache = map[uint64][]byte{}
	}
}

// ReadDir liest einen Ordner.
func (a *APFS) ReadDir(id uint64) ([]DirEntry, error) {
	if a.encrypted && a.vek == nil {
		return nil, errNoEntry
	}
	a.browse()
	var out []DirEntry
	isDir := false
	ok := a.search(a.rootTree, id, 3, 9, 0, func(k, v []byte) {
		ix := newIndex()
		ix.addRecord(k, v, 0)
		if in := ix.inodes[id]; in != nil {
			isDir = in.mode&0xF000 == 0x4000
		}
		for fid, d := range ix.drecs {
			typ := uint16(0)
			if len(v) >= 18 {
				typ = le16(v, 16) & 15
			}
			out = append(out, DirEntry{d.name, fid, typ != 0 && typ != 4})
		}
	})
	if !ok {
		return out, errNoEntry
	}
	if !isDir {
		return out, ErrNoDir
	}
	return out, nil
}

// File liefert eine vorhandene Datei.
func (a *APFS) File(id uint64, name, path string) (*FileEntry, error) {
	if a.encrypted && a.vek == nil {
		return nil, errNoEntry
	}
	a.browse()
	ix := newIndex()
	add := func(k, v []byte) { ix.addRecord(k, v, 0) }
	a.search(a.rootTree, id, 0, 15, 0, add)
	in := ix.inodes[id]
	if in == nil || in.mode&0xF000 != 0x8000 {
		return nil, errNoEntry
	}
	streams := map[uint64]bool{}
	if in.dstream != id {
		streams[in.dstream] = true
	}
	for _, x := range ix.xattrs[id] {
		if x.stream != 0 {
			streams[x.stream] = true
		}
	}
	for s := range streams {
		a.search(a.rootTree, s, 8, 8, 0, add)
	}
	fe := &FileEntry{ID: id, Name: name, Path: path, Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.crt, Size: in.size, Chance: "vorhanden", fs: a}
	info := &apFile{}
	fe.extra = info
	fe.setAPFSExtents(info, ix.extents[in.dstream])
	a.attachCompression(fe, info, in, ix, ix)
	a.markFusionMissing([]*FileEntry{fe})
	return fe, nil
}
