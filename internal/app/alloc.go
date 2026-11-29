package app

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/ui"
)

// fsAllocations ermittelt die Belegung aller unterstützten Dateisysteme auf d (je Partition bzw.
// ganzes Laufwerk). Nicht unterstützte Partitionen werden genannt und später vollständig kopiert.
func fsAllocations(d disk.Device) (allocs []*fsx.Allocation, other []string) {
	r := disk.NewAlignedReader(d)
	clamp := func(a *fsx.Allocation, start, size int64) {
		var keep [][2]int64
		for _, f := range a.Free {
			s, e := f[0], f[0]+f[1]
			if s < start {
				s = start
			}
			if e > start+size {
				e = start + size
			}
			if s < e {
				keep = append(keep, [2]int64{s, e - s})
			}
		}
		a.Free = keep
	}
	if t, err := part.Read(d); err == nil && len(t.Partitions) > 0 {
		for _, p := range t.Partitions {
			if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
				continue
			}
			start, size := int64(p.StartLBA)*int64(t.SectorSize), int64(p.Sectors())*int64(t.SectorSize)
			a, err := fsx.AllocationAt(r, start)
			if err != nil {
				name := "?"
				if p.FS != nil {
					name = p.FS.Type
				}
				other = append(other, fmt.Sprintf("Partition %d (%s)", p.Index, name))
				continue
			}
			clamp(a, start, size)
			allocs = append(allocs, a)
		}
		return
	}
	if a, err := fsx.AllocationAt(r, 0); err == nil {
		clamp(a, 0, d.Size())
		allocs = append(allocs, a)
	} else {
		other = append(other, "ganzes Laufwerk")
	}
	return
}

// usedOnly liefert die freien Bereiche (für --used-only) und meldet die Belegung.
func usedOnly(d disk.Device) [][2]int64 {
	allocs, other := fsAllocations(d)
	var free [][2]int64
	for _, a := range allocs {
		var f int64
		for _, r := range a.Free {
			f += r[1]
		}
		ui.Info("%s bei %s: %s von %s belegt – %s frei, wird nicht gelesen", a.FS, ui.SI(a.Start), ui.SI(a.UsedBytes), ui.SI(a.Size), ui.SI(f))
		free = append(free, a.Free...)
	}
	for _, o := range other {
		ui.Info("%s: Belegung unbekannt – wird vollständig kopiert", o)
	}
	if len(allocs) == 0 {
		ui.Warn("kein Dateisystem mit bekannter Belegung (NTFS, ext2/3/4, FAT, exFAT) – alles wird kopiert")
	}
	return fsx.Merge(free)
}

// fsPriority liefert die Vorrangbereiche für die Rettung: Metadaten, dann belegte Daten.
func fsPriority(d disk.Device) []rescue.PriorityArea {
	allocs, other := fsAllocations(d)
	var meta, used [][2]int64
	for _, a := range allocs {
		meta = append(meta, a.Meta...)
		used = append(used, fsx.Invert(a.Free, a.Start, a.Size)...)
		ui.Info("%s bei %s: zuerst Metadaten, dann %s belegte Daten, freier Bereich zuletzt", a.FS, ui.SI(a.Start), ui.SI(a.UsedBytes))
	}
	for _, o := range other {
		ui.Info("%s: Belegung unbekannt – normale Reihenfolge", o)
	}
	if len(allocs) == 0 {
		ui.Warn("kein Dateisystem mit bekannter Belegung lesbar – normale Reihenfolge")
		return nil
	}
	// Partitionstabelle und Startbereich gehören zu den Metadaten
	meta = append(meta, [2]int64{0, 1 << 20})
	return []rescue.PriorityArea{{Name: "Dateisystem-Metadaten", Ranges: fsx.Merge(meta)}, {Name: "belegte Daten", Ranges: fsx.Merge(used)}}
}
