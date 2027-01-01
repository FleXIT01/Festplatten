package fsx

// F2FS (Flash-Friendly File System, Android, SD-Karten): nur lesend.
// Vorhandene Dateien werden über NAT und Knoten-Blöcke gelesen; gelöschte
// Dateien findet fpt über alte Inode-Knoten im Hauptbereich (F2FS schreibt
// Knoten nie an derselben Stelle neu, die vorige Fassung bleibt liegen, bis
// das Segment wiederverwendet wird). Komprimierte Dateien (LZO, LZ4, Zstd)
// werden entpackt; verschlüsselte (fscrypt) erkannt und benannt.

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/num"
	"github.com/flexit01/festplatten/internal/zstd"
)

const (
	f2fsMagic         = 0xF2F52010
	f2fsNatEntrySize  = 9
	f2fsNatPerBlock   = 455 // 4096 / 9
	f2fsSitEntrySize  = 74
	f2fsSitPerBlock   = 55
	f2fsAddrsPerInode = 923
	f2fsAddrsPerBlock = 1018
	f2fsNidsPerBlock  = 1018
	f2fsNullAddr      = 0
	f2fsNewAddr       = 0xFFFFFFFF
	f2fsCompressAddr  = 0xFFFFFFFE

	f2fsInlineXattr  = 0x01
	f2fsInlineData   = 0x02
	f2fsInlineDentry = 0x04
	f2fsExtraAttr    = 0x20

	f2fsFeatEncrypt  = 0x0001
	f2fsFeatFlexXatt = 0x0040
	f2fsFeatCompress = 0x2000

	f2fsCompressFl = 0x00000004
	f2fsAdvEncrypt = 0x04

	f2fsCPCompactSum   = 0x00000004
	f2fsCPLargeNatBmap = 0x00000400
)

// F2FS ist ein geöffnetes F2FS-Dateisystem.
type F2FS struct {
	r          ReaderAt
	off        int64
	bs         int64
	blocks     uint64
	bps        uint32 // Blöcke je Segment
	feature    uint32
	rootIno    uint32
	natAddr    uint32
	sitAddr    uint32
	mainAddr   uint32
	sitBlocks  uint32 // Blöcke je SIT-Kopie
	mainSegs   uint32
	maxNid     uint32
	natBitmap  []byte
	sitBitmap  []byte
	natJournal map[uint32]uint32 // nid -> Blockadresse
	sitJournal map[uint32]uint16 // Segment -> vblocks (mit Typ in den oberen Bits)
	nodeCache  map[uint32][]byte

	scanned  bool
	nodes    map[uint32][]f2fsNodeVer // alle gefundenen Fassungen je nid
	scanErr  error
	liveBlks []uint64 // Bitfeld: Block gehört zu einer vorhandenen Datei
}

func (f *F2FS) markLive(a uint32) {
	if uint64(a) < f.blocks && int(a/64) < len(f.liveBlks) { // ohne List gibt es das Bitfeld nicht
		f.liveBlks[a/64] |= 1 << (a % 64)
	}
}

func (f *F2FS) isLive(a uint32) bool {
	return uint64(a) < f.blocks && int(a/64) < len(f.liveBlks) && f.liveBlks[a/64]&(1<<(a%64)) != 0
}

type f2fsNodeVer struct {
	addr  uint32
	cpVer uint64
	ino   uint32
}

type f2fsInode struct {
	nid      uint32
	mode     uint16
	advise   uint8
	inline   uint8
	size     int64
	flags    uint32
	pino     uint32
	name     string
	atime    time.Time
	ctime    time.Time
	mtime    time.Time
	crtime   time.Time
	addrs    []uint32 // Datenadressen im Inode
	nids     [5]uint32
	inlineD  []byte // Inline-Daten bzw. Inline-Verzeichnis
	nodeAddr uint32
	compAlg  int // -1 = nicht komprimiert
	logClust uint
}

// perBlock: Adressen je direktem Knoten (bei komprimierten Dateien auf ganze Cluster gekürzt).
func (in *f2fsInode) perBlock() int {
	if in.compAlg < 0 {
		return f2fsAddrsPerBlock
	}
	c := 1 << in.logClust
	return f2fsAddrsPerBlock / c * c
}

// OpenF2FS öffnet ein F2FS-Dateisystem ab Byte off.
func OpenF2FS(r ReaderAt, off int64) (*F2FS, error) {
	sb := read(r, off+1024, 3072)
	if len(sb) < 2200 || le32(sb, 0) != f2fsMagic {
		return nil, fmt.Errorf("kein F2FS")
	}
	logBS := le32(sb, 16)
	logBPS := le32(sb, 20)
	if logBS != 12 || logBPS < 1 || logBPS > 12 {
		return nil, fmt.Errorf("F2FS: nicht unterstützte Blockgröße (2^%d)", logBS)
	}
	f := &F2FS{r: r, off: off, bs: 1 << logBS, bps: 1 << logBPS, nodeCache: map[uint32][]byte{}}
	f.blocks = le64(sb, 36)
	segCountSit := le32(sb, 56)
	segCountNat := le32(sb, 60)
	f.mainSegs = le32(sb, 68)
	cpAddr := le32(sb, 76)
	f.sitAddr = le32(sb, 80)
	f.natAddr = le32(sb, 84)
	f.mainAddr = le32(sb, 92)
	f.rootIno = le32(sb, 96)
	cpPayload := le32(sb, 1664)
	f.feature = le32(sb, 2180)
	segCount := uint64(le32(sb, 48))
	seg0 := uint64(le32(sb, 72))
	if f.blocks >= 1<<32 || f.blocks > seg0+(segCount+1)*uint64(f.bps) {
		return nil, fmt.Errorf("F2FS: unplausible Blockanzahl")
	}
	if f.blocks == 0 || uint64(f.mainAddr) >= f.blocks || f.natAddr >= f.mainAddr || f.sitAddr >= f.natAddr || cpAddr >= f.sitAddr {
		return nil, fmt.Errorf("F2FS: unplausibler Superblock")
	}
	f.sitBlocks = segCountSit / 2 * f.bps
	f.maxNid = segCountNat / 2 * f.bps * f2fsNatPerBlock

	// gültigen Checkpoint wählen (zwei Kopien, die neuere gewinnt)
	var cp []byte
	var cpStart uint32
	var best uint64
	for i := uint32(0); i < 2; i++ {
		a := cpAddr + i*f.bps
		b := f.block(a)
		if len(b) < int(f.bs) {
			continue
		}
		total := le32(b, 136)
		if total == 0 || total > f.bps {
			continue
		}
		tail := f.block(a + total - 1)
		if len(tail) < 8 || le64(tail, 0) != le64(b, 0) {
			continue // nicht vollständig geschrieben
		}
		if v := le64(b, 0); cp == nil || v > best {
			cp, cpStart, best = b, a, v
		}
	}
	if cp == nil {
		return nil, fmt.Errorf("F2FS: kein gültiger Checkpoint")
	}
	flags := le32(cp, 132)
	sitBmSize := num.Len(le32(cp, 156))
	natBmSize := num.Len(le32(cp, 160))
	if sitBmSize < 0 || natBmSize < 0 || sitBmSize > 1<<20 || natBmSize > 1<<20 {
		return nil, fmt.Errorf("F2FS: unplausibler Checkpoint")
	}
	cpb := cp
	if cpPayload > 0 && cpPayload < 1024 {
		for i := uint32(1); i <= cpPayload; i++ {
			cpb = append(append([]byte(nil), cpb...), f.block(cpStart+i)...)
		}
	}
	sub := func(o, n int) []byte {
		if o < 0 || n < 0 || o+n > len(cpb) {
			return nil
		}
		return cpb[o : o+n]
	}
	switch {
	case flags&f2fsCPLargeNatBmap != 0:
		f.natBitmap = sub(192+4, natBmSize)
		f.sitBitmap = sub(192+4+natBmSize, sitBmSize)
	case cpPayload > 0:
		f.natBitmap = sub(192, natBmSize)
		f.sitBitmap = sub(int(f.bs), sitBmSize)
	default:
		f.sitBitmap = sub(192, sitBmSize)
		f.natBitmap = sub(192+sitBmSize, natBmSize)
	}

	// Journale (neueste NAT-/SIT-Einträge, die noch nicht in den Tabellen stehen)
	f.natJournal = map[uint32]uint32{}
	f.sitJournal = map[uint32]uint16{}
	sumStart := cpStart + le32(cp, 140)
	if flags&f2fsCPCompactSum != 0 {
		b := f.block(sumStart)
		if len(b) >= 1014 {
			f.parseNatJournal(b[0:507])
			f.parseSitJournal(b[507:1014])
		}
	} else {
		if b := f.block(sumStart); len(b) >= 4091 { // HOT_DATA
			f.parseNatJournal(b[3584:4091])
		}
		if b := f.block(sumStart + 2); len(b) >= 4091 { // COLD_DATA
			f.parseSitJournal(b[3584:4091])
		}
	}
	return f, nil
}

func (f *F2FS) Kind() string { return "F2FS" }

func (f *F2FS) parseNatJournal(j []byte) {
	n := int(le16(j, 0))
	for i := 0; i < n && i < 38; i++ {
		e := j[2+13*i:]
		nid := le32(e, 0)
		f.natJournal[nid] = le32(e, 4+5)
	}
}

func (f *F2FS) parseSitJournal(j []byte) {
	n := int(le16(j, 0))
	for i := 0; i < n && i < 6; i++ {
		e := j[2+78*i:]
		f.sitJournal[le32(e, 0)] = le16(e, 4)
	}
}

func testBitMSB(bm []byte, n uint32) bool {
	if int(n/8) >= len(bm) {
		return false
	}
	return bm[n/8]&(1<<(7-n%8)) != 0
}

func (f *F2FS) block(addr uint32) []byte {
	if uint64(addr) >= f.blocks {
		return nil
	}
	b := read(f.r, f.off+int64(addr)*f.bs, int(f.bs))
	if len(b) < int(f.bs) {
		return nil
	}
	return b
}

// natLookup liefert die aktuelle Blockadresse eines Knotens.
func (f *F2FS) natLookup(nid uint32) uint32 {
	if nid == 0 || nid >= f.maxNid {
		return 0
	}
	if a, ok := f.natJournal[nid]; ok {
		return a
	}
	off := nid / f2fsNatPerBlock
	addr := f.natAddr + (off << 1) - (off & (f.bps - 1))
	if testBitMSB(f.natBitmap, off) {
		addr += f.bps
	}
	b := f.block(addr)
	if b == nil {
		return 0
	}
	e := b[(nid%f2fsNatPerBlock)*f2fsNatEntrySize:]
	return le32(e, 5)
}

// node liest den aktuellen Knoten-Block zu nid (geprüft über die Fußzeile).
func (f *F2FS) node(nid uint32) []byte {
	if b, ok := f.nodeCache[nid]; ok {
		return b
	}
	a := f.natLookup(nid)
	var b []byte
	if a != f2fsNullAddr && a != f2fsNewAddr && a >= f.mainAddr {
		b = f.block(a)
		if b != nil && le32(b, int(f.bs)-24) != nid {
			b = nil
		}
	}
	if len(f.nodeCache) > 4096 {
		f.nodeCache = map[uint32][]byte{}
	}
	f.nodeCache[nid] = b
	return b
}

func f2fsTime(b []byte, sec, nsec int) time.Time {
	s := int64(le64(b, sec))
	if s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, int64(le32(b, nsec))).UTC()
}

// parseInode zerlegt einen Inode-Knoten.
func (f *F2FS) parseInode(b []byte, nid uint32) *f2fsInode {
	if len(b) < int(f.bs) {
		return nil
	}
	in := &f2fsInode{nid: nid, mode: le16(b, 0), advise: b[2], inline: b[3], compAlg: -1}
	in.size = int64(le64(b, 16))
	in.flags = le32(b, 80)
	in.pino = le32(b, 84)
	nl := num.Len(le32(b, 88))
	if nl > 255 {
		return nil
	}
	in.name = string(b[92 : 92+nl])
	in.atime = f2fsTime(b, 32, 56)
	in.ctime = f2fsTime(b, 40, 60)
	in.mtime = f2fsTime(b, 48, 64)
	extra := 0
	if in.inline&f2fsExtraAttr != 0 {
		extra = int(le16(b, 360))
		if extra%4 != 0 || extra > 200 {
			return nil
		}
		if extra >= 20 {
			in.crtime = f2fsTime(b, 372, 380)
		}
	}
	xattr := 0
	if in.inline&f2fsInlineXattr != 0 {
		xattr = 50
		if f.feature&f2fsFeatFlexXatt != 0 && extra >= 4 {
			if v := int(le16(b, 362)); v > 0 && v < 400 {
				xattr = v
			}
		}
	}
	first := extra / 4
	n := f2fsAddrsPerInode - first - xattr
	if in.flags&f2fsCompressFl != 0 && extra >= 36 {
		in.compAlg = int(b[392])
		in.logClust = uint(b[393])
		if in.logClust < 2 || in.logClust > 8 {
			in.compAlg, in.logClust = 99, 2 // unbekannt, wird beim Entpacken gemeldet
		}
		c := 1 << in.logClust
		n = n / c * c
	}
	if n <= 0 {
		return nil
	}
	if in.inline&(f2fsInlineData|f2fsInlineDentry) != 0 {
		maxInline := 4 * (f2fsAddrsPerInode - first - xattr - 1)
		s := 360 + 4*(first+1)
		if maxInline > 0 && s+maxInline <= len(b) {
			in.inlineD = b[s : s+maxInline]
		}
	} else {
		in.addrs = make([]uint32, n)
		for i := 0; i < n; i++ {
			in.addrs[i] = le32(b, 360+4*(first+i))
		}
	}
	for i := 0; i < 5; i++ {
		in.nids[i] = le32(b, 4052+4*i)
	}
	return in
}

func (f *F2FS) readInode(nid uint32) *f2fsInode {
	b := f.node(nid)
	if b == nil || le32(b, int(f.bs)-20) != nid {
		return nil
	}
	in := f.parseInode(b, nid)
	if in != nil {
		in.nodeAddr = f.natLookup(nid)
	}
	return in
}

// blockMap liefert alle Datenadressen einer Datei in logischer Reihenfolge.
// getNode liest einen Knoten (aktuell oder aus einer alten Fassung).
func (f *F2FS) blockMap(in *f2fsInode, getNode func(nid, ino uint32) []byte) []uint32 {
	nBlocks := (in.size + f.bs - 1) / f.bs
	if nBlocks <= 0 || nBlocks > int64(f.blocks) {
		return nil
	}
	out := make([]uint32, 0, nBlocks)
	add := func(a uint32) bool {
		out = append(out, a)
		return int64(len(out)) < nBlocks
	}
	for _, a := range in.addrs {
		if !add(a) {
			return out
		}
	}
	apb := in.perBlock()
	addrs := func(b []byte) []uint32 {
		r := make([]uint32, apb)
		if b != nil {
			for i := range r {
				r[i] = le32(b, 4*i)
			}
		}
		return r
	}
	direct := func(nid uint32) bool {
		var b []byte
		if nid != 0 {
			b = getNode(nid, in.nid)
		}
		for _, a := range addrs(b) {
			if !add(a) {
				return false
			}
		}
		return true
	}
	indirect := func(nid uint32, depth int) bool {
		var walk func(nid uint32, depth int) bool
		walk = func(nid uint32, depth int) bool {
			if depth == 0 {
				return direct(nid)
			}
			var b []byte
			if nid != 0 {
				b = getNode(nid, in.nid)
			}
			if b == nil {
				// ganzer Teilbaum fehlt: Lücke auffüllen
				span := int64(apb)
				for d := 0; d < depth; d++ {
					span *= f2fsNidsPerBlock
				}
				for k := int64(0); k < span; k++ {
					if !add(0) {
						return false
					}
				}
				return true
			}
			for i := 0; i < f2fsNidsPerBlock; i++ {
				if !walk(le32(b, 4*i), depth-1) {
					return false
				}
			}
			return true
		}
		return walk(nid, depth)
	}
	if !direct(in.nids[0]) || !direct(in.nids[1]) {
		return out
	}
	if !indirect(in.nids[2], 1) || !indirect(in.nids[3], 1) {
		return out
	}
	indirect(in.nids[4], 2)
	return out
}

func (f *F2FS) liveNode(nid, ino uint32) []byte {
	b := f.node(nid)
	if b == nil || le32(b, int(f.bs)-20) != ino {
		return nil
	}
	return b
}

type f2fsDirent struct {
	ino  uint32
	name string
	typ  uint8
}

// parseDentries liest einen Verzeichnisbereich (Bitmap, Einträge, Namen).
func parseDentries(bm, ents, names []byte, nr int) []f2fsDirent {
	var out []f2fsDirent
	for i := 0; i < nr; {
		if !testBitLSB(bm, i) {
			i++
			continue
		}
		e := ents[11*i:]
		ino := le32(e, 4)
		nl := int(le16(e, 8))
		slots := (nl + 7) / 8
		if nl == 0 || i+slots > nr {
			i++
			continue
		}
		out = append(out, f2fsDirent{ino: ino, name: string(names[8*i : 8*i+nl]), typ: e[10]})
		i += slots
	}
	return out
}

func testBitLSB(bm []byte, n int) bool {
	if n/8 >= len(bm) {
		return false
	}
	return bm[n/8]&(1<<(n%8)) != 0
}

func (f *F2FS) dirEntries(in *f2fsInode) []f2fsDirent {
	if in.inline&f2fsInlineDentry != 0 {
		d := in.inlineD
		nr := len(d) * 8 / ((11+8)*8 + 1)
		bmSize := (nr + 7) / 8
		resv := len(d) - ((11+8)*nr + bmSize)
		if nr <= 0 || resv < 0 {
			return nil
		}
		ents := d[bmSize+resv:]
		return parseDentries(d[:bmSize], ents, ents[11*nr:], nr)
	}
	var out []f2fsDirent
	for _, a := range f.blockMap(in, f.liveNode) {
		if a == f2fsNullAddr || a == f2fsNewAddr || a < f.mainAddr {
			continue
		}
		b := f.block(a)
		if b == nil {
			continue
		}
		const nr = 214
		out = append(out, parseDentries(b[:27], b[30:30+11*nr], b[30+11*nr:30+11*nr+8*nr], nr)...)
		if len(out) > 1<<20 {
			break
		}
	}
	return out
}

func (f *F2FS) runsOf(addrs []uint32) []Run {
	var runs []Run
	for _, a := range addrs {
		if a == f2fsNullAddr || a == f2fsNewAddr || a == f2fsCompressAddr {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1].LCN+runs[n-1].Length == int64(a) {
			runs[n-1].Length++
			continue
		}
		runs = append(runs, Run{LCN: int64(a), Length: 1})
	}
	return runs
}

type f2fsFile struct {
	addrs    []uint32 // bei vorhandenen Dateien erst beim Wiederherstellen gelesen
	nid      uint32
	live     bool
	compAlg  int
	logClust uint
}

// List durchsucht den Verzeichnisbaum und alte Inode-Knoten.
func (f *F2FS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	var out []*FileEntry
	dirPath := map[uint32]string{f.rootIno: ""}
	liveIno := map[uint32]bool{f.rootIno: true}
	f.liveBlks = make([]uint64, f.blocks/64+1)
	type job struct {
		nid  uint32
		path string
		lvl  int
	}
	q := []job{{f.rootIno, "", 0}}
	seen := map[uint32]bool{}
	for len(q) > 0 && len(out) < 2000000 {
		j := q[0]
		q = q[1:]
		if seen[j.nid] || j.lvl > 64 {
			continue
		}
		seen[j.nid] = true
		in := f.readInode(j.nid)
		if in == nil || in.mode&0xF000 != 0x4000 {
			continue
		}
		for _, a := range f.blockMap(in, f.liveNode) {
			f.markLive(a)
		}
		for _, d := range f.dirEntries(in) {
			if d.name == "." || d.name == ".." || d.ino == 0 {
				continue
			}
			p := j.path + "/" + d.name
			liveIno[d.ino] = true
			ci := f.readInode(d.ino)
			if ci == nil {
				continue
			}
			if ci.mode&0xF000 == 0x4000 {
				dirPath[d.ino] = p
				q = append(q, job{d.ino, p, j.lvl + 1})
				continue
			}
			fe := f.entry(ci, d.name, p, false, f.liveNode)
			if !deletedOnly {
				out = append(out, fe)
			}
		}
	}
	// gelöschte Dateien: alte Inode-Knoten im Hauptbereich
	f.scan(progress)
	var dels []*FileEntry
	for nid, vers := range f.nodes {
		if liveIno[nid] {
			continue
		}
		in, getNode := f.deletedInode(nid, vers)
		if in == nil || in.mode&0xF000 != 0x8000 {
			continue
		}
		name := in.name
		if name == "" || strings.ContainsAny(name, "/\x00") {
			name = fmt.Sprintf("inode_%d", nid)
		}
		p := f.parentPath(in.pino, dirPath) + "/" + name
		fe := f.entry(in, name, p, true, getNode)
		dels = append(dels, fe)
	}
	sort.Slice(dels, func(i, j int) bool { return dels[i].Path < dels[j].Path })
	return append(out, dels...), f.scanErr
}

func (f *F2FS) parentPath(pino uint32, dirPath map[uint32]string) string {
	var parts []string
	for i := 0; i < 64; i++ {
		if p, ok := dirPath[pino]; ok {
			s := p
			for k := len(parts) - 1; k >= 0; k-- {
				s += "/" + parts[k]
			}
			return s
		}
		vers := f.nodes[pino]
		in, _ := f.deletedInode(pino, vers)
		if in == nil || in.mode&0xF000 != 0x4000 || in.name == "" {
			break
		}
		parts = append(parts, in.name)
		pino = in.pino
	}
	return "/$Verwaist"
}

// pickVersion wählt unter den gefundenen Fassungen eines Knotens die jüngste
// (höchste Checkpoint-Version), die noch echte Adressen enthält; bei gleicher
// Version gewinnt die mit den meisten Adressen (F2FS schreibt einen Knoten
// innerhalb eines Checkpoints oft zuerst mit reservierten Adressen).
func (f *F2FS) pickVersion(vers []f2fsNodeVer, nid, ino uint32, score func(b []byte) int) ([]byte, uint32) {
	var fb []byte
	var fbAddr uint32
	for i := 0; i < len(vers); {
		j := i
		var best []byte
		var bestAddr uint32
		bestScore := 0
		for ; j < len(vers) && vers[j].cpVer == vers[i].cpVer; j++ {
			v := vers[j]
			if v.ino != ino {
				continue
			}
			b := f.block(v.addr)
			if b == nil || le32(b, int(f.bs)-24) != nid {
				continue
			}
			if fb == nil {
				fb, fbAddr = b, v.addr
			}
			if sc := score(b); sc > bestScore || (sc == bestScore && sc > 0 && v.addr > bestAddr) {
				best, bestAddr, bestScore = b, v.addr, sc
			}
		}
		if best != nil {
			return best, bestAddr
		}
		i = j
	}
	return fb, fbAddr
}

func realAddrs(b []byte, from, n int) int {
	c := 0
	for i := 0; i < n && from+4*i+4 <= len(b); i++ {
		if a := le32(b, from+4*i); a != f2fsNullAddr && a != f2fsNewAddr {
			c++
		}
	}
	return c
}

// deletedInode wählt die passende Fassung eines gelöschten Inodes (beim
// Löschen wird zuletzt eine geleerte Fassung mit Größe 0 geschrieben).
func (f *F2FS) deletedInode(nid uint32, vers []f2fsNodeVer) (*f2fsInode, func(nid, ino uint32) []byte) {
	b, addr := f.pickVersion(vers, nid, nid, func(b []byte) int {
		in := f.parseInode(b, nid)
		if in == nil || in.size <= 0 {
			return 0
		}
		sc := 1
		if in.inlineD == nil {
			sc += realAddrs(b, 360, f2fsAddrsPerInode)
		}
		for _, n := range in.nids {
			if n != 0 {
				sc++
			}
		}
		return sc
	})
	in := f.parseInode(b, nid)
	if in != nil {
		in.nodeAddr = addr
	}
	return in, f.oldNode
}

// oldNode liefert die passende alte Fassung eines Knotens.
func (f *F2FS) oldNode(nid, ino uint32) []byte {
	b, _ := f.pickVersion(f.nodes[nid], nid, ino, func(b []byte) int {
		return realAddrs(b, 0, f2fsAddrsPerBlock)
	})
	return b
}

// segType liefert den Segmenttyp laut SIT (0–2 Daten, 3–5 Knoten, -1 unbekannt).
func (f *F2FS) segType(seg uint32) int {
	if v, ok := f.sitJournal[seg]; ok {
		return int(v >> 10)
	}
	off := seg / f2fsSitPerBlock
	a := f.sitAddr + off
	if testBitMSB(f.sitBitmap, off) {
		a += f.sitBlocks
	}
	b := f.block(a)
	if b == nil {
		return -1
	}
	return int(le16(b, int(seg%f2fsSitPerBlock)*f2fsSitEntrySize) >> 10)
}

// scan sucht im Hauptbereich alle Knoten-Blöcke (nur in Knoten-Segmenten,
// wenn die SIT lesbar ist).
func (f *F2FS) scan(progress func(done, total int64)) {
	if f.scanned {
		return
	}
	f.scanned = true
	f.nodes = map[uint32][]f2fsNodeVer{}
	segs := f.mainSegs
	if max := uint32((f.blocks - uint64(f.mainAddr)) / uint64(f.bps)); segs == 0 || segs > max {
		segs = max
	}
	useSit := true
	nodeSegs := 0
	for s := uint32(0); s < segs; s++ {
		if t := f.segType(s); t >= 3 && t <= 5 {
			nodeSegs++
		} else if t < 0 || t > 7 {
			useSit = false
			break
		}
	}
	if nodeSegs == 0 {
		useSit = false
	}
	segBytes := int(f.bps) * int(f.bs)
	for s := uint32(0); s < segs; s++ {
		if progress != nil && s%16 == 0 {
			progress(int64(s), int64(segs))
		}
		if useSit {
			if t := f.segType(s); t < 3 || t > 5 {
				continue
			}
		}
		base := f.mainAddr + s*f.bps
		buf := read(f.r, f.off+int64(base)*f.bs, segBytes)
		for i := 0; i+int(f.bs) <= len(buf); i += int(f.bs) {
			b := buf[i : i+int(f.bs)]
			ft := b[len(b)-24:]
			nid, ino := le32(ft, 0), le32(ft, 4)
			if nid == 0 || ino == 0 || nid >= f.maxNid || ino >= f.maxNid {
				continue
			}
			if nid == ino {
				m := le16(b, 0) & 0xF000
				if (m != 0x8000 && m != 0x4000 && m != 0xA000) || le32(b, 88) > 255 {
					continue
				}
			}
			if len(f.nodes) > 1<<22 {
				f.scanErr = fmt.Errorf("F2FS: zu viele Knoten, Suche nach gelöschten Dateien gekürzt")
				return
			}
			f.nodes[nid] = append(f.nodes[nid], f2fsNodeVer{addr: base + uint32(i)/uint32(f.bs), cpVer: le64(ft, 12), ino: ino})
		}
	}
	for nid := range f.nodes {
		v := f.nodes[nid]
		sort.SliceStable(v, func(i, j int) bool { return v[i].cpVer > v[j].cpVer })
	}
	if progress != nil {
		progress(int64(segs), int64(segs))
	}
}

func (f *F2FS) entry(in *f2fsInode, name, path string, del bool, getNode func(nid, ino uint32) []byte) *FileEntry {
	fe := &FileEntry{ID: uint64(in.nid), Name: name, Path: path, Deleted: del, Size: in.size,
		Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.crtime, fs: f}
	ff := &f2fsFile{compAlg: in.compAlg, logClust: in.logClust, nid: in.nid, live: !del}
	fe.extra = ff
	var notes []string
	if in.advise&f2fsAdvEncrypt != 0 {
		notes = append(notes, "verschlüsselt (fscrypt), wird nicht entschlüsselt")
	}
	if in.compAlg >= 0 {
		notes = append(notes, "F2FS-komprimiert ("+f2fsCompName(in.compAlg)+")")
	}
	fe.Note = strings.Join(notes, "; ")
	if in.inlineD != nil {
		n := in.size
		if n < 0 || n > int64(len(in.inlineD)) {
			n = int64(len(in.inlineD))
		}
		fe.Resident = append([]byte{}, in.inlineD[:n]...)
		fe.Size = n
		fe.Chance = "vorhanden"
		if del {
			fe.Chance = "gut"
		}
		return fe
	}
	addrs := f.blockMap(in, getNode)
	fe.Runs = f.runsOf(addrs)
	if !del {
		for _, a := range addrs {
			f.markLive(a)
		}
		fe.Chance = "vorhanden"
		return fe
	}
	ff.addrs = addrs
	if in.size == 0 {
		fe.Chance = "gut (leer)"
		return fe
	}
	if len(fe.Runs) == 0 {
		fe.Chance = "verloren (Blockzeiger gelöscht)"
		return fe
	}
	var used, total int
	for _, a := range ff.addrs {
		if a == f2fsNullAddr || a == f2fsNewAddr || a == f2fsCompressAddr {
			continue
		}
		total++
		if f.isLive(a) {
			used++
		}
	}
	nBlocks := int((in.size + f.bs - 1) / f.bs)
	switch {
	case used == 0 && (total >= nBlocks || in.compAlg >= 0):
		fe.Chance = "gut"
	case used == total:
		fe.Chance = "überschrieben"
	default:
		fe.Chance = "teilweise überschrieben"
	}
	return fe
}

// Recover schreibt den Inhalt einer Datei.
func (f *F2FS) Recover(fe *FileEntry, w io.Writer) error {
	if fe.Size < 0 || uint64(fe.Size) > f.blocks*uint64(f.bs) {
		return fmt.Errorf("unplausible Dateigröße")
	}
	if fe.Resident != nil {
		_, err := w.Write(fe.Resident)
		return err
	}
	ff, _ := fe.extra.(*f2fsFile)
	if ff == nil {
		return fmt.Errorf("F2FS: keine Blockliste")
	}
	if ff.live && ff.addrs == nil {
		in := f.readInode(ff.nid)
		if in == nil {
			return fmt.Errorf("F2FS: Inode %d nicht lesbar", ff.nid)
		}
		cp := *ff
		cp.addrs = f.blockMap(in, f.liveNode)
		ff = &cp
	}
	if ff.compAlg >= 0 {
		return f.recoverCompressed(fe, ff, w)
	}
	c := newContent(w, fe.Size)
	if err := f.copyBlocks(c, ff.addrs); err != nil {
		return err
	}
	return c.finish(true)
}

func f2fsCompName(a int) string {
	switch a {
	case 0:
		return "LZO"
	case 1:
		return "LZ4"
	case 2:
		return "Zstd"
	case 3:
		return "LZO-RLE"
	}
	return fmt.Sprintf("Verfahren %d", a)
}

// recoverCompressed entpackt eine F2FS-komprimierte Datei clusterweise: Beginnt
// ein Cluster mit COMPRESS_ADDR, liegen in den folgenden Blöcken Kopf
// (Länge, Prüfsumme, 16 Byte reserviert) und die gepackten Daten; sonst ist
// der Cluster unkomprimiert gespeichert.
func (f *F2FS) recoverCompressed(fe *FileEntry, ff *f2fsFile, w io.Writer) error {
	cs := 1 << ff.logClust
	c := newContent(w, fe.Size)
	for i := 0; !c.full(); i++ {
		var cl []uint32
		if i*cs < len(ff.addrs) {
			cl = ff.addrs[i*cs:]
			if len(cl) > cs {
				cl = cl[:cs]
			}
		}
		var err error
		if len(cl) > 0 && cl[0] == f2fsCompressAddr {
			err = f.copyCluster(c, cl[1:], ff.compAlg, int64(cs)*f.bs)
		} else {
			err = f.copyBlocks(c, cl)
			if err == nil {
				err = c.zero(int64(cs-len(cl)) * f.bs)
			}
		}
		if err != nil {
			return fmt.Errorf("F2FS: Cluster %d: %v", i, err)
		}
	}
	return c.finish(true)
}

// copyCluster entpackt einen komprimierten Cluster.
func (f *F2FS) copyCluster(c *content, addrs []uint32, alg int, size int64) error {
	var raw []byte
	lost := -1 // ab hier fehlen gepackte Daten
	for _, a := range addrs {
		if f2fsHole(a) {
			break
		}
		b := make([]byte, f.bs)
		if uint64(a) >= f.blocks || readGaps(f.r, b, f.off+int64(a)*f.bs, nil) > 0 {
			if lost < 0 {
				lost = len(raw)
			}
		}
		raw = append(raw, b...)
	}
	if lost == 0 {
		return c.lose(size)
	}
	if len(raw) < 24 {
		return errors.New("unvollständig")
	}
	clen := num.Len(le32(raw, 0))
	if clen <= 0 || 24+clen > len(raw) {
		return errors.New("beschädigt")
	}
	if lost > 0 && lost < 24+clen {
		return c.lose(size)
	}
	d, err := f2fsDecompress(alg, raw[24:24+clen], int(size))
	if err != nil {
		return err
	}
	d = d[:minI64(size, int64(len(d)))]
	if err := c.emit(d); err != nil {
		return err
	}
	return c.zero(size - int64(len(d)))
}

func f2fsHole(a uint32) bool { return a == f2fsNullAddr || a == f2fsNewAddr || a == f2fsCompressAddr }

// copyBlocks schreibt unkomprimierte Blöcke, aufeinanderfolgende in einem Zug.
func (f *F2FS) copyBlocks(c *content, addrs []uint32) error {
	for i := 0; i < len(addrs) && !c.full(); {
		a, n := addrs[i], 1
		var err error
		switch {
		case f2fsHole(a):
			err = c.zero(f.bs)
		case uint64(a) >= f.blocks:
			err = c.lose(f.bs)
		default:
			for i+n < len(addrs) && addrs[i+n] == a+uint32(n) && !f2fsHole(addrs[i+n]) && uint64(a)+uint64(n) < f.blocks {
				n++
			}
			err = c.copy(f.r, f.off+int64(a)*f.bs, int64(n)*f.bs)
		}
		if err != nil {
			return err
		}
		i += n
	}
	return nil
}

func f2fsDecompress(alg int, src []byte, size int) ([]byte, error) {
	var d []byte
	var err error
	switch alg {
	case 0, 3:
		d, err = lzo1xDecompress(src, size)
	case 1:
		d, err = lz4Block(src, size)
	case 2:
		d, err = zstd.Decode(src, size)
	default:
		return nil, fmt.Errorf("Kompressionsverfahren %d wird nicht unterstützt", alg)
	}
	if err != nil {
		return nil, err
	}
	if len(d) > size {
		d = d[:size]
	}
	return d, nil
}

func init() {
	extraOpeners["F2FS"] = func(r ReaderAt, off int64) (Lister, error) { return OpenF2FS(r, off) }
}
