package resize

import (
	"fmt"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/part"
)

// Assistenten: aus einer Absicht („C: vergrößern“, „Platz schaffen“) die einzelnen Wünsche ableiten.

func sorted(t *part.Table) []part.Partition {
	var ps []part.Partition
	for _, p := range t.Partitions {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
			continue
		}
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].StartLBA < ps[j].StartLBA })
	return ps
}

func fsOf(p part.Partition) string {
	if p.FS == nil {
		return ""
	}
	return p.FS.Type
}

// PickGrow wählt die Partition, die vergrößert werden soll: die größte, deren Dateisystem fpt
// vergrößern kann (bei Windows-Laufwerken ist das C:).
func PickGrow(t *part.Table) (int, error) {
	best, bestN := -1, uint64(0)
	for _, p := range sorted(t) {
		if FSCaps(fsOf(p)).Grow && p.Sectors() > bestN && !p.Logical {
			best, bestN = p.Index, p.Sectors()
		}
	}
	if best < 0 {
		return 0, fmt.Errorf("keine Partition gefunden, deren Dateisystem fpt vergrößern kann (NTFS, ext2/3/4, btrfs, XFS)")
	}
	return best, nil
}

// PickShrink wählt die Partition, die für neuen Platz verkleinert werden soll: die größte, die fpt
// verkleinern kann.
func PickShrink(t *part.Table) (int, error) {
	best, bestN := -1, uint64(0)
	for _, p := range sorted(t) {
		if FSCaps(fsOf(p)).Shrink && normFS(fsOf(p)) != "linux-swap" && p.Sectors() > bestN && !p.Logical {
			best, bestN = p.Index, p.Sectors()
		}
	}
	if best < 0 {
		return 0, fmt.Errorf("keine Partition gefunden, deren Dateisystem fpt verkleinern kann (NTFS, ext2/3/4, btrfs)")
	}
	return best, nil
}

// WantsGrowInto vergrößert Partition idx um den ganzen freien Platz hinter ihr: Partitionen, die
// zwischen ihr und dem freien Platz liegen (typisch die Windows-Wiederherstellungspartition), werden
// dafür ans Ende des Laufwerks geschoben – Reihenfolge und Größe bleiben.
func WantsGrowInto(t *part.Table, idx int) ([]Want, error) {
	ps := sorted(t)
	pos := -1
	for i, p := range ps {
		if p.Index == idx {
			pos = i
		}
	}
	if pos < 0 {
		return nil, fmt.Errorf("Partition %d gibt es nicht", idx)
	}
	align := uint64(part.Align) / uint64(t.SectorSize)
	end := t.LastUsable + 1 // erster Sektor hinter dem nutzbaren Bereich
	var wants []Want
	// von hinten nach vorn: jede folgende Partition so weit wie möglich nach hinten (ausgerichtet)
	for i := len(ps) - 1; i > pos; i-- {
		p := ps[i]
		start := (end - p.Sectors()) / align * align
		if start < p.StartLBA {
			start = p.StartLBA // nie nach vorn schieben
		}
		if start != p.StartLBA {
			if p.Logical {
				return nil, fmt.Errorf("Partition %d ist eine logische Partition (MBR) und müsste verschoben werden – vorher in GPT umwandeln", p.Index)
			}
			wants = append(wants, Want{Index: p.Index, Start: start})
		}
		end = start
	}
	p := ps[pos]
	if end <= p.EndLBA+1 {
		return nil, fmt.Errorf("hinter Partition %d ist kein freier Platz", idx)
	}
	n := (end - p.StartLBA)
	if (end-p.EndLBA-1)*uint64(t.SectorSize) < 16<<20 {
		return nil, fmt.Errorf("hinter Partition %d sind nur %s frei – das lohnt nicht", idx, humanBytes(int64(end-p.EndLBA-1)*int64(t.SectorSize)))
	}
	wants = append(wants, Want{Index: idx, Sectors: n})
	return wants, nil
}

// WantsMakeSpace verkleinert Partition idx um bytes, damit dahinter freier Platz entsteht.
func WantsMakeSpace(t *part.Table, idx int, bytes int64) ([]Want, error) {
	for _, p := range sorted(t) {
		if p.Index != idx {
			continue
		}
		ss := uint64(t.SectorSize)
		align := uint64(part.Align) / ss
		cut := (uint64(bytes) + ss - 1) / ss
		if cut >= p.Sectors() {
			return nil, fmt.Errorf("Partition %d ist nur %s groß", idx, humanBytes(int64(p.Sectors()*ss)))
		}
		n := p.Sectors() - cut
		// Ende so legen, dass der neue freie Bereich auf 1 MiB beginnt
		endNext := (p.StartLBA + n) / align * align
		if endNext <= p.StartLBA {
			return nil, fmt.Errorf("zu wenig übrig")
		}
		return []Want{{Index: idx, Sectors: endNext - p.StartLBA}}, nil
	}
	return nil, fmt.Errorf("Partition %d gibt es nicht", idx)
}

// Describe gibt die Partition in Worten an (für Assistenten).
func Describe(t *part.Table, idx int) string {
	for _, p := range t.Partitions {
		if p.Index == idx {
			var b []string
			if p.FS != nil {
				b = append(b, p.FS.Type)
				if p.FS.Label != "" {
					b = append(b, "„"+p.FS.Label+"“")
				}
			}
			b = append(b, humanBytes(int64(p.Sectors())*int64(t.SectorSize)))
			return fmt.Sprintf("Partition %d (%s)", idx, strings.Join(b, ", "))
		}
	}
	return fmt.Sprintf("Partition %d", idx)
}
