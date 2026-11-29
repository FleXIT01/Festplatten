package fsx

import (
	"errors"
	"sort"
)

// Belegungskarten: welche Bereiche eines Dateisystems Metadaten bzw. Daten enthalten und welche
// frei sind. Grundlage für „zuerst das Wichtige retten“ (defekte Laufwerke) und für Klonen/Sichern
// nur belegter Bereiche. Bereiche sind absolute Byte-Bereiche [Offset, Länge] auf dem Gerät.

// Allocation beschreibt die Belegung eines Dateisystems.
type Allocation struct {
	FS        string
	Start     int64      // Beginn des Dateisystems (absolut)
	Size      int64      // vom Dateisystem verwaltete Größe
	Unit      int64      // Cluster- bzw. Blockgröße
	Meta      [][2]int64 // Metadaten (Bootsektor, MFT, Inode-Tabellen, FAT …)
	Free      [][2]int64 // freie Bereiche
	UsedBytes int64
}

// AllocationAt ermittelt die Belegung des Dateisystems ab off (NTFS, ext2/3/4, FAT, exFAT).
func AllocationAt(r ReaderAt, off int64) (*Allocation, error) {
	if n, err := OpenNTFS(r, off); err == nil {
		return n.allocation()
	}
	if e, err := OpenExt(r, off); err == nil {
		return e.allocation()
	}
	if f, err := OpenFAT(r, off); err == nil {
		return f.allocation()
	}
	return nil, errors.New("Belegung nur für NTFS, ext2/3/4, FAT und exFAT bekannt")
}

// freeRuns fasst freie Einheiten (unit Bytes) zu Bereichen zusammen.
type runBuilder struct {
	out        [][2]int64
	start, len int64
}

func (b *runBuilder) add(off, n int64) {
	if b.len > 0 && b.start+b.len == off {
		b.len += n
		return
	}
	b.flush()
	b.start, b.len = off, n
}

func (b *runBuilder) flush() {
	if b.len > 0 {
		b.out = append(b.out, [2]int64{b.start, b.len})
	}
	b.len = 0
}

func (a *Allocation) finish(free *runBuilder) *Allocation {
	free.flush()
	a.Free = free.out
	var f int64
	for _, r := range a.Free {
		f += r[1]
	}
	a.UsedBytes = a.Size - f
	a.Meta = Merge(a.Meta)
	return a
}

// ---------- NTFS ----------

func (n *NTFS) allocation() (*Allocation, error) {
	if int64(len(n.bitmap))*8 < n.totalClust {
		return nil, errors.New("NTFS: Belegungsbitmap ($Bitmap) nicht vollständig lesbar")
	}
	a := &Allocation{FS: "NTFS", Start: n.off, Size: n.totalClust * n.cluster, Unit: n.cluster}
	a.Meta = append(a.Meta, [2]int64{n.off, 16 * n.bps}) // Bootsektor und Boot-Code
	for _, r := range n.mftRuns {
		a.Meta = append(a.Meta, [2]int64{n.off + r.LCN*n.cluster, r.Length * n.cluster})
	}
	var fr runBuilder
	for c := int64(1); c < n.totalClust; c++ { // Cluster 0 (Bootsektor) ist immer belegt
		if n.bitmap[c/8]&(1<<(uint(c)%8)) == 0 {
			fr.add(n.off+c*n.cluster, n.cluster)
		}
	}
	return a.finish(&fr), nil
}

// ---------- ext2/3/4 ----------

func (e *Ext) allocation() (*Allocation, error) {
	sb := read(e.r, e.off+1024, 1024)
	if len(sb) < 1024 {
		return nil, errors.New("ext: Superblock nicht lesbar")
	}
	a := &Allocation{FS: e.kind, Start: e.off, Size: int64(e.blocks) * e.bs, Unit: e.bs}
	compat, roCompat := le32(sb, 92), le32(sb, 100)
	sparse := roCompat&0x1 != 0
	conservative := e.incompat&0x10 != 0 || compat&0x200 != 0 // meta_bg, sparse_super2: Gruppen ohne Bitmap ganz behalten
	gdtBlocks := (int64(e.groups)*e.descSize + e.bs - 1) / e.bs
	resGDT := int64(le16(sb, 0xCE))
	hasSuper := func(g uint32) bool {
		if g <= 1 || !sparse {
			return true
		}
		for _, p := range []uint32{3, 5, 7} {
			x := p
			for x < g {
				x *= p
			}
			if x == g {
				return true
			}
		}
		return false
	}
	itBlocks := (int64(e.ipg)*e.isz + e.bs - 1) / e.bs
	blk := func(b uint64, n int64) [2]int64 { return [2]int64{e.off + int64(b)*e.bs, n * e.bs} }
	a.Meta = append(a.Meta, [2]int64{e.off, (int64(e.firstData) + 1 + gdtBlocks + resGDT) * e.bs})
	var fr runBuilder
	for g := uint32(0); g < e.groups; g++ {
		d := e.desc(g)
		if d == nil {
			return nil, errors.New("ext: Gruppendeskriptor fehlt")
		}
		bb, ib, it := uint64(le32(d, 0)), uint64(le32(d, 4)), uint64(le32(d, 8))
		if e.descSize >= 64 {
			bb |= uint64(le32(d, 0x20)) << 32
			ib |= uint64(le32(d, 0x24)) << 32
			it |= uint64(le32(d, 0x28)) << 32
		}
		a.Meta = append(a.Meta, blk(bb, 1), blk(ib, 1), blk(it, itBlocks))
		first := e.firstData + uint64(g)*uint64(e.bpg)
		count := uint64(e.bpg)
		if first+count > e.blocks {
			count = e.blocks - first
		}
		flags := le16(d, 0x12)
		var used func(i uint64) bool
		if flags&0x2 != 0 { // BLOCK_UNINIT: Bitmap nicht angelegt, Belegung ergibt sich aus den Metadaten
			if conservative {
				continue
			}
			meta := map[uint64]bool{}
			if hasSuper(g) {
				for i := uint64(0); i < uint64(1+gdtBlocks+resGDT); i++ {
					meta[first+i] = true
				}
			}
			for _, x := range [][2]uint64{{bb, 1}, {ib, 1}, {it, uint64(itBlocks)}} {
				for i := uint64(0); i < x[1]; i++ {
					meta[x[0]+i] = true
				}
			}
			used = func(i uint64) bool { return meta[first+i] }
		} else {
			bm := read(e.r, e.off+int64(bb)*e.bs, int(e.bs))
			if int64(len(bm)) < e.bs {
				return nil, errors.New("ext: Blockbitmap nicht lesbar")
			}
			used = func(i uint64) bool { return bm[i/8]&(1<<(i%8)) != 0 }
		}
		for i := uint64(0); i < count; i++ {
			if !used(i) {
				fr.add(e.off+int64(first+i)*e.bs, e.bs)
			}
		}
	}
	return a.finish(&fr), nil
}

// ---------- FAT12/16/32, exFAT ----------

func (f *FAT) allocation() (*Allocation, error) {
	if f.kind == "exFAT" && f.bitmap == nil {
		f.loadExFATBitmap()
		if f.bitmap == nil {
			return nil, errors.New("exFAT: Belegungsbitmap nicht gefunden")
		}
	}
	a := &Allocation{FS: f.kind, Start: f.off, Size: f.dataOff - f.off + int64(f.clusters)*f.cluster, Unit: f.cluster}
	a.Meta = append(a.Meta, [2]int64{f.off, f.dataOff - f.off}) // Bootsektor, FATs, Stammverzeichnis
	if f.rootClus >= 2 {
		for _, c := range f.chain(f.rootClus, 1<<16) {
			a.Meta = append(a.Meta, [2]int64{f.clusterOff(c), f.cluster})
		}
	}
	var fr runBuilder
	for c := uint32(2); c < f.clusters+2; c++ {
		if f.free(c) {
			fr.add(f.clusterOff(c), f.cluster)
		}
	}
	return a.finish(&fr), nil
}

// loadExFATBitmap sucht die Belegungsbitmap im Stammverzeichnis.
func (f *FAT) loadExFATBitmap() {
	dir := f.readDir(f.rootClus, false, 0)
	for i := 0; i+32 <= len(dir); i += 32 {
		e := dir[i : i+32]
		if e[0] == 0 {
			return
		}
		if e[0] == 0x81 {
			bc, bl := le32(e, 20), int64(le64(e, 24))
			if bl > 0 && bl < 512<<20 {
				f.bitmap = read(f.r, f.clusterOff(bc), int(bl))
			}
			return
		}
	}
}

// ---------- Bereichsrechnung ----------

// Merge sortiert Bereiche und fasst überlappende zusammen.
func Merge(rs [][2]int64) [][2]int64 {
	if len(rs) == 0 {
		return nil
	}
	s := append([][2]int64(nil), rs...)
	sort.Slice(s, func(i, j int) bool { return s[i][0] < s[j][0] })
	out := [][2]int64{s[0]}
	for _, r := range s[1:] {
		last := &out[len(out)-1]
		if r[0] <= last[0]+last[1] {
			if e := r[0] + r[1]; e > last[0]+last[1] {
				last[1] = e - last[0]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// Invert liefert die Lücken zwischen den Bereichen innerhalb [start, start+size).
func Invert(rs [][2]int64, start, size int64) [][2]int64 {
	var out [][2]int64
	pos := start
	for _, r := range Merge(rs) {
		if r[0] > pos {
			out = append(out, [2]int64{pos, r[0] - pos})
		}
		if e := r[0] + r[1]; e > pos {
			pos = e
		}
	}
	if end := start + size; pos < end {
		out = append(out, [2]int64{pos, end - pos})
	}
	return out
}
