package fsx

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Ext ist ein geöffnetes ext2/3/4-Dateisystem.
type Ext struct {
	r          ReaderAt
	off        int64
	bs         int64
	inodes     uint32
	blocks     uint64
	ipg        uint32
	bpg        uint32
	isz        int64
	descSize   int64
	firstData  uint64
	groups     uint32
	gdt        []byte
	incompat   uint32
	journalIno uint32
	kind       string
	jmap       map[uint64][]int64 // FS-Block → Journal-Kopien (Byte-Offsets), neueste zuletzt
	dirPath    map[uint32]string  // vorhandene Ordner: Inode → Pfad (füllt List)
	bitmapC    map[uint32][]byte
}

// OpenExt öffnet ext2/3/4 ab off.
func OpenExt(r ReaderAt, off int64) (*Ext, error) {
	e, err := openExtHeader(r, off)
	if err != nil {
		return nil, err
	}
	e.gdt = read(r, off+int64(e.firstData+1)*e.bs, int(int64(e.groups)*e.descSize))
	return e, nil
}

// openExtHeader liest nur den Superblock, nicht die Gruppendeskriptoren.
func openExtHeader(r ReaderAt, off int64) (*Ext, error) {
	sb := read(r, off+1024, 1024)
	if len(sb) < 1024 || le16(sb, 56) != 0xEF53 {
		return nil, fmt.Errorf("kein ext-Superblock")
	}
	e := &Ext{r: r, off: off, bitmapC: map[uint32][]byte{}}
	ls := le32(sb, 24)
	if ls > 6 {
		return nil, fmt.Errorf("unplausible Blockgröße")
	}
	e.bs = 1024 << ls
	e.inodes = le32(sb, 0)
	e.blocks = uint64(le32(sb, 4))
	e.firstData = uint64(le32(sb, 20))
	e.bpg = le32(sb, 32)
	e.ipg = le32(sb, 40)
	e.isz = 128
	if le32(sb, 76) >= 1 {
		e.isz = int64(le16(sb, 88))
	}
	e.incompat = le32(sb, 96)
	e.journalIno = le32(sb, 0xE0)
	e.descSize = 32
	if e.incompat&0x80 != 0 {
		e.blocks |= uint64(le32(sb, 0x150)) << 32
		if ds := int64(le16(sb, 0xFE)); ds >= 32 && ds <= 1024 {
			e.descSize = ds
		}
	}
	if e.bpg == 0 || e.ipg == 0 || e.isz < 128 || e.isz > e.bs || e.inodes == 0 {
		return nil, fmt.Errorf("unplausible ext-Parameter")
	}
	e.groups = uint32((e.blocks - e.firstData + uint64(e.bpg) - 1) / uint64(e.bpg))
	if e.groups == 0 || e.groups > 1<<22 {
		return nil, fmt.Errorf("unplausible Gruppenzahl")
	}
	if int64(e.groups)*e.descSize > 64<<20 {
		return nil, fmt.Errorf("Gruppendeskriptortabelle zu groß")
	}
	e.kind = parseExt(sb).Type
	return e, nil
}

// Kind liefert ext2/ext3/ext4.
func (e *Ext) Kind() string { return e.kind }

func (e *Ext) desc(g uint32) []byte {
	o := int64(g) * e.descSize
	if o+e.descSize > int64(len(e.gdt)) {
		return nil
	}
	return e.gdt[o : o+e.descSize]
}

func (e *Ext) inodeTableBlock(g uint32) uint64 {
	d := e.desc(g)
	if d == nil {
		return 0
	}
	b := uint64(le32(d, 8))
	if e.descSize >= 64 {
		b |= uint64(le32(d, 0x28)) << 32
	}
	return b
}

func (e *Ext) blockBitmap(g uint32) []byte {
	if bm, ok := e.bitmapC[g]; ok {
		return bm
	}
	d := e.desc(g)
	if d == nil {
		return nil
	}
	b := uint64(le32(d, 0))
	if e.descSize >= 64 {
		b |= uint64(le32(d, 0x20)) << 32
	}
	bm := read(e.r, e.off+int64(b)*e.bs, int(e.bs))
	if len(e.bitmapC) > 256 {
		e.bitmapC = map[uint32][]byte{}
	}
	e.bitmapC[g] = bm
	return bm
}

func (e *Ext) blockUsed(b uint64) bool {
	if b < e.firstData {
		return true
	}
	g := uint32((b - e.firstData) / uint64(e.bpg))
	i := (b - e.firstData) % uint64(e.bpg)
	bm := e.blockBitmap(g)
	if bm == nil || int(i/8) >= len(bm) {
		return true
	}
	return bm[i/8]&(1<<(i%8)) != 0
}

// inodeLoc liefert Tabellenblock und Offset darin.
func (e *Ext) inodeLoc(ino uint32) (uint64, int64, bool) {
	if ino == 0 || ino > e.inodes {
		return 0, 0, false
	}
	g := (ino - 1) / e.ipg
	idx := int64((ino - 1) % e.ipg)
	tb := e.inodeTableBlock(g)
	if tb == 0 || tb >= e.blocks {
		return 0, 0, false
	}
	byteOff := idx * e.isz
	return tb + uint64(byteOff/e.bs), byteOff % e.bs, true
}

func (e *Ext) inode(ino uint32) []byte {
	blk, o, ok := e.inodeLoc(ino)
	if !ok {
		return nil
	}
	return read(e.r, e.off+int64(blk)*e.bs+o, int(e.isz))
}

type extInode struct {
	mode   uint16
	size   int64
	mtime  time.Time
	atime  time.Time
	ctime  time.Time
	crtime time.Time
	dtime  uint32
	links  uint16
	flags  uint32
	iblock []byte
	isDir  bool
	isFile bool
}

func parseInode(b []byte) *extInode {
	if len(b) < 128 {
		return nil
	}
	in := &extInode{mode: le16(b, 0), size: int64(le32(b, 4)) | int64(le32(b, 108))<<32, dtime: le32(b, 20),
		links: le16(b, 26), flags: le32(b, 32), iblock: b[40:100]}
	ts := func(sec uint32, extraOff int) time.Time { // mit Nanosekunden/Epochen-Erweiterung, falls vorhanden
		if extraOff > 0 && len(b) >= extraOff+4 && int(le16(b, 128))+128 >= extraOff+4 {
			x := le32(b, extraOff)
			return time.Unix(int64(int32(sec))+int64(x&3)<<32, int64(x>>2))
		}
		return time.Unix(int64(int32(sec)), 0)
	}
	in.mtime, in.ctime, in.atime = ts(le32(b, 16), 136), ts(le32(b, 12), 132), ts(le32(b, 8), 140)
	if len(b) >= 152 && int(le16(b, 128))+128 >= 152 {
		in.crtime = ts(le32(b, 144), 148)
	}
	in.isDir = in.mode&0xF000 == 0x4000
	in.isFile = in.mode&0xF000 == 0x8000
	return in
}

// Besondere Werte für Run.LCN bei ext
const (
	lcnHole = -1 // Lücke oder vorbelegt und nie beschrieben: Dort gelten Nullen
	lcnLost = -2 // Wo die Daten liegen, ist nicht mehr feststellbar
)

// runs ermittelt die Datenblöcke eines Inodes, der Reihe nach ab dem Dateianfang. false: Die Liste ist beschädigt oder
// nennt keinen einzigen Block.
func (e *Ext) runs(in *extInode) ([]Run, bool) {
	l, ok := e.blockList(in)
	return l.out, ok && l.data
}

// blockList liest Extents oder Blockzeiger. false: Die Liste ist beschädigt und reicht nur bis dorthin.
func (e *Ext) blockList(in *extInode) (*extRuns, bool) {
	l := &extRuns{max: in.size/e.bs + 1}
	if in.flags&0x10000000 != 0 { // inline data
		return l, false
	}
	if in.flags&0x80000 != 0 {
		return l, e.extentRuns(in.iblock, l, 0)
	}
	for i := 0; i < 12; i++ {
		e.pointer(l, uint64(le32(in.iblock, 4*i)), 0)
	}
	for lvl := 1; lvl <= 3; lvl++ {
		e.pointer(l, uint64(le32(in.iblock, 44+4*lvl)), lvl)
	}
	return l, true
}

// extRuns sammelt die Blöcke einer Datei.
type extRuns struct {
	out  []Run
	pos  int64 // nächster logischer Block
	max  int64 // so viele Blöcke braucht die Datei
	data bool  // mindestens ein echter Block
}

func (l *extRuns) add(lcn, n int64) {
	if n <= 0 {
		return
	}
	l.pos += n
	l.data = l.data || lcn >= 0
	if k := len(l.out); k > 0 {
		last := &l.out[k-1]
		if lcn < 0 && last.LCN == lcn || lcn >= 0 && last.LCN >= 0 && last.LCN+last.Length == lcn {
			last.Length += n
			return
		}
	}
	l.out = append(l.out, Run{LCN: lcn, Length: n})
}

// pointer folgt einem Blockzeiger: Ebene 0 zeigt auf Daten, darüber auf einen Block voller Zeiger.
func (e *Ext) pointer(l *extRuns, b uint64, lvl int) {
	if l.pos >= l.max || len(l.out) > 1<<20 {
		return
	}
	per := e.bs / 4
	n := int64(1)
	for i := 0; i < lvl; i++ {
		n *= per
	}
	n = minI64(n, l.max-l.pos)
	switch {
	case b == 0:
		l.add(lcnHole, n)
	case b >= e.blocks:
		l.add(lcnLost, n)
	case lvl == 0:
		l.add(int64(b), 1)
	default:
		blk := read(e.r, e.off+int64(b)*e.bs, int(e.bs))
		if int64(len(blk)) < e.bs {
			l.add(lcnLost, n)
			return
		}
		for k := int64(0); k < per; k++ {
			e.pointer(l, uint64(le32(blk, int(4*k))), lvl-1)
		}
	}
}

func (e *Ext) extentRuns(node []byte, l *extRuns, lvl int) bool {
	if len(node) < 12 || le16(node, 0) != 0xF30A || lvl > 6 {
		return false
	}
	n := int(le16(node, 2))
	depth := le16(node, 6)
	if 12+12*n > len(node) {
		return false
	}
	for i := 0; i < n; i++ {
		x := node[12+12*i:]
		if depth == 0 {
			ln := int64(le16(x, 4))
			unwritten := ln > 32768
			if unwritten {
				ln -= 32768
			}
			start := uint64(le16(x, 6))<<32 | uint64(le32(x, 8))
			if start == 0 || start >= e.blocks || ln == 0 {
				return false
			}
			l.add(lcnHole, int64(le32(x, 0))-l.pos)
			if unwritten {
				l.add(lcnHole, ln)
			} else {
				l.add(int64(start), ln)
			}
		} else {
			leaf := uint64(le16(x, 8))<<32 | uint64(le32(x, 4))
			if leaf == 0 || leaf >= e.blocks {
				return false
			}
			if !e.extentRuns(read(e.r, e.off+int64(leaf)*e.bs, int(e.bs)), l, lvl+1) {
				return false
			}
		}
	}
	return true
}

// liveRuns: wie runs für eine vorhandene Datei. Bei heiler Blockliste ist auch ein fehlendes Ende nur eine Lücke, ebenso
// eine Datei ganz ohne Blöcke.
func (e *Ext) liveRuns(in *extInode) []Run {
	l, ok := e.blockList(in)
	if ok {
		l.add(lcnHole, (in.size+e.bs-1)/e.bs-l.pos)
	}
	return l.out
}

func (e *Ext) readRuns(runs []Run, size int64, w io.Writer) error {
	c := newContent(w, size)
	for _, r := range runs {
		var err error
		switch r.LCN {
		case lcnHole:
			err = c.zero(r.Length * e.bs)
		case lcnLost:
			err = c.lose(r.Length * e.bs)
		default:
			err = c.copy(e.r, e.off+r.LCN*e.bs, r.Length*e.bs)
		}
		if err != nil {
			return err
		}
	}
	return c.finish(false)
}

// Recover schreibt eine Datei.
func (e *Ext) Recover(f *FileEntry, w io.Writer) error {
	if f.Size < 0 || f.Size > int64(e.blocks)*e.bs {
		return fmt.Errorf("unplausible Dateigröße")
	}
	if f.Resident != nil {
		_, err := w.Write(f.Resident)
		return err
	}
	if len(f.Runs) == 0 && f.Size > 0 {
		return fmt.Errorf("keine Blockinformationen mehr vorhanden (Inode überschrieben, kein Journal-Eintrag)")
	}
	return e.readRuns(f.Runs, f.Size, w)
}

// ---------- Journal (jbd2) ----------

func (e *Ext) loadJournal() {
	e.jmap = map[uint64][]int64{}
	if e.journalIno == 0 {
		return
	}
	in := parseInode(e.inode(e.journalIno))
	if in == nil {
		return
	}
	runs, ok := e.runs(in)
	if !ok {
		return
	}
	// logische Journalblöcke → Byte-Offsets
	var blocks []int64
	for _, r := range runs {
		for b := int64(0); b < r.Length && len(blocks) < 1<<22; b++ {
			if r.LCN < 0 {
				blocks = append(blocks, -1) // read liefert dafür nichts
				continue
			}
			blocks = append(blocks, e.off+(r.LCN+b)*e.bs)
		}
	}
	if len(blocks) == 0 {
		return
	}
	jsb := read(e.r, blocks[0], 1024)
	if len(jsb) < 1024 || binary.BigEndian.Uint32(jsb) != 0xC03B3998 {
		return
	}
	jbs := int64(binary.BigEndian.Uint32(jsb[12:]))
	if jbs != e.bs {
		return
	}
	feat := binary.BigEndian.Uint32(jsb[0x28:])
	csum3 := feat&0x10 != 0
	csum2 := feat&0x8 != 0
	is64 := feat&0x2 != 0
	tagSize := 8
	if csum3 {
		tagSize = 16
	} else {
		if is64 {
			tagSize += 4
		}
		if csum2 {
			tagSize += 2
		}
	}
	seq := map[int64]uint32{} // Kopie → Nummer der Transaktion
	defer e.sortCopies(seq)
	// gesamtes Journal (zirkulär) nach Deskriptorblöcken durchsuchen
	for i := 1; i < len(blocks); i++ {
		h := read(e.r, blocks[i], int(e.bs))
		if len(h) < 12 || binary.BigEndian.Uint32(h) != 0xC03B3998 || binary.BigEndian.Uint32(h[4:]) != 1 {
			continue
		}
		p := 12
		j := i + 1
		for p+tagSize <= len(h) {
			var nr uint64
			var flags uint32
			if csum3 {
				nr = uint64(binary.BigEndian.Uint32(h[p:]))
				flags = binary.BigEndian.Uint32(h[p+4:])
				if is64 {
					nr |= uint64(binary.BigEndian.Uint32(h[p+8:])) << 32
				}
			} else {
				nr = uint64(binary.BigEndian.Uint32(h[p:]))
				flags = uint32(binary.BigEndian.Uint16(h[p+6:]))
				if is64 {
					nr |= uint64(binary.BigEndian.Uint32(h[p+8:])) << 32
				}
			}
			if j < len(blocks) && flags&0x4 == 0 && nr < e.blocks { // nicht gelöscht (0x4 = DELETED)
				e.jmap[nr] = append(e.jmap[nr], blocks[j])
				seq[blocks[j]] = binary.BigEndian.Uint32(h[8:])
			}
			j++
			p += tagSize
			if flags&0x2 == 0 { // ohne SAME_UUID folgt eine UUID
				p += 16
			}
			if flags&0x8 != 0 { // letzter Tag
				break
			}
		}
	}
}

// journalInode sucht eine ältere, noch intakte Kopie eines Inodes im Journal.
func (e *Ext) journalInode(ino uint32) *extInode {
	if e.jmap == nil {
		e.loadJournal()
	}
	blk, o, ok := e.inodeLoc(ino)
	if !ok {
		return nil
	}
	copies := e.jmap[blk]
	for i := len(copies) - 1; i >= 0; i-- {
		b := read(e.r, copies[i]+o, int(e.isz))
		in := parseInode(b)
		if in == nil || in.dtime != 0 || in.links == 0 || !in.isFile || in.size == 0 {
			continue
		}
		if r, ok := e.runs(in); ok && e.covers(in, r) {
			return in
		}
	}
	return nil
}

// covers prüft bei einer gelöschten Datei, ob die Blockliste bis zum Dateiende reicht. Extents nennen ihre Lücken; bei
// Blockzeigern kann eine Null auch vom Löschen stammen, dort zählen nur echte Blöcke.
func (e *Ext) covers(in *extInode, runs []Run) bool {
	extents := in.flags&0x80000 != 0
	var n int64
	for _, r := range runs {
		if extents || r.LCN >= 0 {
			n += r.Length
		}
	}
	return n*e.bs >= in.size-e.bs
}

// ---------- Verzeichnisse ----------

type dirEnt struct {
	ino     uint32
	name    string
	ftype   byte
	deleted bool
}

func validName(b []byte) bool {
	if len(b) == 0 || !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c == 0 || c == '/' {
			return false
		}
	}
	return true
}

// parseDirBlock liefert lebende und (aus Lücken) gelöschte Einträge.
func (e *Ext) parseDirBlock(b []byte) []dirEnt {
	var out []dirEnt
	for p := 0; p+8 <= len(b); {
		ino := le32(b, p)
		rl := int(le16(b, p+4))
		nl := int(b[p+6])
		if rl < 8 || p+rl > len(b) || rl%4 != 0 {
			break
		}
		if ino != 0 && p+8+nl <= len(b) && validName(b[p+8:p+8+nl]) {
			out = append(out, dirEnt{ino, string(b[p+8 : p+8+nl]), b[p+7], false})
		}
		// Lücke hinter dem tatsächlichen Eintrag nach gelöschten Einträgen durchsuchen
		real := (8 + nl + 3) &^ 3
		if ino == 0 {
			real = 0
		}
		for q := p + real; q+8 <= p+rl; q += 4 {
			dino := le32(b, q)
			dnl := int(b[q+6])
			drl := int(le16(b, q+4))
			if dino == 0 || dino > e.inodes || dnl == 0 || q+8+dnl > p+rl || drl < 8+dnl || b[q+7] > 7 {
				continue
			}
			if !validName(b[q+8 : q+8+dnl]) {
				continue
			}
			out = append(out, dirEnt{dino, string(b[q+8 : q+8+dnl]), b[q+7], true})
			q += (8 + dnl + 3) &^ 3
			q -= 4
		}
		p += rl
	}
	return out
}

// List liefert Dateien (deletedOnly: nur gelöschte).
func (e *Ext) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	var out []*FileEntry
	seen := map[uint32]bool{}
	type job struct {
		ino  uint32
		path string
		del  bool
		lvl  int
	}
	queue := []job{{2, "", false, 0}}
	visited := map[uint32]bool{}
	e.dirPath = map[uint32]string{}
	for len(queue) > 0 && len(out) < 2000000 {
		j := queue[0]
		queue = queue[1:]
		if visited[j.ino] || j.lvl > 64 {
			continue
		}
		visited[j.ino] = true
		in := parseInode(e.inode(j.ino))
		if in == nil || !in.isDir {
			if j.del {
				in = e.journalDir(j.ino)
			}
			if in == nil {
				continue
			}
		}
		if !j.del {
			e.dirPath[j.ino] = j.path
		}
		runs, ok := e.runs(in)
		if !ok {
			continue
		}
		total := int64(0)
		for _, r := range runs {
			if r.LCN < 0 {
				continue
			}
			for b := int64(0); b < r.Length && total < 1<<16; b++ {
				total++
				blk := read(e.r, e.off+(r.LCN+b)*e.bs, int(e.bs))
				for _, d := range e.parseDirBlock(blk) {
					if d.name == "." || d.name == ".." {
						continue
					}
					p := j.path + "/" + d.name
					if d.ftype == 2 {
						queue = append(queue, job{d.ino, p, d.deleted || j.del, j.lvl + 1})
						continue
					}
					del := d.deleted || j.del
					if deletedOnly && !del {
						continue
					}
					key := d.ino
					if !del {
						seen[key] = true
					}
					fe := e.entry(d.ino, d.name, p, del)
					if fe != nil {
						out = append(out, fe)
					}
				}
			}
		}
		if progress != nil {
			progress(int64(len(visited)), int64(e.inodes))
		}
	}
	out = e.orphans(out, seen, progress)
	sort.SliceStable(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out, nil
}

// orphans ergänzt gelöschte Inodes ohne Namen aus den Inode-Tabellen. seen: Inodes vorhandener Dateien.
func (e *Ext) orphans(out []*FileEntry, seen map[uint32]bool, progress func(done, total int64)) []*FileEntry {
	known := map[uint32]bool{}
	for _, f := range out {
		known[uint32(f.ID)] = true
	}
	var names extNames // erst lesen, wenn es etwas zu benennen gibt
	for g := uint32(0); g < e.groups && len(out) < 2000000; g++ {
		d := e.desc(g)
		if d == nil {
			break
		}
		if le16(d, 0x12)&1 != 0 { // INODE_UNINIT
			continue
		}
		tb := e.inodeTableBlock(g)
		if tb == 0 || tb >= e.blocks {
			continue
		}
		table := read(e.r, e.off+int64(tb)*e.bs, int(int64(e.ipg)*e.isz))
		for k := uint32(0); k < e.ipg && int64(k+1)*e.isz <= int64(len(table)); k++ {
			ino := g*e.ipg + k + 1
			if ino < 11 || known[ino] || seen[ino] {
				continue
			}
			in := parseInode(table[int64(k)*e.isz : int64(k+1)*e.isz])
			if in == nil || in.dtime == 0 || !in.isFile && in.mode != 0 {
				continue
			}
			if fe := e.entry(ino, fmt.Sprintf("inode_%d", ino), fmt.Sprintf("/$Verwaist/inode_%d", ino), true); fe != nil && fe.Size > 0 && len(fe.Runs) > 0 {
				if names == nil {
					names = e.journalNames()
				}
				if name, path := names.path(ino, e.dirPath); name != "" {
					fe.Name, fe.Path = name, path
				}
				out = append(out, fe)
			}
		}
		if progress != nil {
			progress(int64(g+1)*int64(e.ipg), int64(e.inodes))
		}
	}
	return out
}

func (e *Ext) journalDir(ino uint32) *extInode {
	if e.jmap == nil {
		e.loadJournal()
	}
	blk, o, ok := e.inodeLoc(ino)
	if !ok {
		return nil
	}
	copies := e.jmap[blk]
	for i := len(copies) - 1; i >= 0; i-- {
		in := parseInode(read(e.r, copies[i]+o, int(e.isz)))
		if in != nil && in.isDir && in.dtime == 0 {
			if _, ok := e.runs(in); ok {
				return in
			}
		}
	}
	return nil
}

func (e *Ext) entry(ino uint32, name, path string, del bool) *FileEntry {
	raw := e.inode(ino)
	in := parseInode(raw)
	if in == nil {
		return nil
	}
	fe := &FileEntry{ID: uint64(ino), Name: name, Path: path, Deleted: del, Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.crtime, fs: e}
	if !del {
		fe.Size = in.size
		fe.Chance = "vorhanden"
		// „Schneller“ symbolischer Link: das Ziel (unter 60 Byte) steht direkt im Inode, es gibt keine Blöcke.
		if in.mode&0xF000 == 0xA000 && in.size < 60 && in.flags&0x10080000 == 0 {
			fe.Resident = append([]byte(nil), in.iblock[:in.size]...)
			fe.Note = "Verknüpfung → " + string(fe.Resident)
			return fe
		}
		if in.flags&0x10000000 != 0 && len(raw) >= 100 {
			n := in.size
			if n > 60 {
				n = 60
			}
			fe.Resident = append([]byte(nil), raw[40:40+n]...)
			return fe
		}
		fe.Runs = e.liveRuns(in)
		return fe
	}
	src := "Inode"
	runs, ok := e.runs(in)
	size := in.size
	if ok && !e.covers(in, runs) {
		ok = false // Blockliste unvollständig (teilweise gelöscht) → Journal bevorzugen
	}
	if !ok || size == 0 {
		if jin := e.journalInode(ino); jin != nil {
			runs, _ = e.runs(jin)
			size = jin.size
			fe.Modified, fe.Accessed, fe.Changed, fe.Created = jin.mtime, jin.atime, jin.ctime, jin.crtime
			src = "Journal"
			ok = true
		}
	}
	if !ok {
		fe.Chance = "verloren (Blockzeiger gelöscht, keine Journal-Kopie)"
		fe.Note = "nur per Carving auffindbar"
		return fe
	}
	fe.Runs, fe.Size = runs, size
	used, total := 0, 0
	for _, r := range runs {
		if r.LCN < 0 {
			continue
		}
		step := r.Length/32 + 1
		for b := r.LCN; b < r.LCN+r.Length; b += step {
			total++
			if e.blockUsed(uint64(b)) {
				used++
			}
		}
	}
	switch {
	case total == 0:
		fe.Chance = "unbekannt"
	case used == 0:
		fe.Chance = "gut"
	case used == total:
		fe.Chance = "überschrieben"
	default:
		fe.Chance = "teilweise überschrieben"
	}
	if src == "Journal" {
		fe.Note = "Blockliste aus dem Journal rekonstruiert"
	}
	return fe
}

var _ = strings.TrimSpace
