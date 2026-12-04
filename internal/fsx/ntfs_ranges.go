package fsx

import "math"

// NTFSDataRange bezeichnet Bytes des unbenannten Datenstroms im gesamten Image.
type NTFSDataRange struct {
	Offset int64
	Size   int64
}

// DataRanges liefert die belegten Image-Bereiche einer Datei. Das zweite
// Ergebnis meldet, ob der unbenannte Datenstrom vollständig zugeordnet wurde.
// Bei residenten Daten enthält der erfolgreich gelesene MFT-Eintrag bereits
// die Nutzdaten. Sparse Runs verbrauchen logische Bytes ohne Platz im Image.
func (n *NTFS) DataRanges(f *FileEntry) ([]NTFSDataRange, bool) {
	if f.fs != n || f.Dir || !f.ntfsDataKnown || f.Size < 0 {
		return nil, false
	}
	if f.Resident != nil || f.Size == 0 {
		return nil, true
	}
	remaining := f.Size
	_, compressed := f.extra.(ntfsCompressed)
	var ranges []NTFSDataRange
	for _, run := range f.Runs {
		if remaining <= 0 {
			break
		}
		if run.LCN < -1 || run.Length <= 0 || run.Length > n.totalClust+1 || run.Length > math.MaxInt64/n.cluster {
			return ranges, false
		}
		size := run.Length * n.cluster
		if run.LCN >= 0 {
			if run.LCN > n.totalClust+1-run.Length || run.LCN > (math.MaxInt64-n.off-size)/n.cluster {
				return ranges, false
			}
			length := size
			if !compressed && size > remaining {
				length = remaining
			}
			ranges = append(ranges, NTFSDataRange{Offset: n.off + run.LCN*n.cluster, Size: length})
		}
		remaining -= size
	}
	return ranges, remaining <= 0
}
