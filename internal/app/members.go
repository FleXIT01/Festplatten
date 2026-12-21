package app

import (
	"bytes"
	"os"
	"strings"
	"sync"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// extraMembers: zusätzliche Mitglieder (Images) für mehrteilige Dateisysteme,
// z. B. aus 'undelete --member' oder der Umgebungsvariablen FPT_MEMBERS.
var extraMembers []string

type memberCand struct {
	r   fsx.ReaderAt
	off int64
}

func (m memberCand) ReadAt(p []byte, off int64) (int, error) { return m.r.ReadAt(p, m.off+off) }

var memberOnce sync.Once
var memberList []memberCand

// collectMembers öffnet alle Kandidaten einmalig (Images, Laufwerke, Partitionen) nur lesend.
func collectMembers() []memberCand {
	memberOnce.Do(func() {
		paths := append([]string(nil), extraMembers...)
		for _, p := range strings.Split(os.Getenv("FPT_MEMBERS"), ",") {
			if p = strings.TrimSpace(p); p != "" {
				paths = append(paths, p)
			}
		}
		if list, err := disk.List(); err == nil {
			for _, d := range list {
				paths = append(paths, d.Path)
			}
		}
		seen := map[string]bool{}
		for _, p := range paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			d, err := disk.Open(p, disk.OpenOptions{})
			if err != nil {
				continue
			}
			r := disk.NewAlignedReader(d)
			memberList = append(memberList, memberCand{r, 0})
			if t, err := part.Read(d); err == nil {
				for _, pt := range t.Partitions {
					memberList = append(memberList, memberCand{r, int64(pt.StartLBA) * int64(t.SectorSize)})
				}
			}
		}
	})
	return memberList
}

func init() {
	fsx.BtrfsMembers = func(fsid []byte) []fsx.ReaderAt {
		var out []fsx.ReaderAt
		sb := make([]byte, 4096)
		for _, m := range collectMembers() {
			if n, _ := m.ReadAt(sb, 0x10000); n == len(sb) && string(sb[0x40:0x48]) == "_BHRfS_M" && bytes.Equal(sb[0x20:0x30], fsid) {
				out = append(out, m)
			}
		}
		return out
	}
	fsx.APFSFusionMembers = func() []fsx.ReaderAt {
		var out []fsx.ReaderAt
		for _, m := range collectMembers() {
			out = append(out, m)
		}
		return out
	}
	fsx.ZFSMembers = func(guid uint64) []fsx.ReaderAt {
		var out []fsx.ReaderAt
		for _, m := range collectMembers() {
			if fsx.ZFSPoolGUID(m) == guid {
				out = append(out, m)
			}
		}
		return out
	}
}
