package fsx

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/num"
	"github.com/flexit01/festplatten/internal/zstd"
)

// Btrfs liest ein btrfs-Dateisystem – auch über mehrere Geräte (SINGLE, DUP,
// RAID0/1/1C3/1C4/10/5/6; RAID5 mit einem, RAID6 mit zwei fehlenden Geräten), z. B. von
// Synology-/Netgear-NAS, openSUSE oder Fedora. Gelöschte Dateien und frühere
// Versionen werden – wie bei APFS – aus alten Copy-on-Write-Knoten gewonnen.
type Btrfs struct {
	devs     map[uint64]ReaderAt // devid → Gerät (Offset 0 = Anfang des Mitglieds)
	ndevs    int
	sb       []byte
	fsid     []byte
	nodesize int
	sector   int
	csumType uint16
	chunks   []btrfsChunk
	label    string
	DeepScan bool
	subs     map[uint64]uint64 // nur beim gezielten Lesen (browse.go), wie nodes
	nodes    map[uint64][]byte
}

type btrfsChunk struct {
	logical, length uint64
	typ             uint64
	stripeLen       uint64
	sub             int
	stripes         []btrfsStripe
}

type btrfsStripe struct{ dev, off uint64 }

// Profile (Chunk-Typ-Bits)
const (
	bgRAID0   = 1 << 3
	bgRAID1   = 1 << 4
	bgDUP     = 1 << 5
	bgRAID10  = 1 << 6
	bgRAID5   = 1 << 7
	bgRAID6   = 1 << 8
	bgRAID1C3 = 1 << 9
	bgRAID1C4 = 1 << 10
)

// BtrfsMembers liefert weitere Geräte eines btrfs-Verbunds (fsid) – von der
// Anwendung gesetzt (Laufwerksliste, --member-Angaben). nil = nur ein Gerät.
var BtrfsMembers func(fsid []byte) []ReaderAt

// offReader verschiebt einen ReaderAt.
type offReader struct {
	r   ReaderAt
	off int64
}

func (o offReader) ReadAt(p []byte, off int64) (int, error) { return o.r.ReadAt(p, o.off+off) }

type btrfsKey struct {
	obj uint64
	typ uint8
	off uint64
}

const (
	btInodeItem  = 1
	btInodeRef   = 12
	btDirItem    = 84
	btDirIndex   = 96
	btExtentData = 108
	btRootItem   = 132
	btChunkItem  = 228
	btFSTree     = 5
)

func parseKey(b []byte) btrfsKey {
	return btrfsKey{binary.LittleEndian.Uint64(b), b[8], binary.LittleEndian.Uint64(b[9:])}
}

// OpenBtrfs öffnet das Dateisystem ab off.
func OpenBtrfs(r ReaderAt, off int64) (*Btrfs, error) {
	sb := read(r, off+0x10000, 4096)
	if len(sb) < 4096 || string(sb[0x40:0x48]) != "_BHRfS_M" {
		return nil, errors.New("kein btrfs")
	}
	b := &Btrfs{devs: map[uint64]ReaderAt{}, sb: sb, fsid: sb[0x20:0x30], nodesize: num.Len(le32(sb, 0x94)), sector: num.Len(le32(sb, 0x90)),
		csumType: le16(sb, 0xC4), label: cstr(sb[0x12B : 0x12B+256]), DeepScan: true}
	if b.nodesize < 4096 || b.nodesize > 65536 || b.sector < 512 || b.sector > 65536 {
		return nil, errors.New("btrfs: unplausible Knotengröße")
	}
	b.devs[le64(sb, 0xC9)] = offReader{r, off}
	b.ndevs = int(le64(sb, 0x88))
	if b.ndevs > 1 && BtrfsMembers != nil {
		for _, m := range BtrfsMembers(b.fsid) {
			msb := read(m, 0x10000, 4096)
			if len(msb) == 4096 && string(msb[0x40:0x48]) == "_BHRfS_M" && bytes.Equal(msb[0x20:0x30], b.fsid) {
				if _, ok := b.devs[le64(msb, 0xC9)]; !ok {
					b.devs[le64(msb, 0xC9)] = m
				}
			}
		}
	}
	// Bootstrap: Chunks aus dem Superblock
	arr := sb[0x32B : 0x32B+int(minU32(le32(sb, 0xA0), 2048))]
	for p := 0; p+17+48 <= len(arr); {
		k := parseKey(arr[p:])
		n := b.addChunk(k, arr[p+17:])
		if n == 0 {
			break
		}
		p += 17 + n
	}
	if len(b.chunks) == 0 {
		return nil, errors.New("btrfs: keine Chunk-Zuordnung im Superblock")
	}
	// vollständiger Chunk-Baum
	b.walk(le64(sb, 0x58), 0, func(k btrfsKey, v []byte) {
		if k.typ == btChunkItem {
			b.addChunk(k, v)
		}
	})
	return b, nil
}

func minU32(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}

// addChunk liest ein CHUNK_ITEM und liefert seine Länge.
func (b *Btrfs) addChunk(k btrfsKey, v []byte) int {
	if k.typ != btChunkItem || len(v) < 48 {
		return 0
	}
	ns := int(le16(v, 44))
	if ns == 0 || 48+32*ns > len(v) {
		return 0
	}
	c := btrfsChunk{logical: k.off, length: le64(v, 0), stripeLen: le64(v, 16), typ: le64(v, 24), sub: int(le16(v, 46))}
	for i := 0; i < ns; i++ {
		c.stripes = append(c.stripes, btrfsStripe{dev: le64(v, 48+32*i), off: le64(v, 56+32*i)})
	}
	if c.stripeLen == 0 || c.stripeLen > 1<<30 {
		c.stripeLen = 64 << 10
	}
	for _, o := range b.chunks {
		if o.logical == c.logical {
			return 48 + 32*ns
		}
	}
	b.chunks = append(b.chunks, c)
	sort.Slice(b.chunks, func(i, j int) bool { return b.chunks[i].logical < b.chunks[j].logical })
	return 48 + 32*ns
}

// chunkAt liefert den Chunk zu einer logischen Adresse.
func (b *Btrfs) chunkAt(logical uint64) *btrfsChunk {
	i := sort.Search(len(b.chunks), func(i int) bool { return b.chunks[i].logical+b.chunks[i].length > logical })
	if i < len(b.chunks) && b.chunks[i].logical <= logical {
		return &b.chunks[i]
	}
	return nil
}

// errStripe: Alle vorhandenen Kopien eines Bereichs sind unlesbar.
var errStripe = errors.New("btrfs: Bereich nicht lesbar")

// readStripe liest von einem Stripe; false, wenn das Gerät fehlt oder der Bereich nicht lesbar ist. Dann kommen die
// zweite Kopie oder die Parität dran.
func (b *Btrfs) readStripe(st btrfsStripe, p []byte, off uint64) bool {
	d := b.devs[st.dev]
	if d == nil {
		return false
	}
	k, _ := d.ReadAt(p, int64(st.off+off))
	return k == len(p)
}

// readChunk liest p ab Chunk-Offset co; p überschreitet keine Stripe-Grenze.
func (b *Btrfs) readChunk(c *btrfsChunk, p []byte, co uint64) error {
	sl := c.stripeLen
	n := uint64(len(c.stripes))
	in := co % sl
	sn := co / sl
	switch {
	case c.typ&bgRAID0 != 0:
		if b.readStripe(c.stripes[sn%n], p, (sn/n)*sl+in) {
			return nil
		}
	case c.typ&bgRAID10 != 0:
		sub := uint64(c.sub)
		if sub == 0 {
			sub = 2
		}
		f := n / sub
		base := (sn % f) * sub
		for m := uint64(0); m < sub && base+m < n; m++ {
			if b.readStripe(c.stripes[base+m], p, (sn/f)*sl+in) {
				return nil
			}
		}
	case c.typ&(bgRAID5|bgRAID6) != 0:
		np := uint64(1)
		if c.typ&bgRAID6 != 0 {
			np = 2
		}
		if n <= np {
			break
		}
		nd := n - np
		full := sn / nd
		di := sn % nd
		devOff := full*sl + in
		idx := (full + di) % n
		if b.readStripe(c.stripes[idx], p, devOff) {
			return nil
		}
		// Gerät fehlt: aus den übrigen Stripes und P (XOR) bzw. Q (Reed-Solomon) rekonstruieren
		return b.rebuildStripe(c, p, full, devOff, di, nd, np)
	default: // SINGLE, DUP, RAID1, RAID1C3/C4: erste vorhandene Kopie
		for _, st := range c.stripes {
			if b.readStripe(st, p, co) {
				return nil
			}
		}
	}
	for _, st := range c.stripes {
		if b.devs[st.dev] == nil {
			return fmt.Errorf("btrfs: benötigtes Gerät fehlt (%d von %d Geräten vorhanden)", len(b.devs), b.ndevs)
		}
	}
	return errStripe
}

func (b *Btrfs) csumOK(n []byte) bool {
	switch b.csumType {
	case 0:
		c := crc32.Checksum(n[32:], crc32.MakeTable(crc32.Castagnoli))
		return le32(n, 0) == c
	case 2:
		h := sha256.Sum256(n[32:])
		return bytes.Equal(h[:], n[:32])
	case 3:
		return bytes.Equal(crypt.Blake2bSum(32, n[32:]), n[:32])
	}
	return true // xxhash: nicht geprüft (Adresse und fsid werden trotzdem geprüft)
}

// node liest einen Baumknoten (logische Adresse) und prüft ihn.
func (b *Btrfs) node(logical uint64) []byte {
	n := make([]byte, b.nodesize)
	if b.readLogical(n, logical) != nil || !b.validNode(n, logical) {
		return nil
	}
	return n
}

func (b *Btrfs) validNode(n []byte, logical uint64) bool {
	return bytes.Equal(n[0x20:0x30], b.fsid) && le64(n, 0x30) == logical && b.csumOK(n)
}

// leafItems ruft f für alle Einträge eines Blattknotens auf.
func (b *Btrfs) leafItems(n []byte, f func(k btrfsKey, v []byte)) {
	cnt := num.Len(le32(n, 0x60))
	for i := 0; i < cnt && 0x65+25*(i+1) <= len(n); i++ {
		it := n[0x65+25*i:]
		k := parseKey(it)
		o, s := num.Len(le32(it, 17)), num.Len(le32(it, 21))
		if 0x65+o+s > len(n) || o < 0 || s < 0 {
			continue
		}
		f(k, n[0x65+o:0x65+o+s])
	}
}

// walk durchläuft einen Baum ab root (logisch).
func (b *Btrfs) walk(root uint64, depth int, f func(k btrfsKey, v []byte)) {
	if depth > 10 {
		return
	}
	n := b.node(root)
	if n == nil {
		return
	}
	if n[0x64] == 0 {
		b.leafItems(n, f)
		return
	}
	cnt := num.Len(le32(n, 0x60))
	for i := 0; i < cnt && 0x65+33*(i+1) <= len(n); i++ {
		b.walk(le64(n, 0x65+33*i+17), depth+1, f)
	}
}

// Kind liefert die Bezeichnung.
func (b *Btrfs) Kind() string {
	k := "btrfs"
	if b.label != "" {
		k += " (" + b.label + ")"
	}
	if b.ndevs > 1 {
		k += fmt.Sprintf(" – %d von %d Geräten", len(b.devs), b.ndevs)
	}
	return k
}

// ---------- Dateisystem-Datensätze ----------

type btInode struct {
	id, gen uint64
	size    int64
	mode    uint32
	mtime   time.Time
	atime   time.Time
	ctime   time.Time
	otime   time.Time
	tree    uint64
	transid uint64
	nodeGen uint64
}

type btExtent struct {
	off      uint64 // Dateioffset
	typ      uint8  // 0 inline, 1 regulär, 2 vorbelegt
	comp     uint8
	inline   []byte
	disk     uint64 // logisch (0 = Lücke)
	diskLen  uint64
	dataOff  uint64
	numBytes uint64
	ramBytes uint64
	gen      uint64
}

type btName struct {
	parent uint64
	name   string
	gen    uint64
}

type btIndex struct {
	inodes  map[uint64]*btInode
	vers    map[uint64][]*btInode
	names   map[uint64]*btName
	extents map[uint64]map[uint64]btExtent
	extVers map[uint64][]btExtent
}

func newBtIndex() *btIndex {
	return &btIndex{inodes: map[uint64]*btInode{}, vers: map[uint64][]*btInode{}, names: map[uint64]*btName{},
		extents: map[uint64]map[uint64]btExtent{}, extVers: map[uint64][]btExtent{}}
}

// add verarbeitet einen Eintrag eines Dateisystembaums (tree = Subvolume-ID, gen = Knotengeneration).
func (ix *btIndex) add(tree, gen uint64, k btrfsKey, v []byte) {
	id := tree<<40 | k.obj // eindeutig über Subvolumes
	switch k.typ {
	case btInodeItem:
		if len(v) < 160 {
			return
		}
		in := &btInode{id: k.obj, gen: le64(v, 0), transid: le64(v, 8), size: int64(le64(v, 16)), mode: le32(v, 52), tree: tree, nodeGen: gen}
		bt := func(o int) time.Time { return time.Unix(int64(le64(v, o)), int64(le32(v, o+8))) }
		in.atime, in.ctime, in.mtime, in.otime = bt(112), bt(124), bt(136), bt(148)
		if old, ok := ix.inodes[id]; !ok || old.nodeGen <= gen {
			ix.inodes[id] = in
		}
		for _, o := range ix.vers[id] {
			if o.transid == in.transid && o.size == in.size {
				return
			}
		}
		ix.vers[id] = append(ix.vers[id], in)
	case btInodeRef:
		if len(v) < 10 {
			return
		}
		nl := int(le16(v, 8))
		if 10+nl > len(v) {
			return
		}
		nm := &btName{parent: k.off, name: string(v[10 : 10+nl]), gen: gen}
		if old, ok := ix.names[id]; !ok || old.gen <= gen {
			ix.names[id] = nm
		}
	case btDirIndex, btDirItem:
		if len(v) < 30 {
			return
		}
		child := le64(v, 0)
		nl := int(le16(v, 27))
		if v[8] != btInodeItem || 30+nl > len(v) {
			return
		}
		cid := tree<<40 | child
		if _, ok := ix.names[cid]; !ok {
			ix.names[cid] = &btName{parent: k.obj, name: string(v[30 : 30+nl]), gen: gen}
		}
	case btExtentData:
		if len(v) < 21 {
			return
		}
		e := btExtent{off: k.off, gen: gen, ramBytes: le64(v, 8), comp: v[16], typ: v[20]}
		if e.typ == 0 {
			e.inline = append([]byte(nil), v[21:]...)
		} else if len(v) >= 53 {
			e.disk, e.diskLen, e.dataOff, e.numBytes = le64(v, 21), le64(v, 29), le64(v, 37), le64(v, 45)
		} else {
			return
		}
		m := ix.extents[id]
		if m == nil {
			m = map[uint64]btExtent{}
			ix.extents[id] = m
		}
		if old, ok := m[e.off]; !ok || old.gen <= gen {
			m[e.off] = e
		}
		ix.extVers[id] = append(ix.extVers[id], e)
	}
}

// subvolumes liefert Subvolume-ID → Wurzelknoten (FS_TREE = 5 und ≥ 256).
func (b *Btrfs) subvolumes() map[uint64]uint64 {
	out := map[uint64]uint64{}
	gens := map[uint64]uint64{}
	b.walk(le64(b.sb, 0x50), 0, func(k btrfsKey, v []byte) {
		if k.typ == btRootItem && (k.obj == btFSTree || (k.obj >= 256 && k.obj < 1<<40)) && len(v) >= 239 {
			g := le64(v, 160)
			if g >= gens[k.obj] {
				gens[k.obj] = g
				out[k.obj] = le64(v, 176)
			}
		}
	})
	return out
}

// List liefert alle Dateien (deletedOnly: nur gelöschte und frühere Versionen).
func (b *Btrfs) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	live := newBtIndex()
	subs := b.subvolumes()
	if len(subs) == 0 {
		return nil, errors.New("btrfs: kein Dateisystembaum gefunden")
	}
	for id, root := range subs {
		id := id
		b.walk(root, 0, func(k btrfsKey, v []byte) { live.add(id, 0, k, v) })
	}
	hist := newBtIndex()
	if b.DeepScan {
		b.scan(hist, progress)
	}
	nameOf := func(id uint64) *btName {
		if n := live.names[id]; n != nil {
			return n
		}
		return hist.names[id]
	}
	pathOf := func(id uint64) string {
		tree := id >> 40
		var parts []string
		for i := 0; i < 64; i++ {
			n := nameOf(id)
			if n == nil {
				if id&(1<<40-1) != 256 {
					parts = append([]string{fmt.Sprintf("$Verwaist/inode_%d", id&(1<<40-1))}, parts...)
				}
				break
			}
			parts = append([]string{n.name}, parts...)
			if n.parent == 256 || n.parent == id&(1<<40-1) {
				break
			}
			id = tree<<40 | n.parent
		}
		p := "/" + strings.Join(parts, "/")
		if tree != btFSTree {
			p = fmt.Sprintf("/@subvol_%d%s", tree, p)
		}
		return p
	}
	var out []*FileEntry
	add := func(id uint64, in *btInode, del bool, note string, exts map[uint64]btExtent) {
		if in.mode&0xF000 != 0x8000 {
			return
		}
		fe := b.fileEntry(id, in, pathOf(id), exts)
		fe.Deleted, fe.Note = del, note
		switch {
		case !del:
			fe.Chance = "vorhanden"
		case len(exts) == 0 && in.size > 0:
			fe.Chance = "verloren (keine Extents gefunden)"
		default:
			fe.Chance = "gut (Copy-on-Write-Kopie)"
		}
		out = append(out, fe)
	}
	if !deletedOnly {
		for id, in := range live.inodes {
			add(id, in, false, "", live.extents[id])
		}
	}
	for id, vers := range hist.vers {
		cur := live.inodes[id]
		sort.Slice(vers, func(i, j int) bool { return vers[i].nodeGen < vers[j].nodeGen })
		seen := map[string]bool{}
		for vi, in := range vers {
			if cur != nil && in.transid >= cur.transid {
				continue
			}
			limit := uint64(1<<63 - 1)
			if vi+1 < len(vers) {
				limit = vers[vi+1].nodeGen - 1 // Extents der nächsten Version (gleiche Generation) ausschließen
			}
			exts := map[uint64]btExtent{}
			for _, e := range hist.extVers[id] {
				if e.gen > limit {
					continue
				}
				if old, ok := exts[e.off]; !ok || old.gen < e.gen {
					exts[e.off] = e
				}
			}
			sig := extSig(in.size, exts)
			if seen[sig] || (in.size == 0 && (cur != nil || vi < len(vers)-1)) || (cur != nil && sig == extSig(cur.size, live.extents[id])) {
				continue // identisch mit anderer Version bzw. dem aktuellen Stand, oder leer
			}
			seen[sig] = true
			switch {
			case cur == nil && vi == len(vers)-1:
				add(id, in, true, "gelöscht – aus veraltetem B-Baum-Knoten", exts)
			case cur == nil:
				add(id, in, true, fmt.Sprintf("frühere Version einer gelöschten Datei (Generation %d)", in.nodeGen), exts)
			default:
				add(id, in, true, fmt.Sprintf("frühere Version (Generation %d)", in.nodeGen), exts)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (b *Btrfs) fileEntry(id uint64, in *btInode, path string, exts map[uint64]btExtent) *FileEntry {
	fe := &FileEntry{ID: id, Path: path, Size: in.size, Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.otime, fs: b}
	fe.Name = path[strings.LastIndex(path, "/")+1:]
	var list []btExtent
	for _, e := range exts {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].off < list[j].off })
	fe.extra = list
	return fe
}

// extSig beschreibt den Inhalt einer Dateiversion unabhängig von Generationsnummern.
func extSig(size int64, m map[uint64]btExtent) string {
	keys := make([]uint64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d", size)
	for _, k := range keys {
		e := m[k]
		fmt.Fprintf(&sb, "|%d:%d:%d:%d:%d:%x", e.off, e.disk, e.dataOff, e.numBytes, e.comp, e.inline)
	}
	return sb.String()
}

// scan durchsucht alle Metadaten-Chunks nach (auch veralteten) Blattknoten von Dateisystembäumen.
func (b *Btrfs) scan(ix *btIndex, progress func(int64, int64)) {
	var total, done int64
	meta := func(c btrfsChunk) bool { return c.typ&(2|4) != 0 } // System/Metadaten
	for _, c := range b.chunks {
		if meta(c) {
			total += int64(c.length)
		}
	}
	for _, c := range b.chunks {
		if !meta(c) {
			continue
		}
		const batch = 64
		for o := uint64(0); o < c.length; o += uint64(b.nodesize * batch) {
			n := uint64(b.nodesize * batch)
			if o+n > c.length {
				n = c.length - o
			}
			buf := make([]byte, n)
			if b.readLogical(buf, c.logical+o) != nil {
				continue
			}
			for i := 0; (i+1)*b.nodesize <= len(buf); i++ {
				nd := buf[i*b.nodesize : (i+1)*b.nodesize]
				if nd[0x64] != 0 || !bytes.Equal(nd[0x20:0x30], b.fsid) {
					continue
				}
				owner := le64(nd, 0x58)
				if owner != btFSTree && (owner < 256 || owner >= 1<<40) {
					continue
				}
				if !b.validNode(nd, c.logical+o+uint64(i*b.nodesize)) {
					continue
				}
				gen := le64(nd, 0x50)
				b.leafItems(nd, func(k btrfsKey, v []byte) { ix.add(owner, gen, k, v) })
			}
			done += int64(n)
			if progress != nil && (o/uint64(b.nodesize*batch))%256 == 0 {
				progress(done, total)
			}
		}
	}
}

// Recover schreibt den Dateiinhalt (inline, regulär, zlib-/LZO-komprimiert, Lücken).
func (b *Btrfs) Recover(f *FileEntry, w io.Writer) error {
	exts, _ := f.extra.([]btExtent)
	if f.Size < 0 || f.Size > 1<<44 {
		return errors.New("unplausible Dateigröße")
	}
	c := newContent(w, f.Size)
	for i := range exts {
		e := &exts[i]
		if c.full() {
			break
		}
		if int64(e.off) < c.pos {
			continue // überlappend (ältere Version) – überspringen
		}
		if err := c.zero(int64(e.off) - c.pos); err != nil {
			return err
		}
		if err := b.copyExtent(c, e); err != nil {
			return err
		}
	}
	return c.finish(true)
}

func (b *Btrfs) copyExtent(c *content, e *btExtent) error {
	if e.typ != 0 {
		if e.disk == 0 || e.typ == 2 { // Lücke bzw. vorbelegt (liest als Nullen)
			return c.zero(int64(e.numBytes))
		}
		if e.comp == 0 {
			return b.copyLogical(c, e.disk+e.dataOff, c.clip(int64(e.numBytes)))
		}
	}
	raw := e.inline
	if e.typ != 0 {
		if e.diskLen > 1<<27 || e.ramBytes > 1<<27 {
			return errors.New("komprimiertes Extent unplausibel groß")
		}
		raw = make([]byte, e.diskLen)
		if err := b.readLogical(raw, e.disk); errors.Is(err, errStripe) {
			return c.lose(int64(e.numBytes)) // Aus einem lückenhaften Paket käme nur Unsinn heraus
		} else if err != nil {
			return err
		}
	}
	data, err := b.decomp(e.comp, raw, int(e.ramBytes))
	if err != nil {
		return fmt.Errorf("Extent bei %d: %v", e.off, err)
	}
	if e.typ != 0 {
		data = data[minI64(int64(e.dataOff), int64(len(data))):]
		data = data[:minI64(int64(e.numBytes), int64(len(data)))]
	}
	return c.emit(data)
}

func (b *Btrfs) readLogical(p []byte, logical uint64) error {
	for done := 0; done < len(p); {
		l := logical + uint64(done)
		c := b.chunkAt(l)
		if c == nil {
			return fmt.Errorf("logische Adresse %d nicht zugeordnet", l)
		}
		co := l - c.logical
		n := uint64(len(p) - done)
		if rest := c.length - co; n > rest {
			n = rest
		}
		if rest := c.stripeLen - co%c.stripeLen; n > rest { // nie über eine Stripe-Grenze
			n = rest
		}
		if err := b.readChunk(c, p[done:done+int(n)], co); err != nil {
			return err
		}
		done += int(n)
	}
	return nil
}

func (b *Btrfs) copyLogical(c *content, logical uint64, n int64) error {
	buf := make([]byte, minI64(1<<20, n))
	for n > 0 {
		p := buf[:minI64(n, int64(len(buf)))]
		if err := b.readLogical(p, logical); errors.Is(err, errStripe) {
			c.missing += b.salvage(p, logical)
		} else if err != nil {
			return err
		}
		if err := c.emit(p); err != nil {
			return err
		}
		logical += uint64(len(p))
		n -= int64(len(p))
	}
	return nil
}

// salvage liest p in kleinen Stücken; was auch so nicht geht, wird zu Nullen.
func (b *Btrfs) salvage(p []byte, logical uint64) (missing int64) {
	for len(p) > 0 {
		q := p[:minI64(salvageBlock, int64(len(p)))]
		if b.readLogical(q, logical) != nil {
			copy(q, zeroBlock[:])
			missing += int64(len(q))
		}
		p = p[len(q):]
		logical += uint64(len(q))
	}
	return missing
}

func (b *Btrfs) decomp(comp uint8, data []byte, ram int) ([]byte, error) {
	switch comp {
	case 0:
		return data, nil
	case 1:
		zr, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(io.LimitReader(zr, int64(ram)+1))
	case 2:
		return b.lzoDecomp(data, ram)
	case 3:
		return zstd.Decode(data, ram+4096)
	}
	return nil, fmt.Errorf("unbekannte Kompression %d", comp)
}

// lzoDecomp: btrfs-LZO-Rahmen (Gesamtlänge, dann Segmente je Sektor; Segmentköpfe
// überschreiten keine Sektorgrenze).
func (b *Btrfs) lzoDecomp(d []byte, ram int) ([]byte, error) {
	if len(d) < 4 {
		return nil, errLZO
	}
	total := num.Len(le32(d, 0))
	if total > len(d) || total < 4 {
		total = len(d)
	}
	var out []byte
	p := 4
	for p+4 <= total && len(out) < ram {
		if rem := b.sector - p%b.sector; rem < 4 {
			p += rem
			continue
		}
		sl := num.Len(le32(d, p))
		p += 4
		if sl <= 0 || p+sl > total {
			return out, errLZO
		}
		seg, err := lzo1xDecompress(d[p:p+sl], b.sector)
		if err != nil {
			return out, err
		}
		out = append(out, seg...)
		p += sl
	}
	return out, nil
}

func init() {
	extraOpeners["btrfs"] = func(r ReaderAt, off int64) (Lister, error) { return OpenBtrfs(r, off) }
}

// ---------- RAID5/6-Rekonstruktion ----------

// GF(2^8) mit Polynom 0x11D (wie Linux-md und btrfs RAID6), Generator g = 2.
var gfE, gfL = func() ([512]byte, [256]int) {
	var e [512]byte
	var l [256]int
	x := 1
	for i := 0; i < 255; i++ {
		e[i] = byte(x)
		l[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		e[i] = e[i-255]
	}
	return e, l
}()

func gfMulB(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfE[gfL[a]+gfL[b]]
}

// gfPowB liefert g^k (k auch negativ).
func gfPowB(k int) byte { return gfE[((k%255)+255)%255] }

func gfInvB(a byte) byte { return gfE[(255-gfL[a])%255] }

// rebuildStripe stellt Daten-Stripe di eines vollen Stripes wieder her:
// eine fehlende Platte über P (oder Q), zwei fehlende (RAID6) über P und Q.
func (b *Btrfs) rebuildStripe(c *btrfsChunk, p []byte, full, devOff, di, nd, np uint64) error {
	n := uint64(len(c.stripes))
	l := len(p)
	data := make([][]byte, nd)
	var missing []int
	for i := uint64(0); i < nd; i++ {
		buf := make([]byte, l)
		if b.readStripe(c.stripes[(full+i)%n], buf, devOff) {
			data[i] = buf
		} else {
			missing = append(missing, int(i))
		}
	}
	var P, Q []byte
	if buf := make([]byte, l); b.readStripe(c.stripes[(full+nd)%n], buf, devOff) {
		P = buf
	}
	if np == 2 {
		if buf := make([]byte, l); b.readStripe(c.stripes[(full+nd+1)%n], buf, devOff) {
			Q = buf
		}
	}
	x := int(di)
	if data[x] != nil {
		copy(p, data[x])
		return nil
	}
	switch {
	case len(missing) == 1 && P != nil: // D_x = P ⊕ übrige Daten
		copy(p, P)
		for i, d := range data {
			if i != x {
				for k := range p {
					p[k] ^= d[k]
				}
			}
		}
		return nil
	case len(missing) == 1 && Q != nil: // D_x = g^-x · (Q ⊕ Σ g^i·D_i)
		qx := append([]byte(nil), Q...)
		for i, d := range data {
			if i == x {
				continue
			}
			gi := gfPowB(i)
			for k := range qx {
				qx[k] ^= gfMulB(gi, d[k])
			}
		}
		inv := gfPowB(-x)
		for k := range p {
			p[k] = gfMulB(inv, qx[k])
		}
		return nil
	case len(missing) == 2 && P != nil && Q != nil:
		a, y := missing[0], missing[1]
		pxy := append([]byte(nil), P...)
		qxy := append([]byte(nil), Q...)
		for i, d := range data {
			if i == a || i == y {
				continue
			}
			gi := gfPowB(i)
			for k := range pxy {
				pxy[k] ^= d[k]
				qxy[k] ^= gfMulB(gi, d[k])
			}
		}
		// D_a = (g^(y-a)·Pxy ⊕ g^-a·Qxy) / (g^(y-a) ⊕ 1),  D_y = Pxy ⊕ D_a
		gya := gfPowB(y - a)
		ga := gfPowB(-a)
		den := gfInvB(gya ^ 1)
		for k := range p {
			da := gfMulB(den, gfMulB(gya, pxy[k])^gfMulB(ga, qxy[k]))
			if x == a {
				p[k] = da
			} else {
				p[k] = pxy[k] ^ da
			}
		}
		return nil
	}
	if len(b.devs) >= int(b.ndevs) {
		return errStripe
	}
	return fmt.Errorf("btrfs RAID%d: zu viele Geräte fehlen (%d von %d vorhanden)", map[uint64]int{1: 5, 2: 6}[np], len(b.devs), b.ndevs)
}
