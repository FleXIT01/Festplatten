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
	// Estimated: Die Größe steht nicht im Kopf (LUKS, LVM), sie reicht bis zum nächsten Fund.
	Estimated bool `json:"size_estimated,omitempty"`
}

// ScanOptions steuern die Suche.
type ScanOptions struct {
	Deep     bool  // jede Sektorgrenze prüfen (langsam, findet alles)
	Start    int64 // Bytes
	End      int64
	Progress *ui.Progress
	Stop     *int32
}

// Scan durchsucht ein Laufwerk nach Dateisystemen (wie TestDisk "Deeper Search"). Angehalten liefert es, was bis
// dahin gefunden wurde.
func Scan(d disk.Device, o ScanOptions) ([]Candidate, error) {
	s := &scanner{d: d, o: o, ss: int64(DetectSectorSize(d)), found: map[int64]*Candidate{}}
	end := d.Size()
	if o.End > 0 && o.End < end {
		end = o.End
	}
	buf := disk.AlignedBuf(scanChunk + scanOverlap)
	for base := o.Start / s.ss * s.ss; base < end && !s.stopped(); base += scanChunk {
		n := int64(scanChunk + scanOverlap)
		if base+n > d.Size() {
			n = d.Size() - base
		}
		s.read(buf[:n], base)
		for rel := int64(0); rel < scanChunk && rel < n && base+rel < end; rel += s.ss {
			if off := base + rel; o.Deep || s.aligned(off) {
				s.boot(buf[rel:n], off)
				s.ext(buf[rel:n], off)
				s.signature(buf[rel:n], off)
			}
		}
		if o.Progress != nil {
			o.Progress.Set(base + scanChunk - o.Start)
			o.Progress.SetExtra(fmt.Sprintf(" | Funde: %d", len(s.found)))
		}
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	return s.result(), nil
}

const (
	scanChunk   = 8 << 20
	scanOverlap = 128 << 10
	sizeUnknown = -1
)

type scanner struct {
	d     disk.Device
	o     ScanOptions
	ss    int64
	found map[int64]*Candidate
}

func (s *scanner) stopped() bool { return s.o.Stop != nil && atomic.LoadInt32(s.o.Stop) != 0 }

// aligned: 1-MiB-, 4K- und alte CHS-Ausrichtung (Vielfache von 63 Sektoren).
func (s *scanner) aligned(off int64) bool { return off%4096 == 0 || off/s.ss%63 == 0 }

func (s *scanner) add(c Candidate) {
	if c.Start < 0 || c.Start >= s.d.Size() || c.Size < sizeUnknown || c.Size == 0 {
		return
	}
	if old, ok := s.found[c.Start]; ok {
		old.Score += c.Score
		if old.FS.FromBackup && !c.FS.FromBackup {
			old.FS, old.Source = c.FS, c.Source
		}
		return
	}
	s.found[c.Start] = &c
}

// read liest ab base. Unlesbares wird zu Nullen; erst in 64-KiB-Stücken gesucht, damit ein paar defekte Sektoren
// nicht 8 MB lang jeden Sektor einzeln kosten.
func (s *scanner) read(b []byte, base int64) {
	if disk.ReadFull(s.d, b, base) == nil {
		return
	}
	const part = 64 << 10
	for i := int64(0); i < int64(len(b)); i += part {
		p := b[i:]
		if len(p) > part {
			p = p[:part]
		}
		if !s.stopped() && disk.ReadFull(s.d, p, base+i) == nil {
			continue
		}
		for j := int64(0); j < int64(len(p)); j += s.ss {
			q := p[j:]
			if int64(len(q)) > s.ss {
				q = q[:s.ss]
			}
			if s.stopped() || disk.ReadFull(s.d, q, base+i+j) != nil {
				for x := range q {
					q[x] = 0
				}
			}
		}
	}
}

// boot: Systeme mit Bootsektor, samt Sicherungskopien.
func (s *scanner) boot(sec []byte, off int64) {
	if len(sec) < 512 || !(sec[510] == 0x55 && sec[511] == 0xAA || string(sec[3:11]) == "EXFAT   " || string(sec[3:11]) == "-FVE-FS-" || string(sec[3:7]) == "ReFS") {
		return
	}
	inf := fsx.ParseBoot(sec[:512])
	if inf == nil {
		return
	}
	if inf.Size <= 0 {
		if inf.Encrypted {
			s.add(Candidate{Start: off, Size: sizeUnknown, FS: inf, Source: "Bootsektor", Score: 2})
		}
		return
	}
	s.add(Candidate{Start: off, Size: inf.Size, FS: inf, Source: "Bootsektor", Score: 2})
	bk := *inf
	bk.FromBackup = true
	switch inf.Type {
	case "NTFS": // könnte die Sicherungskopie am Partitionsende sein
		s.add(Candidate{Start: off - inf.Size + s.ss, Size: inf.Size, FS: &bk, Source: "NTFS-Sicherungs-Bootsektor", Score: 1})
	case "FAT32":
		s.add(Candidate{Start: off - 6*int64(binary.LittleEndian.Uint16(sec[11:])), Size: inf.Size, FS: &bk, Source: "FAT32-Sicherungs-Bootsektor", Score: 1})
	}
}

// ext: ext2/3/4 (primärer Superblock bei +1024, Sicherungen am Blockanfang).
func (s *scanner) ext(sec []byte, off int64) {
	if len(sec) >= 1024+0x160 {
		if sb := fsx.ParseExtAt(sec[1024:]); sb != nil && sb.GroupNr == 0 {
			sb.Info.Offset = off
			s.add(Candidate{Start: off, Size: sb.Info.Size, FS: sb.Info, Source: "ext-Superblock", Score: 2})
		}
	}
	if len(sec) >= 0x160 && off%1024 == 0 {
		if sb := fsx.ParseExtAt(sec); sb != nil && sb.GroupNr > 0 && sb.BlocksPerGroup > 0 {
			st := off - (sb.FirstDataBlock+sb.GroupNr*sb.BlocksPerGroup)*sb.BlockSize
			bk := *sb.Info
			bk.FromBackup = true
			s.add(Candidate{Start: st, Size: sb.Info.Size, FS: &bk, Source: fmt.Sprintf("ext-Sicherungs-Superblock (Gruppe %d)", sb.GroupNr), Score: 1})
		}
	}
}

// scanMagics: Kennungen, bei denen sich die vollständige Erkennung lohnt.
var scanMagics = []struct {
	off int
	sig string
}{
	{0, "XFSB"}, {0, "LUKS"}, {0, "hsqs"}, {32, "NXSB"}, {512, "LABELONE"}, {1024, "H+"}, {1024, "HX"},
	{1024, "\x10\x20\xf5\xf2"}, {4086, "SWAPSPACE2"}, {0x10040, "_BHRfS_M"},
}

func (s *scanner) signature(sec []byte, off int64) {
	if off%4096 != 0 || len(sec) < 70<<10 {
		return
	}
	for _, m := range scanMagics {
		if string(sec[m.off:m.off+len(m.sig)]) != m.sig {
			continue
		}
		if inf := fsx.Detect(s.d, off); inf != nil && inf.Size >= 0 {
			c := Candidate{Start: off, Size: inf.Size, FS: inf, Source: "Signatur", Score: 2}
			if c.Size == 0 {
				c.Size = sizeUnknown
			}
			s.add(c)
		}
		return
	}
}

func (s *scanner) result() []Candidate {
	var out []Candidate
	for _, c := range s.found {
		if c.FS.FromBackup && s.contradicted(c) {
			continue
		}
		if c.Start+c.Size > s.d.Size() {
			c.Score--
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Start < out[b].Start })
	// LUKS und LVM verraten ihre Größe nicht: bis zum nächsten Fund, sonst bis zum Ende. Zu groß schadet dort nicht.
	next := (s.d.Size() - 1<<20) >> 20 << 20 // am Ende liegt die Sicherung der GPT
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Size == sizeUnknown {
			out[i].Size, out[i].Estimated = 0, true
			if next > out[i].Start {
				out[i].Size = next - out[i].Start
			}
		}
		if !out[i].FS.FromBackup {
			next = out[i].Start
		}
	}
	return out
}

// contradicted: Eine Sicherungskopie zählt nur, wenn am Anfang der Partition nichts anderes liegt und dieselbe
// Partition nicht schon über ihren eigenen Bootsektor gefunden wurde.
func (s *scanner) contradicted(c *Candidate) bool {
	if inf := fsx.Detect(s.d, c.Start); inf != nil && inf.Type != c.FS.Type {
		return true
	}
	for _, o := range s.found {
		if !o.FS.FromBackup && o.FS.Type == c.FS.Type && o.Size == c.Size && o.Start != c.Start &&
			o.Start < c.Start+c.Size && c.Start < o.Start+o.Size {
			return true
		}
	}
	return false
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
