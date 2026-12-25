package fsx

import (
	"encoding/binary"
	"hash/crc32"
	"io"

	"github.com/flexit01/festplatten/internal/num"
)

// Evidence prüft Strukturen, die ihre eigene Nummer oder eine Prüfsumme tragen: good stimmen, bad liegen nicht dort,
// wo sie sein müssten. Damit lässt sich erkennen, ob ein zusammengesetztes Laufwerk (RAID) richtig zusammengesetzt
// ist. Es sind höchstens ein paar hundert kleine Lesezugriffe. 0, 0: für dieses Dateisystem keine Aussage.
func Evidence(r ReaderAt, off int64) (good, bad int) {
	inf := Detect(r, off)
	if inf == nil {
		return 0, 0
	}
	t := &tally{}
	t.r = &lossReader{r, &t.lost}
	switch inf.Type {
	case "NTFS":
		t.ntfs(off)
	case "ext2", "ext3", "ext4":
		t.ext(off)
	case "FAT12", "FAT16", "FAT32":
		t.fat(off)
	case "exFAT":
		t.exfat(off)
	case "XFS":
		t.xfs(off)
	case "btrfs":
		t.btrfs(off)
	}
	return t.good, t.bad
}

const evidenceMax = 256

type tally struct {
	r         ReaderAt
	good, bad int
	lost      bool // seit der letzten Zählung war etwas unlesbar
}

// lossReader merkt sich Lesefehler: Ein defekter Sektor sagt nichts über die Zusammenstellung.
type lossReader struct {
	ReaderAt
	lost *bool
}

func (l *lossReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := l.ReaderAt.ReadAt(p, off)
	if err != nil && err != io.EOF {
		*l.lost = true
	}
	return n, err
}

func (t *tally) count(ok bool) {
	switch {
	case ok:
		t.good++
	case !t.lost:
		t.bad++
	}
	t.lost = false
}

func (t *tally) full() bool { return t.good+t.bad >= evidenceMax }

// spread liefert bis zu dense Werte ab 0 und danach bis zu wide gleichmäßig verteilte unter n.
func spread(n, dense, wide int64) []int64 {
	var out []int64
	for i := int64(0); i < n && i < dense; i++ {
		out = append(out, i)
	}
	if n > dense {
		step := (n-dense)/wide + 1
		for i := dense; i < n; i += step {
			out = append(out, i)
		}
	}
	return out
}

// ntfs: Jeder MFT-Datensatz kennt seine Nummer (seit Windows XP).
func (t *tally) ntfs(off int64) {
	n, err := openNTFSHeader(t.r, off)
	if err != nil {
		return
	}
	for _, i := range spread(n.initRecords, 64, evidenceMax-64) {
		if i >= 16 && i < 24 { // reserviert, oft ohne Nummer
			continue
		}
		o, ok := n.recordOffset(i)
		if !ok {
			t.count(false)
			continue
		}
		b := read(t.r, o, 48)
		if len(b) < 48 {
			t.count(false)
			continue
		}
		t.count(string(b[:4]) == "FILE" && (le16(b, 4) < 0x30 || le32(b, 44) == uint32(i)))
	}
	// $LogFile: lauter Seiten mit Kennung oder unbeschrieben (0xFF)
	t.ntfsPages(n, 2, func(_ int64, b []byte) bool {
		switch string(b[:4]) {
		case "RSTR", "RCRD", "CHKD", "\xff\xff\xff\xff":
			return true
		}
		return false
	})
	// $UpCase: Die meisten Zeichen werden auf sich selbst abgebildet
	t.ntfsPages(n, 10, func(page int64, b []byte) bool {
		self := 0
		for i := 0; i+2 <= len(b); i += 2 {
			if int64(le16(b, i)) == page*2048+int64(i/2) {
				self++
			}
		}
		return self > 1024
	})
}

// ntfsPages prüft bis zu 48 Seiten (4 KiB) der Datei mit dieser Datensatznummer.
func (t *tally) ntfsPages(n *NTFS, rec int64, ok func(page int64, b []byte) bool) {
	b, err := n.record(rec)
	if err != nil {
		return
	}
	for _, a := range attrs(b) {
		if a.typ != 0x80 || !a.nonRes || a.name != "" {
			continue
		}
		file := &NTFS{off: n.off, cluster: n.cluster, recSize: 4096, mftRuns: n.validRuns(a.runs)}
		for _, i := range spread(a.initSize/4096, 16, 32) {
			if o, found := file.recordOffset(i); found {
				p := read(t.r, o, 4096)
				t.count(len(p) == 4096 && ok(i, p))
			}
		}
	}
}

// ext: Inodes mit Prüfsumme (ext4) enthalten ihre Nummer, und jeder Ordner nennt sich in „.“ selbst.
func (t *tally) ext(off int64) {
	e, err := openExtHeader(t.r, off)
	if err != nil {
		return
	}
	sb := read(t.r, off+1024, 1024)
	seed, sums := extSeed(sb)
	bmBytes := int64(le32(sb, 36) / 8)
	if int64(e.ipg) > 8*e.bs || bmBytes > e.bs { // eine Belegungskarte ist höchstens einen Block groß
		return
	}
	groups := int64(e.groups)
	if e.incompat&0x10 != 0 && groups > e.bs/e.descSize { // META_BG: spätere Deskriptoren liegen anderswo
		groups = e.bs / e.descSize
	}
	quota := evidenceMax / groups // wenige Gruppen: dafür mehr Inodes je Gruppe
	if quota > 128 {
		quota = 128
	} else if quota < 4 {
		quota = 4
	}
	for _, g := range spread(groups, 8, 56) {
		if t.full() {
			return
		}
		d := read(t.r, off+int64(e.firstData+1)*e.bs+g*e.descSize, int(e.descSize))
		if int64(len(d)) < e.descSize {
			t.count(false)
			continue
		}
		bm, tb := uint64(le32(d, 4)), uint64(le32(d, 8))
		if e.descSize >= 64 {
			bm |= uint64(le32(d, 0x24)) << 32
			tb |= uint64(le32(d, 0x28)) << 32
		}
		if bm == 0 || bm >= e.blocks || tb == 0 || tb >= e.blocks {
			t.count(false)
			continue
		}
		if le32(sb, 100)&0x410 != 0 && le16(d, 18)&1 != 0 { // Inodes dieser Gruppe sind noch nicht angelegt
			continue
		}
		used := read(t.r, off+int64(bm)*e.bs, int((e.ipg+7)/8))
		if sums {
			t.count(extBitmapSum(d, used, seed, 0x1A))
			if le16(d, 18)&2 == 0 { // Blockbelegung ist angelegt
				bb := uint64(le32(d, 0))
				if e.descSize >= 64 {
					bb |= uint64(le32(d, 0x20)) << 32
				}
				t.count(bb < e.blocks && extBitmapSum(d, read(t.r, off+int64(bb)*e.bs, int(bmBytes)), seed, 0x18))
			}
		}
		var inos []uint32
		for i := uint32(0); i < e.ipg && int(i/8) < len(used); i++ {
			if ino := uint32(g)*e.ipg + i + 1; used[i/8]&(1<<(i%8)) != 0 && (ino >= 11 || ino == 2) { // reservierte sind oft leer
				inos = append(inos, i)
			}
		}
		for _, k := range spread(int64(len(inos)), 4, quota) {
			i := inos[k]
			t.extInode(e, read(t.r, off+int64(tb)*e.bs+int64(i)*e.isz, int(e.isz)), uint32(g)*e.ipg+i+1, seed, sums)
		}
	}
}

func (t *tally) extInode(e *Ext, b0 []byte, ino, seed uint32, sums bool) {
	in := parseInode(b0)
	if in == nil {
		t.count(false)
		return
	}
	switch in.mode >> 12 {
	case 1, 2, 4, 6, 8, 10, 12:
	default:
		t.count(false)
		return
	}
	if sums {
		t.count(extInodeSum(b0, ino, seed))
	}
	if !in.isDir || in.flags&0x10000000 != 0 { // Ordner im Inode selbst (INLINE_DATA) haben keinen Block
		return
	}
	blk, cnt := uint64(le32(in.iblock, 0)), int64(1)
	if in.flags&0x80000 != 0 {
		if le16(in.iblock, 0) != 0xF30A {
			t.count(false)
			return
		}
		if le16(in.iblock, 6) != 0 { // tieferer Baum
			return
		}
		blk, cnt = uint64(le32(in.iblock, 20))|uint64(le16(in.iblock, 18))<<32, int64(le16(in.iblock, 16))
	}
	if blk == 0 || blk >= e.blocks {
		t.count(false)
		return
	}
	d := read(t.r, e.off+int64(blk)*e.bs, 12)
	t.count(len(d) == 12 && le32(d, 0) == ino && d[6] == 1 && d[8] == '.')
	for i := int64(0); sums && i < cnt && i < 32; i++ {
		b := read(t.r, e.off+(int64(blk)+i)*e.bs, int(e.bs))
		if n := len(b) - 12; n > 0 && le32(b, n) == 0 && le32(b, n+4) == 0xDE00000C {
			t.count(crc32cRaw(extOwner(b0[100:104], ino, seed), b[:n]) == le32(b, n+8))
		}
	}
}

// extOwner: Startwert für alles, was zu einem Inode gehört.
func extOwner(gen []byte, ino, seed uint32) uint32 {
	var nr [8]byte
	binary.LittleEndian.PutUint32(nr[:], ino)
	copy(nr[4:], gen)
	return crc32cRaw(seed, nr[:])
}

func extBitmapSum(desc, bm []byte, seed uint32, at int) bool {
	c := crc32cRaw(seed, bm)
	if len(desc) >= 64 {
		return c == uint32(le16(desc, at))|uint32(le16(desc, at+0x20))<<16
	}
	return c&0xFFFF == uint32(le16(desc, at))
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// crc32cRaw rechnet wie der Linux-Kern: ohne Umkehrung am Anfang und Ende.
func crc32cRaw(c uint32, b []byte) uint32 { return ^crc32.Update(^c, castagnoli, b) }

// extSeed liefert den Startwert der Prüfsummen; false: Das Dateisystem hat keine (metadata_csum fehlt).
func extSeed(sb []byte) (uint32, bool) {
	if len(sb) < 1024 || le32(sb, 100)&0x400 == 0 {
		return 0, false
	}
	if le32(sb, 96)&0x2000 != 0 {
		return le32(sb, 0x270), true
	}
	return crc32cRaw(0xFFFFFFFF, sb[104:120]), true
}

func extInodeSum(b []byte, ino, seed uint32) bool {
	c := append([]byte(nil), b...)
	want, mask := uint32(le16(b, 0x7C)), uint32(0xFFFF)
	c[0x7C], c[0x7D] = 0, 0
	if len(b) > 0x84 && le16(b, 0x80) >= 4 {
		want, mask = want|uint32(le16(b, 0x82))<<16, 0xFFFFFFFF
		c[0x82], c[0x83] = 0, 0
	}
	return crc32cRaw(extOwner(b[100:104], ino, seed), c)&mask == want
}

// fat: Die beiden FAT-Kopien sind gleich, und jeder Ordner nennt in „.“ seinen eigenen Cluster.
func (t *tally) fat(off int64) {
	f, err := openFATHeader(t.r, off)
	if err != nil {
		return
	}
	if f.rootOff-f.fatOff >= 2*f.fatSize {
		for _, k := range spread(f.fatSize/4096, 16, 48) {
			a, b := read(t.r, f.fatOff+k*4096, 4096), read(t.r, f.fatOff+f.fatSize+k*4096, 4096)
			if len(a) == 4096 && len(b) == 4096 && !(allZero(a) && allZero(b)) {
				t.count(string(a) == string(b))
			}
		}
	}
	dir := func(at, n int64) []byte {
		if n > 64<<10 {
			n = 64 << 10
		}
		return read(t.r, at, int(n))
	}
	b := dir(f.rootOff, f.rootLen)
	if f.kind == "FAT32" {
		b = dir(f.clusterOff(f.rootClus), f.cluster)
	}
	todo, seen := [][]byte{b}, map[uint32]bool{f.rootClus: true}
	for len(todo) > 0 && !t.full() {
		b, todo = todo[0], todo[1:]
		for p := 0; p+32 <= len(b) && b[p] != 0 && !t.full(); p += 32 {
			ent := b[p : p+32]
			if ent[0] == 0xE5 || ent[0] == '.' || ent[11]&0x3F == 0x0F || ent[11]&0x18 != 0x10 {
				continue
			}
			c := fatCluster(ent)
			if c < 2 || c >= f.clusters+2 || seen[c] {
				t.count(seen[c] && c >= 2)
				continue
			}
			seen[c] = true
			sub := dir(f.clusterOff(c), f.cluster)
			ok := len(sub) >= 32 && string(sub[:11]) == ".          " && fatCluster(sub) == c
			if t.count(ok); ok {
				todo = append(todo, sub)
			}
		}
	}
}

func fatCluster(ent []byte) uint32 { return uint32(le16(ent, 26)) | uint32(le16(ent, 20))<<16 }

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// exfat: Jeder Eintrag trägt eine Prüfsumme, die Umschreibtabelle auch.
func (t *tally) exfat(off int64) {
	f, err := openFATHeader(t.r, off)
	if err != nil {
		return
	}
	todo, seen := []uint32{f.rootClus}, map[uint32]bool{f.rootClus: true}
	for len(todo) > 0 && !t.full() {
		n := f.cluster
		if n > 64<<10 {
			n = 64 << 10
		}
		b := read(t.r, f.clusterOff(todo[0]), int(n))
		todo = todo[1:]
		if len(b) < 32 {
			t.count(false)
			continue
		}
		for p := 0; p+32 <= len(b) && b[p] != 0 && !t.full(); {
			switch {
			case b[p] == 0x82:
				if sz := le64(b, p+24); sz <= 1<<20 && le32(b, p+20) >= 2 {
					t.count(exfatTableSum(read(t.r, f.clusterOff(le32(b, p+20)), int(sz))) == le32(b, p+4))
				}
				p += 32
			case b[p] == 0x85:
				end := p + 32*(int(b[p+1])+1)
				if end > len(b) {
					return
				}
				ok := exfatSetSum(b[p:end]) == le16(b, p+2)
				t.count(ok)
				if ok && end >= p+64 && le16(b, p+4)&0x10 != 0 {
					if c := le32(b, p+32+20); c >= 2 && c < f.clusters+2 && !seen[c] {
						seen[c] = true
						todo = append(todo, c)
					}
				}
				p = end
			case b[p]&0x80 == 0 || b[p] == 0x81 || b[p] == 0x83 || b[p] == 0xA0 || b[p] >= 0xC0:
				p += 32
			default:
				t.count(false)
				p = len(b)
			}
		}
	}
}

func exfatSetSum(b []byte) uint16 {
	var s uint16
	for i, x := range b {
		if i != 2 && i != 3 {
			s = s<<15 | s>>1
			s += uint16(x)
		}
	}
	return s
}

func exfatTableSum(b []byte) uint32 {
	var s uint32
	for _, x := range b {
		s = s<<31 | s>>1
		s += uint32(x)
	}
	return s
}

// xfs: Jede Gruppe kennt ihre Nummer, ab Version 5 auch jeder Inode.
func (t *tally) xfs(off int64) {
	x, err := OpenXFS(t.r, off)
	if err != nil {
		return
	}
	for _, ag := range spread(int64(x.agcount), 8, 24) {
		start := off + ag*int64(x.agblocks)*x.bs
		h := read(t.r, start, int(3*x.sectsize))
		if int64(len(h)) < 3*x.sectsize {
			t.count(false)
			continue
		}
		agf, agi := h[x.sectsize:], h[2*x.sectsize:]
		t.count(string(h[:4]) == "XFSB")
		t.count(string(agf[:4]) == "XAGF" && be32(agf, 8) == uint32(ag))
		ok := string(agi[:4]) == "XAGI" && be32(agi, 8) == uint32(ag)
		if t.count(ok); ok {
			t.xfsInodes(x, uint64(ag), uint64(be32(agi, 20)))
		}
	}
}

func (t *tally) xfsInodes(x *XFS, ag, bno uint64) {
	hdr := 16
	if x.v5 {
		hdr = 56
	}
	for depth := 0; depth < 8; depth++ {
		var b []byte
		if bno < x.agblocks {
			b = read(x.r, x.off+int64(ag*x.agblocks+bno)*x.bs, int(x.bs))
		}
		ok := len(b) > hdr && (string(b[:4]) == "IAB3" || string(b[:4]) == "IABT")
		if t.count(ok); !ok {
			return
		}
		cnt := int(be16(b, 6))
		if be16(b, 4) != 0 {
			at := hdr + (len(b)-hdr)/8*4
			if cnt == 0 || at+4 > len(b) {
				return
			}
			bno = uint64(be32(b, at))
			continue
		}
		for _, i := range spread(int64(cnt), 8, 24) {
			p := hdr + 16*int(i)
			if p+16 > len(b) {
				return
			}
			ino := ag<<(x.agblklog+x.inopblog) | uint64(be32(b, p))
			if be64(b, p+8)&1 != 0 { // erster Inode des Blocks ist frei
				continue
			}
			o, ok := x.inoToByte(ino)
			in := read(x.r, o, 176)
			t.count(ok && len(in) == 176 && string(in[:2]) == "IN" && (!x.v5 || be64(in, 152) == ino))
		}
		return
	}
}

// btrfs: Jeder Knoten trägt Adresse und Prüfsumme.
func (t *tally) btrfs(off int64) {
	b, err := OpenBtrfs(t.r, off)
	if err != nil {
		if !t.lost { // Der Superblock stimmt, die Zuordnung dahinter nicht
			t.bad += 4
		}
		return
	}
	if b.ndevs > 1 { // liegt zum Teil auf anderen Laufwerken
		return
	}
	todo := []uint64{le64(b.sb, 0x50), le64(b.sb, 0x58)}
	seen := map[uint64]bool{}
	for len(todo) > 0 && !t.full() {
		at := todo[0]
		if todo = todo[1:]; at == 0 || seen[at] {
			continue
		}
		seen[at] = true
		n := b.node(at)
		if t.count(n != nil); n == nil {
			continue
		}
		if n[0x64] == 0 {
			b.leafItems(n, func(k btrfsKey, v []byte) {
				if k.typ == btRootItem && len(v) >= 184 {
					todo = append(todo, le64(v, 176))
				}
			})
			continue
		}
		cnt := num.Len(le32(n, 0x60))
		for i := 0; i < cnt && 0x65+33*(i+1) <= len(n); i++ {
			todo = append(todo, le64(n, 0x65+33*i+17))
		}
	}
}
