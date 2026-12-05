package fsx

import (
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"time"
)

// XFS ist ein geöffnetes XFS-Dateisystem (v4/v5).
type XFS struct {
	r         ReaderAt
	off       int64
	bs        int64
	dblocks   uint64
	agblocks  uint64
	agcount   uint32
	isz       int64
	inopblog  uint
	agblklog  uint
	rootIno   uint64
	v5        bool
	ftype     bool
	sectsize  int64
	dirBlkLog uint
}

func be16(b []byte, o int) uint16 { return binary.BigEndian.Uint16(b[o:]) }

// OpenXFS öffnet XFS ab off.
func OpenXFS(r ReaderAt, off int64) (*XFS, error) {
	sb := read(r, off, 512)
	if len(sb) < 512 || string(sb[:4]) != "XFSB" {
		return nil, fmt.Errorf("kein XFS-Superblock")
	}
	x := &XFS{r: r, off: off, bs: int64(be32(sb, 4)), dblocks: be64(sb, 8), rootIno: be64(sb, 56),
		agblocks: uint64(be32(sb, 84)), agcount: be32(sb, 88), sectsize: int64(be16(sb, 102)), isz: int64(be16(sb, 104)),
		inopblog: uint(sb[123]), agblklog: uint(sb[124])}
	ver := be16(sb, 100) & 0xf
	x.v5 = ver == 5
	x.dirBlkLog = uint(sb[192])
	if x.v5 {
		x.ftype = be32(sb, 216)&1 != 0 // incompat FTYPE
	} else {
		x.ftype = be32(sb, 200)&0x200 != 0 // features2 FTYPE
	}
	if x.bs < 512 || x.bs > 65536 || x.isz < 256 || x.isz > 2048 || x.agblocks == 0 || x.agcount == 0 || x.agcount > 1<<20 || x.agblklog > 31 || x.inopblog > 8 {
		return nil, fmt.Errorf("unplausible XFS-Parameter")
	}
	return x, nil
}

// Kind liefert "XFS".
func (x *XFS) Kind() string { return "XFS" }

func (x *XFS) fsbToByte(fsb uint64) int64 {
	agno := fsb >> x.agblklog
	agbno := fsb & (1<<x.agblklog - 1)
	return x.off + int64(agno*x.agblocks+agbno)*x.bs
}

func (x *XFS) inoToByte(ino uint64) (int64, bool) {
	ag := ino >> (x.agblklog + x.inopblog)
	agbno := (ino >> x.inopblog) & (1<<x.agblklog - 1)
	o := ino & (1<<x.inopblog - 1)
	if ag >= uint64(x.agcount) || agbno >= x.agblocks {
		return 0, false
	}
	return x.off + int64(ag*x.agblocks+agbno)*x.bs + int64(o)*x.isz, true
}

type xfsInode struct {
	mode    uint16
	format  byte
	size    int64
	mtime   time.Time
	atime   time.Time
	ctime   time.Time
	crtime  time.Time
	nexts   uint32
	forkoff int
	lit     []byte // Datenbereich (Daten-Fork)
	ok      bool
}

func (x *XFS) readInode(ino uint64) *xfsInode {
	o, ok := x.inoToByte(ino)
	if !ok {
		return nil
	}
	b := read(x.r, o, int(x.isz))
	return x.parseInode(b)
}

func (x *XFS) parseInode(b []byte) *xfsInode {
	if len(b) < 176 || string(b[:2]) != "IN" {
		return nil
	}
	in := &xfsInode{mode: be16(b, 2), format: b[5], size: int64(be64(b, 56)), nexts: be32(b, 76), forkoff: int(b[82]) * 8, ok: true}
	big := b[4] >= 3 && be64(b, 120)&0x8 != 0 // bigtime: Nanosekunden seit 1901-12-13
	ts := func(o int) time.Time {
		if big {
			ns := be64(b, o)
			return time.Unix(int64(ns/1e9)-(1<<31), int64(ns%1e9))
		}
		return time.Unix(int64(int32(be32(b, o))), int64(be32(b, o+4)))
	}
	in.atime, in.mtime, in.ctime = ts(32), ts(40), ts(48)
	if b[4] >= 3 && len(b) >= 152 {
		in.crtime = ts(144)
	}
	core := 100
	if b[4] >= 3 {
		core = 176
	}
	end := len(b)
	if in.forkoff > 0 && core+in.forkoff < end {
		end = core + in.forkoff
	}
	if core > end {
		return nil
	}
	in.lit = b[core:end]
	return in
}

type xfsExt struct {
	off, block, count uint64
}

func parseXFSExtents(lit []byte, max int, strict bool) []xfsExt {
	var out []xfsExt
	for i := 0; i+16 <= len(lit) && (max < 0 || i/16 < max); i += 16 {
		hi, lo := be64(lit, i), be64(lit, i+8)
		if hi == 0 && lo == 0 {
			if strict {
				break
			}
			continue
		}
		e := xfsExt{off: (hi & (1<<63 - 1)) >> 9, block: (hi&0x1FF)<<43 | lo>>21, count: lo & 0x1FFFFF}
		if e.count == 0 {
			break
		}
		out = append(out, e)
	}
	return out
}

func (x *XFS) validExt(e xfsExt) bool {
	agno := e.block >> x.agblklog
	agbno := e.block & (1<<x.agblklog - 1)
	return agno < uint64(x.agcount) && agbno+e.count <= x.agblocks && e.off < 1<<40
}

// extents liefert die Extents eines Inodes (Format extents oder btree).
func (x *XFS) extents(in *xfsInode, deleted bool) []xfsExt {
	switch in.format {
	case 2:
		n := int(in.nexts)
		if deleted || n == 0 {
			n = -1 // gelöscht: Zähler ist 0, Einträge stehen noch da
		}
		var out []xfsExt
		for _, e := range parseXFSExtents(in.lit, n, deleted) {
			if !x.validExt(e) {
				break
			}
			out = append(out, e)
		}
		return out
	case 3:
		return x.btreeExtents(in.lit)
	}
	return nil
}

func (x *XFS) btreeExtents(root []byte) []xfsExt {
	if len(root) < 4 {
		return nil
	}
	level := be16(root, 0)
	n := int(be16(root, 2))
	maxr := (len(root) - 4) / 16
	if n > maxr {
		return nil
	}
	var out []xfsExt
	ptrs := root[4+8*maxr:]
	var walk func(fsb uint64, depth int)
	walk = func(fsb uint64, depth int) {
		if depth > 8 || len(out) > 1<<20 {
			return
		}
		b := read(x.r, x.fsbToByte(fsb), int(x.bs))
		hdr := 24
		if x.v5 {
			hdr = 72
		}
		if len(b) < hdr || (string(b[:4]) != "BMA3" && string(b[:4]) != "BMAP") {
			return
		}
		lvl := be16(b, 4)
		cnt := int(be16(b, 6))
		if lvl == 0 {
			out = append(out, parseXFSExtents(b[hdr:hdr+16*cnt], cnt, false)...)
			return
		}
		mr := (len(b) - hdr) / 16
		for i := 0; i < cnt && i < mr; i++ {
			walk(be64(b, hdr+8*mr+8*i), depth+1)
		}
	}
	_ = level
	for i := 0; i < n && 8*i+8 <= len(ptrs); i++ {
		walk(be64(ptrs, 8*i), 0)
	}
	return out
}

func (x *XFS) extRuns(exts []xfsExt) []Run {
	var out []Run
	sort.Slice(exts, func(a, b int) bool { return exts[a].off < exts[b].off })
	for _, e := range exts {
		out = append(out, Run{LCN: x.fsbToByte(e.block), Length: int64(e.count)}) // LCN hier: Byte-Offset
	}
	return out
}

// Recover schreibt Dateiinhalt (Runs mit Byte-Offsets, Länge in Blöcken).
func (x *XFS) Recover(f *FileEntry, w io.Writer) error {
	if f.Size < 0 || f.Size > int64(x.dblocks)*x.bs {
		return fmt.Errorf("unplausible Dateigröße")
	}
	if f.Resident != nil {
		_, err := w.Write(f.Resident)
		return err
	}
	remaining := f.Size
	buf := make([]byte, x.bs)
	// Lücken über die logischen Offsets (sparse) berücksichtigen
	exts := f.xfsExt
	var pos int64
	for _, e := range exts {
		lo := int64(e.off) * x.bs
		for pos < lo && remaining > 0 {
			n := x.bs
			if n > remaining {
				n = remaining
			}
			w.Write(make([]byte, n))
			pos += n
			remaining -= n
		}
		base := x.fsbToByte(e.block)
		for b := int64(0); b < int64(e.count) && remaining > 0; b++ {
			k, _ := x.r.ReadAt(buf, base+b*x.bs)
			for i := k; i < len(buf); i++ {
				buf[i] = 0
			}
			n := x.bs
			if n > remaining {
				n = remaining
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			pos += n
			remaining -= n
		}
	}
	for remaining > 0 {
		n := x.bs
		if n > remaining {
			n = remaining
		}
		w.Write(make([]byte, n))
		remaining -= n
	}
	return nil
}

type xdirent struct {
	ino     uint64
	name    string
	deleted bool
}

// dirEntries liest ein Verzeichnis (shortform oder Datenblöcke) inkl. gelöschter Namen.
func (x *XFS) dirEntries(in *xfsInode) []xdirent {
	var out []xdirent
	if in.format == 1 { // shortform
		b := in.lit
		if len(b) < 6 {
			return nil
		}
		cnt := int(b[0])
		i8 := b[1] != 0
		isz := 4
		if i8 {
			cnt = int(b[1])
			isz = 8
		}
		p := 2 + isz
		for i := 0; i < cnt && p < len(b); i++ {
			nl := int(b[p])
			q := p + 3 + nl
			if x.ftype {
				q++
			}
			if q+isz > len(b) || nl == 0 {
				break
			}
			var ino uint64
			if isz == 8 {
				ino = be64(b, q)
			} else {
				ino = uint64(be32(b, q))
			}
			out = append(out, xdirent{ino, string(b[p+3 : p+3+nl]), false})
			p = q + isz
		}
		return out
	}
	dbs := x.bs << x.dirBlkLog
	for _, e := range x.extents(in, false) {
		if e.off >= (32<<30)/uint64(x.bs) { // nur Datenbereich (nicht Leaf/Free)
			continue
		}
		for blk := uint64(0); blk*uint64(x.bs) < e.count*uint64(x.bs); blk += uint64(dbs / x.bs) {
			b := read(x.r, x.fsbToByte(e.block)+int64(blk)*x.bs, int(dbs))
			out = append(out, x.parseDirData(b)...)
		}
	}
	return out
}

func (x *XFS) parseDirData(b []byte) []xdirent {
	if len(b) < 64 {
		return nil
	}
	magic := string(b[:4])
	hdr := 16
	switch magic {
	case "XDB3", "XDD3":
		hdr = 64
	case "XD2B", "XD2D":
	default:
		return nil
	}
	end := len(b)
	if magic == "XDB3" || magic == "XD2B" {
		// Blockformat: Tail (count, stale) am Ende, davor Leaf-Einträge
		// cnt begrenzen, bevor multipliziert wird (8*cnt läuft sonst auf 32 Bit über bzw. ist negativ)
		cnt := int(be32(b, len(b)-8))
		if cnt < 0 || cnt > (len(b)-8-hdr)/8 {
			end = hdr
		} else {
			end = len(b) - 8 - 8*cnt
		}
	}
	var out []xdirent
	for p := hdr; p+12 <= end; {
		if be16(b, p) == 0xFFFF { // freier Bereich – evtl. gelöschter Eintrag
			l := int(be16(b, p+2))
			if l < 8 || p+l > end {
				break
			}
			// gelöscht: Bytes 4..7 = untere 32 Bit der Inode-Nummer, danach Länge+Name
			if l >= 12 {
				nl := int(b[p+8])
				if nl > 0 && p+9+nl <= p+l && validName(b[p+9:p+9+nl]) {
					out = append(out, xdirent{uint64(be32(b, p+4)), string(b[p+9 : p+9+nl]), true})
				}
			}
			p += l
			continue
		}
		ino := be64(b, p)
		nl := int(b[p+8])
		if nl == 0 || p+9+nl > end {
			break
		}
		name := string(b[p+9 : p+9+nl])
		size := 8 + 1 + nl + 2
		if x.ftype {
			size++
		}
		size = (size + 7) &^ 7
		out = append(out, xdirent{ino, name, false})
		p += size
	}
	return out
}

// List liefert Dateien.
func (x *XFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	var out []*FileEntry
	named := map[uint64]bool{}
	type job struct {
		ino  uint64
		path string
		lvl  int
	}
	q := []job{{x.rootIno, "", 0}}
	seen := map[uint64]bool{}
	for len(q) > 0 && len(out) < 2000000 {
		j := q[0]
		q = q[1:]
		if seen[j.ino] || j.lvl > 64 {
			continue
		}
		seen[j.ino] = true
		in := x.readInode(j.ino)
		if in == nil || in.mode&0xF000 != 0x4000 {
			continue
		}
		for _, d := range x.dirEntries(in) {
			if d.name == "." || d.name == ".." {
				continue
			}
			p := j.path + "/" + d.name
			ci := x.readInode(d.ino)
			if ci == nil {
				continue
			}
			if ci.mode&0xF000 == 0x4000 && !d.deleted {
				q = append(q, job{d.ino, p, j.lvl + 1})
				continue
			}
			del := d.deleted || ci.mode == 0
			if deletedOnly && !del {
				continue
			}
			if fe := x.entry(d.ino, ci, d.name, p, del); fe != nil {
				named[d.ino] = true
				out = append(out, fe)
			}
		}
	}
	// gelöschte Inodes ohne Namen über die Inode-B-Bäume finden
	for ag := uint32(0); ag < x.agcount; ag++ {
		for _, ino := range x.agInodes(ag) {
			if named[ino] {
				continue
			}
			in := x.readInode(ino)
			if in == nil || in.mode != 0 || in.format != 2 {
				continue
			}
			if fe := x.entry(ino, in, fmt.Sprintf("inode_%d", ino), fmt.Sprintf("/$Verwaist/inode_%d", ino), true); fe != nil && fe.Size > 0 {
				out = append(out, fe)
			}
		}
		if progress != nil {
			progress(int64(ag+1), int64(x.agcount))
		}
	}
	return out, nil
}

func (x *XFS) entry(ino uint64, in *xfsInode, name, path string, del bool) *FileEntry {
	fe := &FileEntry{ID: ino, Name: name, Path: path, Deleted: del, Modified: in.mtime, Accessed: in.atime, Changed: in.ctime, Created: in.crtime, fs: x}
	if in.format == 1 && !del {
		n := in.size
		if n > int64(len(in.lit)) || n < 0 {
			n = int64(len(in.lit))
		}
		fe.Resident = append([]byte(nil), in.lit[:n]...)
		fe.Size = n
		fe.Chance = "vorhanden"
		return fe
	}
	exts := x.extents(in, del)
	fe.xfsExt = exts
	fe.Runs = x.extRuns(append([]xfsExt(nil), exts...))
	if !del {
		fe.Size = in.size
		fe.Chance = "vorhanden"
		return fe
	}
	if len(exts) == 0 {
		fe.Chance = "verloren (Extents gelöscht)"
		return fe
	}
	var blocks uint64
	for _, e := range exts {
		if end := e.off + e.count; end > blocks {
			blocks = end
		}
	}
	fe.Size = in.size
	if fe.Size == 0 || fe.Size > int64(blocks)*x.bs {
		fe.Size = int64(blocks) * x.bs
		fe.Note = "Größe auf Blockgrenze gerundet (XFS löscht die Dateigröße)"
	}
	fe.Chance = "gut (Extents erhalten)"
	return fe
}

// agInodes liest alle Inode-Nummern einer AG über den Inode-B-Baum (inobt).
func (x *XFS) agInodes(ag uint32) []uint64 {
	agStart := x.off + int64(uint64(ag)*x.agblocks)*x.bs
	agi := read(x.r, agStart+2*x.sectsize, int(x.sectsize))
	if len(agi) < 32 || string(agi[:4]) != "XAGI" {
		return nil
	}
	root := uint64(be32(agi, 20))
	var out []uint64
	hdr := 16
	if x.v5 {
		hdr = 56
	}
	var walk func(bno uint64, depth int)
	walk = func(bno uint64, depth int) {
		if depth > 8 || bno >= x.agblocks || len(out) > 1<<22 {
			return
		}
		b := read(x.r, agStart+int64(bno)*x.bs, int(x.bs))
		if len(b) < hdr || (string(b[:4]) != "IAB3" && string(b[:4]) != "IABT") {
			return
		}
		lvl := be16(b, 4)
		cnt := int(be16(b, 6))
		if lvl == 0 {
			for i := 0; i < cnt && hdr+16*i+16 <= len(b); i++ {
				r := b[hdr+16*i:]
				start := uint64(be32(r, 0))
				for k := uint64(0); k < 64; k++ {
					agino := start + k
					out = append(out, uint64(ag)<<(x.agblklog+x.inopblog)|agino)
				}
			}
			return
		}
		mr := (len(b) - hdr) / 8
		for i := 0; i < cnt && i < mr; i++ {
			walk(uint64(be32(b, hdr+4*mr+4*i)), depth+1)
		}
	}
	walk(root, 0)
	return out
}

func init() {
	extraOpeners["XFS"] = func(r ReaderAt, off int64) (Lister, error) { return OpenXFS(r, off) }
}
