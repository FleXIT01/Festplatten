package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/netdisk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/ui"
)

type rescuePlan struct {
	Source        string `json:"source"`
	Target        string `json:"target"`
	MapFile       string `json:"map_file"`
	RequiredBytes int64  `json:"required_bytes"`
	RescuedBytes  int64  `json:"rescued_bytes"`
	Resume        bool   `json:"resume"`
	TargetExists  bool   `json:"target_exists"`
	TargetDevice  bool   `json:"target_device"`
}

func rescueMapPath(target string, device bool) string {
	if device {
		return "fpt-rescue.map"
	}
	return target + ".map"
}

func checkRescuePaths(source, target, mapFile string) error {
	if same, _ := sameTarget(source, target); same {
		return fmt.Errorf("Quelle und Ziel sind dasselbe – das würde die Quelle überschreiben")
	}
	if same, _ := sameTarget(source, mapFile); same {
		return fmt.Errorf("Die Mapdatei darf nicht dieselbe Datei wie die Quelle sein")
	}
	targetAbs, _ := filepath.Abs(target)
	mapAbs, _ := filepath.Abs(mapFile)
	if same, _ := sameTarget(target, mapFile); same || (targetAbs != "" && targetAbs == mapAbs) {
		return fmt.Errorf("Die Mapdatei darf nicht dieselbe Datei wie das Ziel sein")
	}
	tmp := mapFile + ".tmp"
	tmpAbs, _ := filepath.Abs(tmp)
	for _, path := range []string{source, target} {
		pathAbs, _ := filepath.Abs(disk.ResolvePath(path))
		if same, _ := sameTarget(path, tmp); same || tmpAbs != "" && tmpAbs == pathAbs {
			return fmt.Errorf("Die temporäre Mapdatei darf weder Quelle noch Ziel sein")
		}
	}
	return nil
}

func makeRescuePlan(source, target, mapFile string, acceptMap, resumeOnly bool) (*rescuePlan, error) {
	return makeRescuePlanWithToken(source, target, mapFile, acceptMap, resumeOnly, os.Getenv("FPT_TOKEN"))
}

func makeRescuePlanWithToken(source, target, mapFile string, acceptMap, resumeOnly bool, token string) (*rescuePlan, error) {
	plan := &rescuePlan{Target: target, TargetDevice: disk.IsDeviceTarget(target), MapFile: mapFile}
	if plan.MapFile == "" {
		plan.MapFile = rescueMapPath(target, plan.TargetDevice)
	}
	if err := checkRescuePaths(source, target, plan.MapFile); err != nil {
		return nil, err
	}

	var src disk.Device
	var err error
	if isRescueNetworkSource(source) {
		src, err = netdisk.DialWithToken(source, token)
	} else {
		src, err = disk.Open(source, disk.OpenOptions{})
	}
	if err != nil {
		return nil, err
	}
	defer src.Close()
	plan.Source, plan.RequiredBytes = rescueSourcePath(source), src.Size()

	var dst disk.Device
	st, statErr := os.Stat(target)
	switch {
	case plan.TargetDevice:
		if _, err := checkWritable(target, false); err != nil {
			return nil, err
		}
	case statErr == nil:
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("%s ist keine normale Datei", target)
		}
	case os.IsNotExist(statErr):
		if resumeOnly {
			return nil, fmt.Errorf("Zieldatei zum Fortsetzen fehlt: %s", target)
		}
		dir := filepath.Dir(target)
		parent, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if !parent.IsDir() {
			return nil, fmt.Errorf("%s ist kein Ordner", dir)
		}
	default:
		return nil, statErr
	}
	if statErr == nil || plan.TargetDevice {
		dst, err = disk.OpenRaw(target, disk.OpenOptions{})
		if err != nil {
			return nil, err
		}
		defer dst.Close()
		plan.TargetExists = true
		if !dst.IsFile() && dst.Size() < src.Size() {
			return nil, fmt.Errorf("Ziel (%s) ist kleiner als die Quelle (%s)", ui.SI(dst.Size()), ui.SI(src.Size()))
		}
	}
	options := rescue.Options{MapFile: plan.MapFile, AcceptMap: acceptMap, ResumeOnly: resumeOnly}
	setRescueBinding(&options, source, src, target)
	m, err := rescue.LoadResumeMap(src, dst, options)
	if err != nil {
		return nil, err
	}
	if m != nil {
		plan.Resume = true
		plan.RescuedBytes = m.Totals()[rescue.Finished]
	}
	return plan, nil
}

func (s *guiServer) rescuePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Source     string `json:"source"`
		Target     string `json:"target"`
		MapFile    string `json:"map_file"`
		Token      string `json:"token"`
		Lang       string `json:"lang"`
		ResumeOnly bool   `json:"resume_only"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.Source == "" || req.Target == "" {
		http.Error(w, "ungültige Anfrage", http.StatusBadRequest)
		return
	}
	args := []string{"rescue", req.Source, req.Target, "--map=" + req.MapFile}
	if err := rightsAllow(s.rights, args); err != nil {
		http.Error(w, ui.TEFor(req.Lang, err.Error()), http.StatusForbidden)
		return
	}
	// Lokale Dateien, Laufwerke und fpt-Freigaben werden lesend geöffnet.
	source := disk.ResolvePath(req.Source)
	if !isRescueNetworkSource(source) && !disk.IsDeviceTarget(source) {
		st, err := os.Stat(source)
		if err != nil || !st.Mode().IsRegular() {
			http.Error(w, ui.TEFor(req.Lang, "Datei oder Laufwerk als Quelle wählen"), http.StatusBadRequest)
			return
		}
	}
	if req.Token == "" {
		req.Token = os.Getenv("FPT_TOKEN")
	}
	plan, err := makeRescuePlanWithToken(source, disk.ResolvePath(req.Target), req.MapFile, false, req.ResumeOnly, req.Token)
	if err != nil {
		http.Error(w, ui.TEFor(req.Lang, err.Error()), http.StatusBadRequest)
		return
	}
	writeJSON(w, plan)
}
