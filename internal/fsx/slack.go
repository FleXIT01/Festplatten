package fsx

import (
	"context"
	"errors"
	"strings"
)

// Datei-Slack: Ein Dateisystem vergibt Speicher nur in ganzen Clustern. Hinter dem Ende einer Datei
// bleibt der Rest ihres letzten Clusters ungenutzt – und enthält oft noch, was vorher dort stand:
// Bruchstücke gelöschter Dateien, auch wenn diese längst überschrieben sind und weder undelete noch
// Carving sie finden. Slack bleibt erhalten, solange die Datei besteht.

// SlackArea ist der ungenutzte Rest des letzten Clusters einer vorhandenen Datei.
type SlackArea struct {
	Path     string
	FileSize int64
	Off      int64 // absolut im Leser des Dateisystems
	Len      int64
}

// SlackResult fasst die Slack-Bereiche eines Dateisystems zusammen.
type SlackResult struct {
	FS      string
	Unit    int64 // Clustergröße
	Files   int   // vorhandene Dateien mit Daten außerhalb des Verwaltungseintrags
	Skipped int   // Dateien, deren letzter Cluster nicht sicher bestimmbar ist (komprimiert, sparse, Lücken)
	Areas   []SlackArea
}

// Slack ermittelt die Slack-Bereiche aller vorhandenen Dateien (NTFS, FAT12/16/32, exFAT, ext2/3/4).
// Gelöschte Dateien zählen nicht: ihr letzter Cluster gehört womöglich schon einer anderen Datei.
func Slack(ctx context.Context, l Lister) (*SlackResult, error) {
	switch fs := l.(type) {
	case *NTFS:
		files, err := fs.ListExisting(ctx)
		if err != nil {
			return nil, err
		}
		res := &SlackResult{FS: "NTFS", Unit: fs.cluster}
		for _, f := range files {
			if !slackCandidate(f) || len(f.Runs) == 0 {
				continue
			}
			res.Files++
			if strings.HasPrefix(f.Note, "NTFS-komprimiert") || f.extra != nil {
				res.Skipped++
				continue
			}
			lcn, ok := runCluster(f.Runs, (f.Size-1)/fs.cluster)
			if !ok {
				res.Skipped++
				continue
			}
			res.add(f, fs.off+lcn*fs.cluster)
		}
		return res, nil
	case *FAT:
		files, err := fs.List(false, nil)
		if err != nil {
			return nil, err
		}
		res := &SlackResult{FS: fs.kind, Unit: fs.cluster}
		for _, f := range files {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !slackCandidate(f) {
				continue
			}
			res.Files++
			idx := (f.Size - 1) / fs.cluster
			var c uint32
			if fs.kind == "exFAT" && len(f.Runs) > 0 { // zusammenhängend gespeichert (ohne FAT-Kette)
				c = uint32(f.Runs[0].LCN) + uint32(idx)
			} else {
				ch := fs.chain(uint32(f.ID), int(idx)+1)
				if int64(len(ch)) <= idx {
					res.Skipped++
					continue
				}
				c = ch[idx]
			}
			if c < 2 || c >= fs.clusters+2 {
				res.Skipped++
				continue
			}
			res.add(f, fs.clusterOff(c))
		}
		return res, nil
	case *Ext:
		files, err := fs.List(false, nil)
		if err != nil {
			return nil, err
		}
		res := &SlackResult{FS: fs.kind, Unit: fs.bs}
		for _, f := range files {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !slackCandidate(f) || len(f.Runs) == 0 { // ohne Blöcke: Inline-Daten im Inode
				continue
			}
			res.Files++
			// Extents tragen keine logische Lage mehr: nur Dateien ohne Lücken und ohne
			// Vorbelegung sind eindeutig (Blockzahl passt genau zur Größe).
			var total int64
			for _, r := range f.Runs {
				total += r.Length
			}
			if total != (f.Size+fs.bs-1)/fs.bs {
				res.Skipped++
				continue
			}
			blk, ok := runCluster(f.Runs, (f.Size-1)/fs.bs)
			if !ok {
				res.Skipped++
				continue
			}
			res.add(f, fs.off+blk*fs.bs)
		}
		return res, nil
	}
	return nil, errors.New("Slack nur für NTFS, FAT, exFAT und ext2/3/4")
}

func slackCandidate(f *FileEntry) bool {
	return !f.Dir && f.Size > 0 && f.Resident == nil && !f.Deleted &&
		!strings.HasPrefix(f.Note, "Verknüpfung") && f.Note != "EFS-verschlüsselt"
}

// runCluster liefert den Cluster mit der laufenden Nummer idx (sparse → false).
func runCluster(runs []Run, idx int64) (int64, bool) {
	for _, r := range runs {
		if r.Length <= 0 {
			return 0, false
		}
		if idx < r.Length {
			if r.LCN < 0 {
				return 0, false
			}
			return r.LCN + idx, true
		}
		idx -= r.Length
	}
	return 0, false
}

func (res *SlackResult) add(f *FileEntry, clusterOff int64) {
	tail := f.Size % res.Unit
	if tail == 0 {
		return // Datei füllt den letzten Cluster ganz
	}
	res.Areas = append(res.Areas, SlackArea{Path: f.Path, FileSize: f.Size, Off: clusterOff + tail, Len: res.Unit - tail})
}
