package carve

import (
	"encoding/binary"
	"sort"
)

// Clustergeometrie der Dateisysteme auf dem Datenträger: Bruchstücke einer Datei beginnen
// immer an einem Clusterbeginn. Gelesen wird nur der Bootsektor bzw. Superblock (FAT12/16/32,
// exFAT, NTFS, ext2/3/4) – auf dem ganzen Laufwerk (MBR/GPT) oder direkt am Anfang.

type fsGeom struct {
	start, end int64 // Bereich der Partition
	cluster    int64
	heap       int64 // Lage eines Clusterbeginns
	name       string
}

type fsGeoms []fsGeom

// opts liefert die Suchvorgaben für eine Datei, die bei disk0 beginnt.
func (g fsGeoms) opts(disk0, window int64) fragOpts {
	o := fragOpts{Window: window}
	for _, x := range g {
		if disk0 >= x.start && disk0 < x.end && x.cluster >= fragBlock && x.cluster <= 1<<26 {
			// Die Datei muss selbst auf einem Clusterbeginn liegen, sonst passt die Geometrie nicht.
			if ((disk0-x.heap)%x.cluster+x.cluster)%x.cluster == 0 {
				o.Cluster, o.Heap = x.cluster, x.heap
			}
			break
		}
	}
	return o
}

// readGeometry erkennt Partitionen und deren Dateisysteme.
func readGeometry(r Reader, size int64) fsGeoms {
	var out fsGeoms
	if g, ok := bootGeom(r, 0, size); ok {
		return append(out, g)
	}
	mbr := rd(r, 0, 512)
	if len(mbr) < 512 || mbr[510] != 0x55 || mbr[511] != 0xAA {
		return nil
	}
	var parts [][2]int64
	gpt := false
	for i := 0; i < 4; i++ {
		e := mbr[446+16*i:]
		if e[4] == 0xEE {
			gpt = true
		}
		if e[4] != 0 && e[4] != 0xEE {
			lba, n := int64(binary.LittleEndian.Uint32(e[8:])), int64(binary.LittleEndian.Uint32(e[12:]))
			parts = append(parts, [2]int64{lba * 512, (lba + n) * 512})
		}
	}
	if gpt {
		parts = nil
		for _, ss := range []int64{512, 4096} {
			h := rd(r, ss, 92)
			if len(h) < 92 || string(h[:8]) != "EFI PART" {
				continue
			}
			lba, n, es := int64(binary.LittleEndian.Uint64(h[72:])), int64(binary.LittleEndian.Uint32(h[80:])), int64(binary.LittleEndian.Uint32(h[84:]))
			if n > 1024 || es < 128 || es > 1024 {
				break
			}
			tab := rd(r, lba*ss, int(n*es))
			for i := int64(0); (i+1)*es <= int64(len(tab)); i++ {
				e := tab[i*es:]
				first, last := int64(binary.LittleEndian.Uint64(e[32:])), int64(binary.LittleEndian.Uint64(e[40:]))
				if first > 0 && last >= first {
					parts = append(parts, [2]int64{first * ss, (last + 1) * ss})
				}
			}
			break
		}
	}
	for _, p := range parts {
		if p[0] <= 0 || p[0] >= size {
			continue
		}
		if g, ok := bootGeom(r, p[0], p[1]); ok {
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// bootGeom liest Bootsektor/Superblock eines Dateisystems bei start.
func bootGeom(r Reader, start, end int64) (fsGeom, bool) {
	b := rd(r, start, 512)
	if len(b) < 512 {
		return fsGeom{}, false
	}
	g := fsGeom{start: start, end: end, heap: start}
	switch {
	case string(b[3:11]) == "EXFAT   ":
		bps, spc := int64(1)<<b[108], int64(1)<<b[109]
		g.cluster, g.heap, g.name = bps*spc, start+int64(binary.LittleEndian.Uint32(b[88:]))*bps, "exFAT"
		return g, b[108] >= 9 && b[108] <= 12 && b[109] <= 25
	case string(b[3:11]) == "NTFS    ":
		bps := int64(binary.LittleEndian.Uint16(b[11:]))
		spc := int64(b[13])
		if spc > 0x80 {
			spc = 1 << (256 - spc)
		}
		g.cluster, g.name = bps*spc, "NTFS"
		return g, bps >= 512 && bps <= 4096 && spc > 0
	case b[510] == 0x55 && b[511] == 0xAA && (string(b[54:59]) == "FAT12" || string(b[54:59]) == "FAT16" || string(b[82:87]) == "FAT32"):
		bps := int64(binary.LittleEndian.Uint16(b[11:]))
		spc := int64(b[13])
		res := int64(binary.LittleEndian.Uint16(b[14:]))
		nf := int64(b[16])
		root := int64(binary.LittleEndian.Uint16(b[17:]))
		fsz := int64(binary.LittleEndian.Uint16(b[22:]))
		if fsz == 0 {
			fsz = int64(binary.LittleEndian.Uint32(b[36:]))
		}
		if bps < 512 || bps > 4096 || spc == 0 || nf == 0 || fsz == 0 {
			return fsGeom{}, false
		}
		rootSec := (root*32 + bps - 1) / bps
		g.cluster, g.heap, g.name = bps*spc, start+(res+nf*fsz+rootSec)*bps, "FAT"
		return g, true
	}
	sb := rd(r, start+1024, 64)
	if len(sb) >= 64 && binary.LittleEndian.Uint16(sb[56:]) == 0xEF53 {
		g.cluster, g.name = 1024<<binary.LittleEndian.Uint32(sb[24:]), "ext"
		return g, g.cluster <= 65536
	}
	return fsGeom{}, false
}
