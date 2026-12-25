package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// Abbruch ganz am Ende: Alles ist verschlüsselt und der neue Kopf steht schon auf dem Laufwerk. Die Kennung ist damit weg,
// und es sieht aus wie jedes andere verschlüsselte Laufwerk.

// partTarget ist das Fenster auf eine Partition.
func partTarget(d disk.Device, inf *disk.Info, target string, p part.Partition, sector int64) *keepTarget {
	off := int64(p.StartLBA) * sector
	w := &keepTarget{d: disk.Window(d, off, int64(p.Sectors())*sector), off: off,
		path: fmt.Sprintf("%s (Partition %d)", target, p.Index), open: target, info: inf}
	if inf != nil {
		for _, pi := range inf.Partitions {
			if pi.Start == off && pi.Path != "" {
				w.path, w.open = pi.Path, pi.Path
			}
		}
	}
	return w
}

// candidates: das Laufwerk selbst und seine Partitionen, mit --part nur diese.
func (k *keepJob) candidates(d disk.Device, inf *disk.Info, target string) (list []*keepTarget) {
	if k.part == 0 {
		list = append(list, &keepTarget{d: d, path: target, open: target, info: inf})
	}
	if t, err := part.Read(d); err == nil {
		for _, p := range t.Partitions {
			if k.part == 0 || p.Index == k.part {
				list = append(list, partTarget(d, inf, target, p, int64(t.SectorSize)))
			}
		}
	}
	return list
}

// converted sucht ein Ziel, bei dem nur noch die Gegenprobe fehlt. Das Journal dazu liegt noch da.
func (k *keepJob) converted(d disk.Device, inf *disk.Info, target, dir string) *keepTarget {
	for _, w := range k.candidates(d, inf, target) {
		if i := fsx.Detect(w.d, 0); fde.InPlaceMarker(w.d, 0) != "" || i != nil && (keepFS(i.Type) || isTable(i.Type)) {
			continue
		}
		if _, st, err := findKeepJournal(w, dir); err == nil && st.Phase >= 3 {
			return w
		}
	}
	return nil
}

// encrypted sucht ein fertig verschlüsseltes Ziel. VeraCrypt ist ohne Kennwort nicht zu erkennen.
func (k *keepJob) encrypted(d disk.Device, inf *disk.Info, target string) *keepTarget {
	for _, w := range k.candidates(d, inf, target) {
		if i := fsx.Detect(w.d, 0); i != nil && fde.InPlaceMarker(w.d, 0) == "" && (strings.HasPrefix(i.Type, "LUKS") || i.Type == "BitLocker") {
			return w
		}
	}
	return nil
}
