package app

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/rescue"
)

type imageSectorSize struct {
	disk.Device
	sector int
}

func (d imageSectorSize) SectorSize() int { return d.sector }

func validImageSectorSize(n int) bool {
	return n == 512 || n == 1024 || n == 2048 || n == 4096
}

func openRescueImage(report *rescueJobReport) (disk.Device, error) {
	if report == nil {
		return nil, fmt.Errorf("Für diesen Auftrag ist kein Ziel-Image verfügbar")
	}
	st, err := os.Stat(report.Target)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("Für diesen Auftrag ist kein Ziel-Image verfügbar")
	}
	if report.TargetID != "" && identity(report.Target) != report.TargetID {
		return nil, fmt.Errorf("Das Ziel-Image wurde seit der Rettung ersetzt")
	}
	d, err := disk.OpenRaw(report.Target, disk.OpenOptions{})
	if err != nil {
		return nil, err
	}
	if validImageSectorSize(report.SectorSize) {
		return imageSectorSize{Device: d, sector: report.SectorSize}, nil
	}
	return d, nil
}

func (s *guiServer) rescueImage(w http.ResponseWriter, r *http.Request) {
	_, report := s.completedRescue(r)
	d, err := openRescueImage(report)
	if err != nil {
		rescueReadError(w, r, err, http.StatusNotFound)
		return
	}
	defer d.Close()
	table, err := part.Read(d)
	rows := []partRow{}
	if err == nil {
		rows = partRows(table)
	}
	writeJSON(w, map[string]interface{}{"parts": rows})
}

// rescueImageReader verhindert, dass ungesicherte Metadaten (etwa alte Daten
// in einem wiederverwendeten Ziel-Image) als gültige NTFS-Struktur gelten.
type rescueImageReader struct {
	disk.Device
	m          *rescue.Map
	incomplete bool
}

func (r *rescueImageReader) ReadAt(buf []byte, off int64) (int, error) {
	if rescueRangeStatus(r.m, off, int64(len(buf))) != "rescued" {
		r.incomplete = true
		return 0, fmt.Errorf("Zuordnung unklar: NTFS-Metadaten fehlen")
	}
	n, err := r.Device.ReadAt(buf, off)
	if n != len(buf) || err != nil {
		r.incomplete = true
	}
	return n, err
}

func rescueRangeStatus(m *rescue.Map, offset, length int64) string {
	if offset < 0 || length < 0 || offset > m.Size || length > m.Size-offset {
		return "unknown"
	}
	status := "rescued"
	if length == 0 {
		return status
	}
	start := sort.Search(len(m.Regions), func(i int) bool { return m.Regions[i].End() > offset })
	for i := start; i < len(m.Regions) && m.Regions[i].Pos < offset+length; i++ {
		switch mapStatus(m.Regions[i].Status) {
		case "unreadable":
			return "unreadable"
		case "pending":
			status = "pending"
		}
	}
	return status
}

type rescueAffectedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type rescueAffectedResult struct {
	Files              []rescueAffectedFile `json:"files"`
	MetadataIncomplete bool                 `json:"metadata_incomplete"`
}

func (s *guiServer) rescueAffected(w http.ResponseWriter, r *http.Request) {
	id, report := s.completedRescue(r)
	if report == nil || !report.HasMap {
		rescueReadError(w, r, fmt.Errorf("Für diesen Auftrag ist keine Rettungskarte verfügbar"), http.StatusNotFound)
		return
	}
	release, err := s.reserveWriteTargets(id+"-ntfs", "NTFS-Dateizuordnung", []string{report.Target})
	if err != nil {
		rescueReadError(w, r, err, http.StatusConflict)
		return
	}
	defer release()
	d, err := openRescueImage(report)
	if err != nil {
		rescueReadError(w, r, err, http.StatusNotFound)
		return
	}
	defer d.Close()
	m, err := readRescueSnapshot(s.rescueSnapshotPath(id), report)
	if err == nil {
		err = rescue.CheckSnapshotTarget(d, m)
	}
	if err != nil {
		rescueReadError(w, r, err, http.StatusConflict)
		return
	}
	index, err := strconv.Atoi(r.URL.Query().Get("part"))
	if err != nil || index < 0 {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	var offset int64
	if index != 0 {
		t, err := part.Read(d)
		if err != nil {
			rescueReadError(w, r, fmt.Errorf("Zuordnung unklar: Partitionstabelle fehlt"), http.StatusUnprocessableEntity)
			return
		}
		found := false
		for _, p := range partRows(t) {
			if p.Index == index && p.Start >= 0 && p.Start < m.Size {
				offset, found = p.Start, true
				break
			}
		}
		if !found {
			rescueReadError(w, r, fmt.Errorf("Zuordnung unklar: Partition fehlt"), http.StatusUnprocessableEntity)
			return
		}
	}
	image := &rescueImageReader{Device: d, m: m}
	ntfs, err := fsx.OpenNTFS(image, offset)
	if err != nil {
		msg := "Dateizuordnung benötigt ein lesbares NTFS-Dateisystem"
		if image.incomplete {
			msg = "Zuordnung unklar: NTFS-Metadaten fehlen"
		}
		rescueReadError(w, r, fmt.Errorf("%s", msg), http.StatusUnprocessableEntity)
		return
	}
	files, err := ntfs.ListExisting(r.Context())
	if err != nil {
		return // Die Anfrage wurde abgebrochen.
	}
	result := rescueAffectedResult{Files: []rescueAffectedFile{}, MetadataIncomplete: image.incomplete}
	for _, file := range files {
		if file.Dir {
			continue
		}
		ranges, known := ntfs.DataRanges(file)
		status := "rescued"
		if !known || strings.HasPrefix(file.Path, "/$Verwaist/") {
			status = "unknown"
			result.MetadataIncomplete = true
		}
		for _, extent := range ranges {
			switch hit := rescueRangeStatus(m, extent.Offset, extent.Size); hit {
			case "unreadable", "pending":
				status = hit
			case "unknown":
				result.MetadataIncomplete = true
				if status == "rescued" {
					status = hit
				}
			}
			if status == "unreadable" {
				break
			}
		}
		if status != "rescued" {
			result.Files = append(result.Files, rescueAffectedFile{Path: file.Path, Status: status})
		}
	}
	writeJSON(w, result)
}
