package part

import (
	"encoding/binary"
	"fmt"
	"sort"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/ui"
)

// Candidate ist eine gefundene (verlorene) Partition.
type Candidate struct {
	Start  int64     `json:"start"`
	Size   int64     `json:"size"`
	FS     *fsx.Info `json:"filesystem"`
	Source string    `json:"source"`
	Score  int       `json:"score"`
}

// ScanOptions steuern die Suche.
type ScanOptions struct {
	Deep     bool  // jede Sektorgrenze prüfen (langsam, findet alles)
	Start    int64 // Bytes
	End      int64
	Progress *ui.Progress
	Stop     *int32
}

// Scan durchsucht ein Laufwerk nach Dateisystemen (wie TestDisk "Deeper Search").
func Scan(d disk.Device, o ScanOptions) ([]Candidate, error) {
	ss := int64(DetectSectorSize(d))
	end := d.Size()
	if o.End > 0 && o.End < end {
		end = o.End
	}
	const chunk = 8 << 20
	const overlap = 128 << 10
	buf := disk.AlignedBuf(chunk + overlap)
	found := map[int64]*Candidate{}
	add := func(c Candidate) {
		if c.Start < 0 || c.Start >= d.Size() || c.Size <= 0 {
			return
		}
		if old, ok := found[c.Start]; ok {
			old.Score += c.Score
			if old.FS.FromBackup && !c.FS.FromBackup {
				old.FS, old.Source = c.FS, c.Source
			}
			return
		}
		cc := c
		found[c.Start] = &cc
	}
	step := ss
	al1M := int64(1 << 20)
	isCand := func(off int64) bool {
		if o.Deep {
			return true
		}
		lba := off / ss
		// 1-MiB-, 4K- und alte CHS-Ausrichtung (Vielfache von 63 Sektoren)
		return off%al1M == 0 || lba%63 == 0 || off%4096 == 0
	}
	var errs int
	for base := o.Start / ss * ss; base < end; base += chunk {
		if o.Stop != nil && atomic.LoadInt32(o.Stop) != 0 {
			break
		}
		n := int64(chunk + overlap)
		if base+n > d.Size() {
			n = d.Size() - base
		}
		b := buf[:n]
		if err := disk.ReadFull(d, b, base); err != nil {
			// Lesefehler: sektorweise mit Nullen ersetzen
			for s := int64(0); s < n; s += ss {
				if disk.ReadFull(d, b[s:s+ss], base+s) != nil {
					for i := s; i < s+ss; i++ {
						b[i] = 0
					}
					errs++
				}
			}
		}
		lim := int64(chunk)
		if lim > n {
			lim = n
		}
		for rel := int64(0); rel < lim; rel += step {
			off := base + rel
			if off >= end {
				break
			}
			sec := b[rel:]
			if !isCand(off) {
				continue
			}
			// Bootsektor-basierte Systeme
			if len(sec) >= 512 && ((sec[510] == 0x55 && sec[511] == 0xAA) || string(sec[3:11]) == "EXFAT   " || string(sec[3:11]) == "-FVE-FS-") {
				if inf := fsx.ParseBoot(sec[:512]); inf != nil && inf.Size > 0 {
					c := Candidate{Start: off, Size: inf.Size, FS: inf, Source: "Bootsektor", Score: 2}
					add(c)
					switch inf.Type {
					case "NTFS":
						// Dies könnte die Sicherungskopie am Partitionsende sein
						bk := *inf
						bk.FromBackup = true
						add(Candidate{Start: off - inf.Size + ss, Size: inf.Size, FS: &bk, Source: "NTFS-Sicherungs-Bootsektor", Score: 1})
					case "FAT32":
						bps := int64(binary.LittleEndian.Uint16(sec[11:]))
						bk := *inf
						bk.FromBackup = true
						add(Candidate{Start: off - 6*bps, Size: inf.Size, FS: &bk, Source: "FAT32-Sicherungs-Bootsektor", Score: 1})
					}
				}
			}
			// ext2/3/4 (primärer Superblock bei +1024, Sicherungen am Blockanfang)
			if len(sec) >= 1024+0x160 {
				if sb := fsx.ParseExtAt(sec[1024:]); sb != nil && sb.GroupNr == 0 {
					sb.Info.Offset = off
					add(Candidate{Start: off, Size: sb.Info.Size, FS: sb.Info, Source: "ext-Superblock", Score: 2})
				}
			}
			if len(sec) >= 0x160 && off%1024 == 0 {
				if sb := fsx.ParseExtAt(sec); sb != nil && sb.GroupNr > 0 && sb.BlocksPerGroup > 0 {
					st := off - (sb.FirstDataBlock+sb.GroupNr*sb.BlocksPerGroup)*sb.BlockSize
					bk := *sb.Info
					bk.FromBackup = true
					add(Candidate{Start: st, Size: sb.Info.Size, FS: &bk, Source: fmt.Sprintf("ext-Sicherungs-Superblock (Gruppe %d)", sb.GroupNr), Score: 1})
				}
			}
			// weitere Signaturen über vollständige Erkennung (nur an 4K-Grenzen)
			if off%4096 == 0 && len(sec) >= 70<<10 {
				head := sec[:4]
				if string(head) == "XFSB" || string(head) == "LUKS" || string(head) == "hsqs" || string(sec[32:36]) == "NXSB" ||
					(len(sec) >= 1026 && (string(sec[1024:1026]) == "H+" || string(sec[1024:1026]) == "HX")) ||
					string(sec[4086:4096]) == "SWAPSPACE2" || string(sec[0x10040:0x10048]) == "_BHRfS_M" || string(sec[512:520]) == "LABELONE" {
					if inf := fsx.Detect(d, off); inf != nil {
						sz := inf.Size
						if sz == 0 {
							sz = -1
						}
						add(Candidate{Start: off, Size: sz, FS: inf, Source: "Signatur", Score: 2})
					}
				}
			}
		}
		if o.Progress != nil {
			o.Progress.Set(base + chunk - o.Start)
			o.Progress.SetExtra(fmt.Sprintf(" | Funde: %d", len(found)))
		}
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	var out []Candidate
	for _, c := range found {
		if c.Size < 0 {
			c.Size = 0
		}
		// Sicherungs-Funde nur, wenn am Startpunkt kein Widerspruch besteht und
		// dieselbe Partition nicht schon über ihren primären Bootsektor gefunden wurde
		if c.FS.FromBackup {
			if inf := fsx.Detect(d, c.Start); inf != nil && inf.Type != c.FS.Type {
				continue
			}
			dup := false
			for _, o := range found {
				if !o.FS.FromBackup && o.FS.Type == c.FS.Type && o.Size == c.Size && o.Start != c.Start &&
					o.Start < c.Start+c.Size && c.Start < o.Start+o.Size {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
		}
		if c.Start+c.Size > d.Size() {
			c.Score--
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	return out, nil
}

// SelectNonOverlapping wählt die plausibelsten, sich nicht überlappenden Funde.
func SelectNonOverlapping(cs []Candidate) []Candidate {
	sorted := make([]Candidate, len(cs))
	copy(sorted, cs)
	sort.SliceStable(sorted, func(a, b int) bool {
		if sorted[a].Score != sorted[b].Score {
			return sorted[a].Score > sorted[b].Score
		}
		return sorted[a].Size > sorted[b].Size
	})
	var chosen []Candidate
	for _, c := range sorted {
		if c.Size <= 0 || c.Score < 1 {
			continue
		}
		ok := true
		for _, x := range chosen {
			if c.Start < x.Start+x.Size && x.Start < c.Start+c.Size {
				ok = false
				break
			}
		}
		if ok {
			chosen = append(chosen, c)
		}
	}
	sort.Slice(chosen, func(a, b int) bool { return chosen[a].Start < chosen[b].Start })
	return chosen
}

// TypeForFS liefert passende Partitionstypen.
func TypeForFS(fs string) (gpt string, mbr byte) {
	switch fs {
	case "NTFS", "exFAT", "BitLocker", "ReFS":
		return "windows", 0x07
	case "FAT32":
		return "windows", 0x0C
	case "FAT16", "FAT12":
		return "windows", 0x0E
	case "Linux-Swap":
		return "swap", 0x82
	case "LVM2-PV":
		return "lvm", 0x8E
	case "Linux-RAID":
		return "raid", 0xFD
	case "HFS+", "HFSX":
		return "hfs", 0xAF
	case "APFS":
		return "apfs", 0xAF
	}
	return "linux", 0x83
}

// BuildFromCandidates erstellt eine neue Tabelle aus gewählten Funden.
func BuildFromCandidates(d disk.Device, kind string, cs []Candidate) (*Table, error) {
	t := NewTable(d, kind)
	ss := int64(t.SectorSize)
	for i, c := range cs {
		g, m := TypeForFS(c.FS.Type)
		p := Partition{Index: i + 1, StartLBA: uint64(c.Start / ss), EndLBA: uint64((c.Start+c.Size)/ss) - 1}
		if kind == "gpt" {
			tg, _ := GPTType(g)
			p.TypeGUID, p.GUID = tg, NewGUID()
			p.TypeName = GPTTypeName(tg)
			p.Name = c.FS.Label
		} else {
			p.Type = m
			p.TypeName = MBRTypeName(m)
			if i >= 3 && len(cs) > 4 {
				p.Logical = true
			}
		}
		t.Partitions = append(t.Partitions, p)
	}
	return t, nil
}
