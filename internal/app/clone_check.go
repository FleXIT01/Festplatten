package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// checkSource prüft vor der Rückfrage, was einen fertigen Klon unbrauchbar machen würde.
func (j *cloneJob) checkSource(inf *disk.Info) error {
	if inf != nil && len(inf.Mounts) > 0 {
		ui.Warn("Die Quelle ist gerade in Verwendung (%s). Was sich beim Klonen ändert, kann im Klon beschädigt sein. Sicherer: vorher auswerfen oder mit dem fpt-Live-Stick klonen.", strings.Join(inf.Mounts, ", "))
	}
	if !j.device || j.src.IsFile() || j.src.SectorSize() == j.dst.SectorSize() {
		return nil
	}
	// Die Tabelle zählt in Sektoren: Bei anderer Sektorgröße stünden alle Partitionen an der falschen Stelle.
	t, err := part.Read(j.src)
	if err != nil {
		return fmt.Errorf("Partitionstabelle der Quelle: %v", err)
	}
	if len(t.Partitions) == 0 {
		return nil
	}
	return fmt.Errorf("Die Quelle arbeitet mit %d-Byte-Sektoren, das Ziel mit %d. Ein 1:1-Klon wäre dort nicht lesbar. Nimm ein Ziel mit gleicher Sektorgröße oder kopiere die Dateien.",
		j.src.SectorSize(), j.dst.SectorSize())
}

const damageListed = 20 // so viele Dateien nennt der Bericht einzeln

// reportDamage nennt die Dateien, in denen unlesbare Stellen liegen. d ist die fertige Kopie: Die Quelle
// wird dafür nicht noch einmal gelesen. rescued: Es ist ein Rettungsabbild, daran soll nichts repariert werden.
func reportDamage(d disk.Device, bad [][2]int64, rescued bool) {
	if len(bad) == 0 {
		return
	}
	r := disk.NewAlignedReader(d)
	starts, index := []int64{0}, []int{0}
	if t, err := part.Read(d); err == nil && len(t.Partitions) > 0 {
		starts, index = nil, nil
		for _, p := range t.Partitions {
			starts = append(starts, int64(p.StartLBA)*int64(t.SectorSize))
			index = append(index, p.Index)
		}
	}
	var files []string
	var other int64
	known := false
	for i, off := range starts {
		dm, err := fsx.DamagedFiles(r, off, bad)
		if err != nil {
			continue // kein Dateisystem, dessen Belegung fpt kennt
		}
		known = true
		other += dm.Other
		for _, f := range dm.Files {
			if len(starts) > 1 {
				f = ui.Tf("Partition %d", index[i]) + ": " + f
			}
			files = append(files, f)
		}
	}
	switch {
	case !known:
		ui.Info("Welche Dateien betroffen sind, lässt sich bei diesem Dateisystem nicht feststellen.")
		return
	case len(files) > 0:
		ui.Warn("Beschädigte Dateien: %d", len(files))
		for i, f := range files {
			if i == damageListed {
				ui.Printf("    %s\n", ui.Tf("… und %d weitere", len(files)-i))
				break
			}
			ui.Printf("    %s\n", f)
		}
	case other == 0:
		ui.OK("Soweit erkennbar ist keine Datei betroffen – die Stellen liegen im freien Platz.")
	}
	switch {
	case other == 0:
	case rescued:
		ui.Warn("Auch Verwaltungsdaten des Dateisystems sind betroffen (%s). Hol zuerst die Dateien heraus und lass das Abbild nicht reparieren: chkdsk oder fsck können dabei Daten wegwerfen.", ui.SI(other))
	default:
		ui.Warn("Auch Verwaltungsdaten des Dateisystems sind betroffen (%s). Lass das Ziel vor dem Verwenden prüfen (Windows: chkdsk, Linux: fsck).", ui.SI(other))
	}
}
