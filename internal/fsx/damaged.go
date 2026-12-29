package fsx

import "sort"

// Damage ordnet unlesbare Stellen den Dateien eines Dateisystems zu.
type Damage struct {
	Files []string // Pfade vorhandener Dateien mit unlesbaren Stellen, sortiert
	Other int64    // unlesbare Bytes, die zu keiner Datei und nicht zum freien Platz gehören (Verwaltungsdaten)
}

// DamagedFiles liest das Dateisystem bei off und sucht die vorhandenen Dateien, die in bad liegen (absolute
// Bereiche, sortiert). Bekannt ist die Lage der Dateien bei NTFS, ext2/3/4, FAT und exFAT.
func DamagedFiles(r ReaderAt, off int64, bad [][2]int64) (*Damage, error) {
	a, err := AllocationAt(r, off)
	if err != nil {
		return nil, err
	}
	fs, err := OpenAny(r, off)
	if err != nil {
		return nil, err
	}
	files, err := fs.List(false, nil)
	if err != nil {
		return nil, err
	}
	known := append([][2]int64(nil), a.Free...)
	d := &Damage{}
	for _, f := range files {
		if f.Deleted || f.Dir {
			continue
		}
		hit := false
		for _, x := range fileRanges(fs, f) {
			if overlap(bad, x) > 0 {
				hit = true
				known = append(known, x)
			}
		}
		if hit {
			d.Files = append(d.Files, f.Path)
		}
	}
	sort.Strings(d.Files)
	known = Merge(known)
	for _, b := range bad {
		if s, e := maxI64(b[0], a.Start), minI64(b[0]+b[1], a.Start+a.Size); s < e {
			d.Other += e - s - overlap(known, [2]int64{s, e - s})
		}
	}
	return d, nil
}

// fileRanges liefert die Bytes einer Datei auf dem Laufwerk.
func fileRanges(fs Lister, f *FileEntry) (out [][2]int64) {
	var base, unit int64
	runs := f.Runs
	switch v := fs.(type) {
	case *NTFS:
		rs, _ := v.DataRanges(f)
		for _, x := range rs {
			out = append(out, [2]int64{x.Offset, x.Size})
		}
		return out
	case *Ext:
		base, unit = v.off, v.bs
	case *FAT:
		base, unit = v.dataOff-2*v.cluster, v.cluster
		if len(runs) == 0 && f.ID >= 2 && f.Size > 0 {
			runs = clusterRuns(v.chain(uint32(f.ID), int(v.clusters)))
		}
	}
	for _, x := range runs {
		if x.LCN >= 0 && x.Length > 0 && unit > 0 {
			out = append(out, [2]int64{base + x.LCN*unit, x.Length * unit})
		}
	}
	return out
}

// overlap zählt die Bytes von x, die in den sortierten Bereichen rs liegen.
func overlap(rs [][2]int64, x [2]int64) (n int64) {
	i := sort.Search(len(rs), func(i int) bool { return rs[i][0]+rs[i][1] > x[0] })
	for ; i < len(rs) && rs[i][0] < x[0]+x[1]; i++ {
		n += minI64(rs[i][0]+rs[i][1], x[0]+x[1]) - maxI64(rs[i][0], x[0])
	}
	return n
}
