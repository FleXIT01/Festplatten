package app

import (
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/ui"
)

func (s *guiServer) rescueSnapshotPath(id string) string {
	if len(id) != 16 {
		return ""
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	if history := historyPath(); history != "" {
		return filepath.Join(history+".maps", id+".map")
	}
	return filepath.Join(s.tmp, id+".map")
}

func readRescueSnapshot(path string, report *rescueJobReport) (*rescue.Map, error) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("Für diesen Auftrag ist keine Rettungskarte verfügbar")
	}
	size := report.Rescued + report.Bad + report.Pending
	m, err := rescue.LoadMap(path, size)
	if err != nil {
		return nil, err
	}
	if err := m.ValidateLayout(); err != nil {
		return nil, err
	}
	t := m.Totals()
	if t[rescue.Finished] != report.Rescued || t[rescue.BadSector] != report.Bad ||
		t[rescue.NonTried]+t[rescue.NonTrimmed]+t[rescue.NonScraped] != report.Pending {
		return nil, fmt.Errorf("Rettungskarte passt nicht zum gespeicherten Auftrag")
	}
	return m, nil
}

// captureRescueMap läuft nach dem Kindprozess, solange der Auftrag seine
// Mapdatei und sein Ziel noch für sich reserviert hat.
func (s *guiServer) captureRescueMap(j *job) {
	if j.rescue == nil {
		return
	}
	path := s.rescueSnapshotPath(j.ID)
	m, err := readRescueSnapshot(j.rescue.MapFile, j.rescue)
	if path == "" || err != nil {
		return
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		err = m.Save(path, "")
	}
	j.rescue.HasMap = err == nil
}

func (s *guiServer) completedRescue(r *http.Request) (string, *rescueJobReport) {
	j := s.jobByID(r)
	if j == nil {
		return "", nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.Done {
		return "", nil
	}
	return j.ID, j.rescue
}

func rescueReadError(w http.ResponseWriter, r *http.Request, err error, code int) {
	http.Error(w, ui.TEFor(r.URL.Query().Get("lang"), err.Error()), code)
}

func (s *guiServer) rescueMap(w http.ResponseWriter, r *http.Request) {
	id, report := s.completedRescue(r)
	if report == nil || !report.HasMap {
		rescueReadError(w, r, fmt.Errorf("Für diesen Auftrag ist keine Rettungskarte verfügbar"), http.StatusNotFound)
		return
	}
	m, err := readRescueSnapshot(s.rescueSnapshotPath(id), report)
	if err != nil {
		rescueReadError(w, r, err, http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=rettung-"+id+".csv")
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"offset_bytes", "length_bytes", "status"})
		for _, region := range m.Regions {
			_ = writer.Write([]string{strconv.FormatInt(region.Pos, 10), strconv.FormatInt(region.Size, 10), mapStatus(region.Status)})
		}
		writer.Flush()
		return
	}
	count := m.Size
	if count > 256 {
		count = 256
	}
	width, extra := m.Size/count, m.Size%count
	cellOffset := func(i int64) int64 {
		if i < extra {
			return i * (width + 1)
		}
		return i*width + extra
	}
	if b := r.URL.Query().Get("cell"); b != "" {
		cell, err := strconv.ParseInt(b, 10, 64)
		if err != nil || cell < 0 || cell >= count {
			http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
			return
		}
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		start := sort.Search(len(m.Regions), func(i int) bool { return m.Regions[i].End() > cellOffset(cell) })
		end := sort.Search(len(m.Regions), func(i int) bool { return m.Regions[i].Pos >= cellOffset(cell+1) })
		if from > 0 && from <= end-start {
			start += from
		}
		type mapRow struct {
			Offset int64  `json:"offset,string"`
			Size   int64  `json:"size,string"`
			Status string `json:"status"`
		}
		last := start + 128
		if last > end {
			last = end
		}
		rows := make([]mapRow, 0, last-start)
		for _, region := range m.Regions[start:last] {
			rows = append(rows, mapRow{Offset: region.Pos, Size: region.Size, Status: mapStatus(region.Status)})
		}
		writeJSON(w, map[string]interface{}{"rows": rows, "more": last < end})
		return
	}
	cells := make([]string, count)
	at := 0
	for i := range cells {
		start, end := cellOffset(int64(i)), cellOffset(int64(i+1))
		for m.Regions[at].End() <= start {
			at++
		}
		cells[i] = "rescued"
		for k := at; k < len(m.Regions) && m.Regions[k].Pos < end; k++ {
			status := mapStatus(m.Regions[k].Status)
			if status == "unreadable" {
				cells[i] = status
				break
			}
			if status == "pending" {
				cells[i] = status
			}
		}
	}
	writeJSON(w, map[string]interface{}{"cells": cells, "bytes": m.Size})
}

func mapStatus(status byte) string {
	switch status {
	case rescue.Finished:
		return "rescued"
	case rescue.BadSector:
		return "unreadable"
	default:
		return "pending"
	}
}
