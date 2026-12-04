package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/netdisk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/testutil"
)

func callRescueGUI(t *testing.T, handler http.HandlerFunc, method, uri string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	handler(w, httptest.NewRequest(method, uri, bytes.NewReader(data)))
	return w
}

func startRescueGUIJob(t *testing.T, s *guiServer, args []string, env map[string]string) *job {
	t.Helper()
	w := callRescueGUI(t, s.run, "POST", "/api/run", map[string]any{"args": args, "env": env})
	if w.Code != http.StatusOK {
		t.Fatalf("Auftrag HTTP %d: %s", w.Code, w.Body)
	}
	var response struct{ ID string }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	j := s.jobs[response.ID]
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		j.mu.Lock()
		if j.Done {
			defer j.mu.Unlock()
			if j.Code != 0 || j.rescue == nil {
				t.Fatalf("Auftrag endete mit %d: %s", j.Code, strings.Join(j.lines, "\n"))
			}
			return j
		}
		j.mu.Unlock()
	}
	t.Fatal("Auftrag ist noch nicht abgeschlossen")
	return nil
}

func TestGUIRescueNetworkResumeAndLegacyMap(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_HISTORY", filepath.Join(dir, "history.jsonl"))
	t.Setenv("FPT_TEST_MAIN", "1")
	t.Setenv("FPT_TOKEN", "")
	src := testutil.NewMemDisk(64 << 10)
	copy(src.Data, bytes.Repeat([]byte{0x42}, len(src.Data)))
	remote, err := netdisk.NewServer([]disk.Device{src}, []netdisk.DevInfo{{Size: src.Size(), Sector: 512, Serial: "TEST-DISK"}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop, exited := make(chan struct{}), make(chan struct{})
	go func() { defer close(exited); _ = remote.ServeListener(ln, stop) }()
	defer func() { close(stop); <-exited }()
	spec := fmt.Sprintf("fpt://%s/0?fp=%s", ln.Addr(), remote.Fingerprint)
	legacySpec := spec + "&token=" + remote.Token
	target, mapFile := filepath.Join(dir, "target.img"), filepath.Join(dir, "state.map")
	s := &guiServer{tmp: dir, jobs: map[string]*job{}}
	j := startRescueGUIJob(t, s, []string{"rescue", legacySpec, target, "--map=" + mapFile}, nil)
	if j.rescue.Source != spec || !j.rescue.HasMap || strings.Contains(strings.Join(j.Args, " ")+" "+strings.Join(j.lines, " "), remote.Token) {
		t.Fatalf("Netzwerkauftrag enthält die falsche Adresse oder den Zugangsschlüssel")
	}
	m, err := rescue.LoadMap(mapFile, src.Size())
	if err != nil {
		t.Fatal(err)
	}
	m.Binding = fmt.Sprintf("quelle=pfad:%s/%d ziel=%s", filepath.Join(dir, legacySpec), src.Size(), identity(target))
	m.Set(0, 512, rescue.BadSector)
	if err := m.Save(mapFile, ""); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"source": spec, "target": target, "map_file": mapFile, "resume_only": true, "token": "wrong"}
	if w := callRescueGUI(t, s.rescuePlan, "POST", "/api/rescue-plan", body); w.Code == http.StatusOK {
		t.Fatal("Vorschau akzeptiert einen falschen Netzwerkschlüssel")
	}
	body["token"] = remote.Token
	w := callRescueGUI(t, s.rescuePlan, "POST", "/api/rescue-plan", body)
	var preview rescuePlan
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil ||
		!preview.Resume || preview.Source != spec || preview.RescuedBytes != src.Size()-512 {
		t.Fatalf("Netzwerkvorschau HTTP %d: %s", w.Code, w.Body)
	}
	s2 := &guiServer{tmp: dir, jobs: map[string]*job{}}
	s2.restoreHistory()
	j2 := startRescueGUIJob(t, s2, []string{"rescue", spec, target, "--map=" + mapFile, "--resume-only"}, map[string]string{"FPT_TOKEN": remote.Token})
	if j2.rescue.Rescued != src.Size() || j2.rescue.MapFile != mapFile || !j2.rescue.HasMap {
		t.Fatalf("Netzrettung wurde nicht mit derselben Map fortgesetzt: %+v", j2.rescue)
	}
}

func TestGUIRescueHistoryMapAndAffectedNTFSPartition(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FPT_HISTORY", filepath.Join(dir, "history.jsonl"))
	f, err := os.Open("../fsx/testdata/ntfs.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	volume, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	const offset = 1 << 20
	raw := make([]byte, offset+len(volume))
	raw[450], raw[510], raw[511] = 0x07, 0x55, 0xaa
	binary.LittleEndian.PutUint32(raw[454:], offset/512)
	binary.LittleEndian.PutUint32(raw[458:], uint32(len(volume)/512))
	copy(raw[offset:], volume)
	ntfs, err := fsx.OpenNTFS(bytes.NewReader(raw), offset)
	if err != nil {
		t.Fatal(err)
	}
	files, err := ntfs.ListExisting(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var badAt int64
	for _, file := range files {
		if file.Path == "/gross.bin" {
			regions, known := ntfs.DataRanges(file)
			if !known || len(regions) == 0 || regions[0].Offset < offset {
				t.Fatalf("NTFS-Cluster nicht zugeordnet: %v", regions)
			}
			badAt = regions[0].Offset
		}
	}
	if badAt == 0 {
		t.Fatal("Testdatei in NTFS fehlt")
	}
	image, mapFile := filepath.Join(dir, "rescued.img"), filepath.Join(dir, "active.map")
	if err := os.WriteFile(image, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	size := int64(len(raw))
	m := rescue.NewMap(size)
	m.Set(0, size, rescue.Finished)
	m.Set(badAt, 512, rescue.BadSector)
	m.Set(size-512, 512, rescue.NonTried)
	if err := m.Save(mapFile, ""); err != nil {
		t.Fatal(err)
	}
	report := &rescueJobReport{Target: image, TargetID: identity(image), MapFile: mapFile, SectorSize: 512,
		MapCounts: rescue.MapCounts{Rescued: size - 1024, Bad: 512, Pending: 512}}
	const id = "0102030405060708"
	j := &job{ID: id, Done: true, Args: []string{"rescue", "src", image}, rescue: report}
	s := &guiServer{tmp: dir, jobs: map[string]*job{id: j}}
	s.captureRescueMap(j)
	s.remember(j)
	// Ein Folgelauf speichert seine neue Map. Die frühere Karte bleibt erhalten.
	m.Set(0, size, rescue.Finished)
	if err := m.Save(mapFile, ""); err != nil {
		t.Fatal(err)
	}
	s2 := &guiServer{tmp: dir, jobs: map[string]*job{}}
	s2.restoreHistory()
	w := callRescueGUI(t, s2.rescueMap, "GET", "/api/rescue-map?id="+id+"&format=csv", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), fmt.Sprintf("%d,512,unreadable", badAt)) {
		t.Fatalf("Historischer CSV-Export HTTP %d: %s", w.Code, w.Body)
	}
	w = callRescueGUI(t, s2.rescueImage, "GET", "/api/rescue-image?id="+id, nil)
	var layout struct{ Parts []partRow }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &layout) != nil ||
		len(layout.Parts) != 1 || layout.Parts[0].FS != "NTFS" || layout.Parts[0].Start != offset {
		t.Fatalf("Image-Partitionen HTTP %d: %s", w.Code, w.Body)
	}
	const query = "/api/rescue-affected?id=" + id + "&part=1"
	w = callRescueGUI(t, s2.rescueAffected, "GET", query, nil)
	var affected rescueAffectedResult
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &affected) != nil {
		t.Fatalf("NTFS-Zuordnung HTTP %d: %s", w.Code, w.Body)
	}
	found := false
	for _, file := range affected.Files {
		if file.Path == "/gross.bin" && file.Status == "unreadable" {
			found = true
		}
		if file.Path == "/klein.txt" {
			t.Fatalf("Residente, intakte Datei gemeldet: %+v", file)
		}
	}
	if !found {
		t.Fatalf("Betroffene Datei fehlt: %s", w.Body)
	}
	// Das Image enthält weiterhin einen gültigen Bootsektor, der laut Map
	// dieses Laufs aber nicht gerettet war.
	m.Set(offset, 512, rescue.BadSector)
	if err := m.Save(s2.rescueSnapshotPath(id), ""); err != nil {
		t.Fatal(err)
	}
	s2.jobs[id].rescue.MapCounts = rescue.MapCounts{Rescued: size - 512, Bad: 512}
	w = callRescueGUI(t, s2.rescueAffected, "GET", query, nil)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Zuordnung unklar") {
		t.Fatalf("Offene NTFS-Metadaten wurden ausgewertet: %d %s", w.Code, w.Body)
	}
}

func TestGUIWriteReservationDetectsMapAndImageAliases(t *testing.T) {
	dir := t.TempDir()
	img, alias, mapFile := filepath.Join(dir, "orig.img"), filepath.Join(dir, "alias.img"), filepath.Join(dir, "state.map")
	if err := os.WriteFile(img, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(img, alias); err != nil {
		t.Fatal(err)
	}
	s := &guiServer{jobs: map[string]*job{}}
	paths := guiWritePaths(find("rescue"), []string{"rescue", "--block", "64K", "quelle.img", img, "--map=" + mapFile})
	release, err := s.reserveWriteTargets("first", "Laufende Rettung", paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"clone", "andere.img", alias, "--verify"},
		{"rescue", "andere.img", "anderes-ziel.img", "--map", mapFile},
		{"image", "create", "andere.img", img},
	} {
		w := callRescueGUI(t, s.run, "POST", "/api/run", map[string]any{"args": args})
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Laufende Rettung") {
			t.Fatalf("Schreibkonflikt für %v: HTTP %d %s", args, w.Code, w.Body)
		}
	}
	release()
	if release, err = s.reserveWriteTargets("next", "Nächster Auftrag", []string{alias, mapFile}); err != nil {
		t.Fatal(err)
	}
	release()
	future := filepath.Join(dir, "future.img")
	dangling := filepath.Join(dir, "dangling.img")
	if err := os.Symlink(future, dangling); err == nil {
		release, err := s.reserveWriteTargets("future", "Rettung mit neuem Ziel", []string{future})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if _, err := s.reserveWriteTargets("conflict", "Zweiter Auftrag", []string{dangling}); err == nil {
			t.Fatal("Verknüpfung auf eine erst noch anzulegende Datei wurde nicht erkannt")
		}
	}
}
