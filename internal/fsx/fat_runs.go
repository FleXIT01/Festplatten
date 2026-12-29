package fsx

import (
	"sort"
	"time"
)

// Wo die Cluster gelöschter Dateien liegen. Beim Löschen nullt FAT die Kette; der Eintrag kennt nur noch Anfang und
// Größe. exFAT gibt meist nur die Belegung frei, dort steht die Kette oft noch.

const noteKeptChain = "zerstückelt, Kette noch vorhanden"

// keptChain übernimmt die Kette einer gelöschten exFAT-Datei, wenn sie noch vollständig ist.
func (f *FAT) keptChain(fe *FileEntry) bool {
	n := (fe.Size + f.cluster - 1) / f.cluster
	if n < 2 || n > int64(f.clusters) {
		return false
	}
	ch := f.chain(uint32(fe.ID), int(n)+1)
	if int64(len(ch)) != n || f.next(ch[n-1]) != 0xFFFFFFFF {
		return false
	}
	fe.Runs = clusterRuns(ch)
	fe.Chance = f.runsChance(fe.Runs)
	fe.Note = noteKeptChain
	return true
}

func clusterRuns(ch []uint32) (runs []Run) {
	for _, c := range ch {
		if n := len(runs); n > 0 && runs[n-1].LCN+runs[n-1].Length == int64(c) {
			runs[n-1].Length++
			continue
		}
		runs = append(runs, Run{LCN: int64(c), Length: 1})
	}
	return runs
}

func (f *FAT) runsChance(runs []Run) string {
	used, total := int64(0), int64(0)
	for _, r := range runs {
		for c := r.LCN; c < r.LCN+r.Length; c++ {
			total++
			if !f.free(uint32(c)) {
				used++
			}
		}
	}
	switch used {
	case 0:
		return "gut"
	case total:
		return "überschrieben"
	}
	return "teilweise überschrieben"
}

// extentOwner: ein belegtes Stück und seit wann es diese Datei gibt.
type extentOwner struct {
	from, to int64 // Cluster, to ausschließlich
	since    time.Time
}

// aroundOlder verbessert die Lage gelöschter Dateien. Liegt in ihrem Bereich eine Datei, die es beim Anlegen schon gab,
// wurde sie nicht überschrieben, sondern um diese herum geschrieben: Das Stück gehört nicht dazu, dahinter geht es
// weiter. Danach fallen vorhandene Dateien weg, wenn nur gelöschte gefragt sind.
func (f *FAT) aroundOlder(all []*FileEntry, deletedOnly bool) []*FileEntry {
	var owners []extentOwner
	loaded := false
	out := all[:0:0]
	for _, fe := range all {
		if !fe.Deleted {
			if !deletedOnly {
				out = append(out, fe)
			}
			continue
		}
		out = append(out, fe)
		if fe.Dir || fe.Chance != "teilweise überschrieben" || fe.Note == noteKeptChain || fe.Created.IsZero() || f.kind == "exFAT" && fe.Note == "" {
			continue
		}
		if !loaded {
			owners, loaded = f.owners(all), true
		}
		f.skipOlder(fe, owners)
	}
	return out
}

func (f *FAT) owners(all []*FileEntry) (o []extentOwner) {
	for _, fe := range all {
		if fe.Deleted || fe.ID < 2 {
			continue
		}
		runs := fe.Runs
		if len(runs) == 0 {
			runs = clusterRuns(f.chain(uint32(fe.ID), int(f.clusters)))
		}
		for _, r := range runs {
			o = append(o, extentOwner{r.LCN, r.LCN + r.Length, fe.Created})
		}
	}
	sort.Slice(o, func(a, b int) bool { return o[a].from < o[b].from })
	return o
}

func (f *FAT) skipOlder(fe *FileEntry, owners []extentOwner) {
	need := (fe.Size + f.cluster - 1) / f.cluster
	end := int64(f.clusters) + 2
	var runs []Run
	skipped := false
	i := sort.Search(len(owners), func(k int) bool { return owners[k].to > int64(fe.ID) })
	for c := int64(fe.ID); need > 0 && c < end; {
		for i < len(owners) && owners[i].to <= c {
			i++
		}
		stop := end
		if i < len(owners) {
			o := owners[i]
			if o.from <= c && !o.since.IsZero() && o.since.Before(fe.Created) {
				c, skipped = o.to, true
				continue
			}
			if stop = o.from; o.from <= c {
				stop = o.to
			}
		}
		n := minI64(need, stop-c)
		if k := len(runs); k > 0 && runs[k-1].LCN+runs[k-1].Length == c {
			runs[k-1].Length += n
		} else {
			runs = append(runs, Run{LCN: c, Length: n})
		}
		c += n
		need -= n
	}
	if !skipped || need > 0 || len(runs) == 0 || runs[0].LCN != int64(fe.ID) {
		return
	}
	fe.Runs = runs
	fe.Chance = f.runsChance(runs)
	fe.Note = "zerstückelt, ältere Dateien dazwischen ausgelassen"
}
