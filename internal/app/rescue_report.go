package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/rescue"
)

const rescueReportPrefix = "\x1eFPT-RESCUE-RESULT "

type rescueJobReport struct {
	Source       string `json:"source"`
	Target       string `json:"target"`
	MapFile      string `json:"map_file"`
	TargetID     string `json:"target_id,omitempty"`
	SectorSize   int    `json:"sector_size,omitempty"`
	HasMap       bool   `json:"has_map,omitempty"`
	TargetDevice bool   `json:"target_device,omitempty"`
	rescue.MapCounts
}

func emitRescueReport(source, target, mapFile string, counts rescue.MapCounts, size int64, sectorSize int) {
	if counts.Rescued < 0 || counts.Bad < 0 || counts.Pending < 0 || counts.Rescued+counts.Bad+counts.Pending != size {
		return
	}
	// Absolute Dateipfade funktionieren auch, wenn die GUI später aus einem anderen Ordner startet.
	report := rescueJobReport{
		Source: rescueSourcePath(source), Target: absolutePath(target), TargetID: identity(target),
		MapFile: absolutePath(mapFile), MapCounts: counts, SectorSize: sectorSize,
		TargetDevice: disk.IsDeviceTarget(target),
	}
	data, _ := json.Marshal(report)
	fmt.Printf("%s%s\n", rescueReportPrefix, data)
}

func absolutePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
