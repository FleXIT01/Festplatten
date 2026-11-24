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
)

// Btrfs liest ein btrfs-Dateisystem (ein Gerät: SINGLE/DUP-Profile), z. B. von
// Synology-/Netgear-NAS, openSUSE oder Fedora. Gelöschte Dateien und frühere
// Versionen werden – wie bei APFS – aus alten Copy-on-Write-Knoten gewonnen.
type Btrfs struct {
	r        ReaderAt
	off      int64
	sb       []byte
	fsid     []byte
	nodesize int
	sector   int
	csumType uint16
	chunks   []btrfsChunk
	label    string
	DeepScan bool
}

type btrfsChunk struct {
	logical, length, phys uint64
}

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
	b := &Btrfs{r: r, off: off, sb: sb, fsid: sb[0x20:0x30], nodesize: int(le32(sb, 0x94)), sector: int(le32(sb, 0x90)),
		csumType: le16(sb, 0xC4), label: cstr(sb[0x12B : 0x12B+256]), DeepScan: true}
	if b.nodesize < 4096 || b.nodesize > 65536 || b.sector < 512 || b.sector > 65536 {
		return nil, errors.New("btrfs: unplausible Knotengröße")
	}
	if n := le64(sb, 0x88); n > 1 {
		return nil, fmt.Errorf("btrfs über %d Geräte wird nicht unterstützt (RAID zuerst mit 'fpt raid' zusammensetzen)", n)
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
	c := btrfsChunk{logical: k.off, length: le64(v, 0), phys: le64(v, 48+8)}
	for _, o := range b.chunks {
		if o.logical == c.logical {
			return 48 + 32*ns
		}
	}
	b.chunks = append(b.chunks, c)
	sort.Slice(b.chunks, func(i, j int) bool { return b.chunks[i].logical < b.chunks[j].logical })
	return 48 + 32*ns
}

// phys bildet eine logische Adresse auf das Gerät ab (-1 = unbekannt).
func (b *Btrfs) phys(logical uint64) int64 {
	i := sort.Search(len(b.chunks), func(i int) bool { return b.chunks[i].logical+b.chunks[i].length > logical })
	if i < len(b.chunks) && b.chunks[i].logical <= logical {
		c := b.chunks[i]
		return b.off + int64(c.phys+(logical-c.logical))
	}
	return -1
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
	p := b.phys(logical)
	if p < 0 {
		return nil
	}
	n := read(b.r, p, b.nodesize)
	if len(n) < b.nodesize || !b.validNode(n, logical) {
		return nil
	}
	return n
}

func (b *Btrfs) validNode(n []byte, logical uint64) bool {
	return bytes.Equal(n[0x20:0x30], b.fsid) && le64(n, 0x30) == logical && b.csumOK(n)
}

// leafItems ruft f für alle Einträge eines Blattknotens auf.
func (b *Btrfs) leafItems(n []byte, f func(k btrfsKey, v []byte)) {
	cnt := int(le32(n, 0x60))
	for i := 0; i < cnt && 0x65+25*(i+1) <= len(n); i++ {
		it := n[0x65+25*i:]
		k := parseKey(it)
		o, s := int(le32(it, 17)), int(le32(it, 21))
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
	cnt := int(le32(n, 0x60))
	for i := 0; i < cnt && 0x65+33*(i+1) <= len(n); i++ {
		b.walk(le64(n, 0x65+33*i+17), depth+1, f)
	}
}

// Kind liefert die Bezeichnung.
func (b *Btrfs) Kind() string {
	if b.label != "" {
		return "btrfs (" + b.label + ")"
	}
	return "btrfs"
}

// ---------- Dateisystem-Datensätze ----------

type btInode struct {
	id, gen uint64
	size    int64
	mode    uint32
	mtime   time.Time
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
		in.mtime = time.Unix(int64(le64(v, 136)), int64(le32(v, 144)))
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
		fe := &FileEntry{ID: id, Path: pathOf(id), Size: in.size, Deleted: del, Modified: in.mtime, Note: note, fs: b}
		fe.Name = fe.Path[strings.LastIndex(fe.Path, "/")+1:]
		var list []btExtent
		for _, e := range exts {
			list = append(list, e)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].off < list[j].off })
		fe.extra = list
		switch {
		case !del:
			fe.Chance = "vorhanden"
		case len(list) == 0 && in.size > 0:
			fe.Chance = "verloren (keine Extents gefunden)"
		default:
			fe.Chance = "gut (Copy-on-Write-Kopie)"
		}
		for _, e := range list {
			if e.comp == 3 {
				fe.Note = joinNote(fe.Note, "zstd-komprimiert (nicht unterstützt)")
				break
			}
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
			if seen[sig] || (cur != nil && (in.size == 0 || sig == extSig(cur.size, live.extents[id]))) {
				continue // identisch mit anderer Version bzw. dem aktuellen Stand, oder leer
			}
			seen[sig] = true
			switch {
			case cur == nil && vi == len(vers)-1:
				add(id, in, true, "gelöscht – aus veraltetem B-Baum-Knoten", exts)
			case cur == nil:
				add(id, in, true, fmt.Sprintf("frühere Version einer gelöschten Datei (Generation %d)", in.transid), exts)
			default:
				add(id, in, true, fmt.Sprintf("frühere Version (Generation %d)", in.transid), exts)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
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
	for _, c := range b.chunks {
		total += int64(c.length)
	}
	for _, c := range b.chunks {
		const batch = 64
		for o := uint64(0); o < c.length; o += uint64(b.nodesize * batch) {
			n := uint64(b.nodesize * batch)
			if o+n > c.length {
				n = c.length - o
			}
			buf := read(b.r, b.off+int64(c.phys+o), int(n))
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
	var pos int64
	size := f.Size
	if size < 0 || size > 1<<44 {
		return errors.New("unplausible Dateigröße")
	}
	zero := func(n int64) error {
		for n > 0 {
			k := n
			if k > 1<<20 {
				k = 1 << 20
			}
			if _, err := w.Write(make([]byte, k)); err != nil {
				return err
			}
			n -= k
		}
		return nil
	}
	for _, e := range exts {
		if int64(e.off) >= size {
			break
		}
		if int64(e.off) > pos {
			if err := zero(int64(e.off) - pos); err != nil {
				return err
			}
			pos = int64(e.off)
		} else if int64(e.off) < pos {
			continue // überlappend (ältere Version) – überspringen
		}
		var data []byte
		var err error
		switch {
		case e.typ == 0:
			data, err = b.decomp(e.comp, e.inline, int(e.ramBytes))
		case e.disk == 0 || e.typ == 2: // Lücke bzw. vorbelegt (liest als Nullen)
			n := int64(e.numBytes)
			if pos+n > size {
				n = size - pos
			}
			if err := zero(n); err != nil {
				return err
			}
			pos += n
			continue
		case e.comp == 0:
			n := int64(e.numBytes)
			if pos+n > size {
				n = size - pos
			}
			if err := b.copyLogical(w, e.disk+e.dataOff, n); err != nil {
				return err
			}
			pos += n
			continue
		default:
			if e.diskLen > 1<<27 || e.ramBytes > 1<<27 {
				return errors.New("komprimiertes Extent unplausibel groß")
			}
			raw := make([]byte, e.diskLen)
			if err := b.readLogical(raw, e.disk); err != nil {
				return err
			}
			data, err = b.decomp(e.comp, raw, int(e.ramBytes))
			if err == nil {
				if e.dataOff > uint64(len(data)) {
					data = nil
				} else {
					data = data[e.dataOff:]
					if uint64(len(data)) > e.numBytes {
						data = data[:e.numBytes]
					}
				}
			}
		}
		if err != nil {
			return fmt.Errorf("Extent bei %d: %v", e.off, err)
		}
		if pos+int64(len(data)) > size {
			data = data[:size-pos]
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		pos += int64(len(data))
	}
	if pos < size {
		return zero(size - pos)
	}
	return nil
}

func (b *Btrfs) readLogical(p []byte, logical uint64) error {
	for done := 0; done < len(p); {
		ph := b.phys(logical + uint64(done))
		if ph < 0 {
			return fmt.Errorf("logische Adresse %d nicht zugeordnet", logical+uint64(done))
		}
		// bis zum Chunk-Ende lesen
		n := len(p) - done
		i := sort.Search(len(b.chunks), func(i int) bool { return b.chunks[i].logical+b.chunks[i].length > logical+uint64(done) })
		if rest := b.chunks[i].logical + b.chunks[i].length - (logical + uint64(done)); uint64(n) > rest {
			n = int(rest)
		}
		k, _ := b.r.ReadAt(p[done:done+n], ph)
		for j := k; j < n; j++ {
			p[done+j] = 0
		}
		done += n
	}
	return nil
}

func (b *Btrfs) copyLogical(w io.Writer, logical uint64, n int64) error {
	buf := make([]byte, 1<<20)
	for n > 0 {
		k := int64(len(buf))
		if n < k {
			k = n
		}
		if err := b.readLogical(buf[:k], logical); err != nil {
			return err
		}
		if _, err := w.Write(buf[:k]); err != nil {
			return err
		}
		logical += uint64(k)
		n -= k
	}
	return nil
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
		return nil, errors.New("zstd-Kompression wird nicht unterstützt")
	}
	return nil, fmt.Errorf("unbekannte Kompression %d", comp)
}

// lzoDecomp: btrfs-LZO-Rahmen (Gesamtlänge, dann Segmente je Sektor; Segmentköpfe
// überschreiten keine Sektorgrenze).
func (b *Btrfs) lzoDecomp(d []byte, ram int) ([]byte, error) {
	if len(d) < 4 {
		return nil, errLZO
	}
	total := int(le32(d, 0))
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
		sl := int(le32(d, p))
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
