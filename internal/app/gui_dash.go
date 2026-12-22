package app

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// Daten für die Übersicht der Oberfläche: Belegung je Laufwerk und SMART-Verlauf. Alles nur lesend.

// diskUsage ist die Belegung eines Laufwerks. Was sich nicht ermitteln lässt (verschlüsselt, unbekanntes
// Dateisystem), steht in Unknown – es wird nie als „frei“ oder „belegt“ geraten.
type diskUsage struct {
	Used    int64    `json:"used"`              // belegt in Dateisystemen mit bekannter Belegung
	Known   int64    `json:"known"`             // Größe dieser Dateisysteme
	Unknown int64    `json:"unknown"`           // Größe der Partitionen ohne bekannte Belegung
	Reasons []string `json:"reasons,omitempty"` // Dateisystem bzw. Art je unbekannter Partition
}

func (s *guiServer) usage(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	dev, err := openRead(p, false)
	if err != nil {
		writeJSON(w, diskUsage{}) // nicht lesbar (Rechte, kein Medium): „unbekannt“, kein Fehler
		return
	}
	defer dev.Close()
	writeJSON(w, usageOf(dev, disk.FindInfo(p)))
}

func usageOf(d disk.Device, inf *disk.Info) diskUsage {
	var u diskUsage
	mounts := map[int64][]string{}
	if inf != nil {
		for _, p := range inf.Partitions {
			mounts[p.Start] = append(mounts[p.Start], p.Mountpoints...)
		}
		mounts[0] = append(mounts[0], inf.Mounts...)
	}
	r := disk.NewAlignedReader(d)
	add := func(start, size int64, fs *fsx.Info, kind string) {
		if used, ok := usedAt(r, start, size, mounts[start], fs); ok {
			u.Used += used
			u.Known += size
			return
		}
		u.Unknown += size
		if fs != nil && fs.Type != "" {
			kind = fs.Type
		}
		u.Reasons = append(u.Reasons, kind)
	}
	t, err := part.Read(d)
	switch {
	case err != nil:
		u.Unknown = d.Size()
	case len(t.Partitions) == 0:
		add(0, d.Size(), t.WholeFS, "")
	default:
		for _, p := range t.Partitions {
			if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 { // Hülle der logischen Partitionen
				continue
			}
			add(int64(p.StartLBA)*int64(t.SectorSize), int64(p.Sectors())*int64(t.SectorSize), p.FS, p.TypeName)
		}
	}
	return u
}

// usedAt ermittelt die belegten Bytes einer Partition – der schnellste Weg zuerst: eingehängt fragt fpt
// das Betriebssystem, sonst genügt meist der Superblock; nur NTFS und FAT brauchen die Belegungskarte.
func usedAt(r io.ReaderAt, start, size int64, mounts []string, fs *fsx.Info) (int64, bool) {
	clamp := func(n int64) (int64, bool) {
		if n > size {
			n = size
		}
		return n, n >= 0
	}
	if fs != nil && fs.Encrypted {
		return 0, false
	}
	for _, m := range mounts {
		if used, _, ok := disk.MountUsage(m); ok {
			return clamp(used)
		}
	}
	if used, ok := superblockUsed(r, start); ok {
		return clamp(used)
	}
	if fs == nil || !(strings.HasPrefix(fs.Type, "NTFS") || strings.Contains(strings.ToUpper(fs.Type), "FAT")) {
		return 0, false
	}
	a, err := fsx.AllocationAt(r, start)
	if err != nil {
		return 0, false
	}
	return clamp(a.UsedBytes)
}

// superblockUsed liest die Belegung aus dem Superblock von ext2/3/4, XFS, btrfs (ein Gerät) und HFS+.
func superblockUsed(r io.ReaderAt, start int64) (int64, bool) {
	calc := func(total, free, unit uint64) (int64, bool) {
		if total == 0 || free > total || unit == 0 || unit > 1<<30 || total-free > (1<<62)/unit {
			return 0, false
		}
		return int64((total - free) * unit), true
	}
	b := make([]byte, 4096)
	if _, err := r.ReadAt(b, start); err != nil {
		return 0, false
	}
	le, be := binary.LittleEndian, binary.BigEndian
	if e := b[1024:]; le.Uint16(e[56:]) == 0xEF53 {
		total, free := uint64(le.Uint32(e[4:])), uint64(le.Uint32(e[12:]))
		if le.Uint32(e[96:])&0x80 != 0 { // 64bit
			total |= uint64(le.Uint32(e[0x150:])) << 32
			free |= uint64(le.Uint32(e[0x158:])) << 32
		}
		if le.Uint32(e[24:]) > 6 {
			return 0, false
		}
		return calc(total, free, 1024<<le.Uint32(e[24:]))
	}
	if string(b[:4]) == "XFSB" {
		return calc(be.Uint64(b[8:]), be.Uint64(b[144:]), uint64(be.Uint32(b[4:])))
	}
	if h := b[1024:]; string(h[:2]) == "H+" || string(h[:2]) == "HX" {
		return calc(uint64(be.Uint32(h[44:])), uint64(be.Uint32(h[48:])), uint64(be.Uint32(h[40:])))
	}
	if _, err := r.ReadAt(b, start+0x10000); err == nil && string(b[64:72]) == "_BHRfS_M" && le.Uint64(b[136:]) == 1 {
		if used, total := le.Uint64(b[120:]), le.Uint64(b[112:]); used <= total && total < 1<<62 {
			return int64(used), true
		}
	}
	return 0, false
}

// ---------- SMART-Verlauf ----------

const (
	smartHistMax   = 3000           // Messungen in der Datei (alle Laufwerke zusammen)
	smartHistEvery = 12 * time.Hour // so oft wird je Laufwerk höchstens gespeichert (außer der Zustand ändert sich)
)

var smartHistMu sync.Mutex

// smartHistPath: neben dem Auftragsverlauf (FPT_HISTORY leer = kein Verlauf).
func smartHistPath() string {
	p := historyPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "smart-verlauf.jsonl")
}

// driveKey erkennt ein Laufwerk an Modell und Seriennummer wieder – der Gerätepfad kann wechseln.
func driveKey(model, serial string) string {
	if strings.TrimSpace(serial) == "" {
		return ""
	}
	return strings.TrimSpace(model) + "|" + strings.TrimSpace(serial)
}

func readSmartHist(path string) []monSample {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []monSample
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var s monSample
		if json.Unmarshal(sc.Bytes(), &s) == nil && driveKey(s.Model, s.Serial) != "" {
			out = append(out, s)
		}
	}
	return out
}

// rememberSmart nimmt neue Messungen in den Verlauf auf.
func rememberSmart(cur []monSample) {
	p := smartHistPath()
	if p == "" || len(cur) == 0 {
		return
	}
	smartHistMu.Lock()
	defer smartHistMu.Unlock()
	list := readSmartHist(p)
	last := map[string]monSample{}
	for _, s := range list {
		last[driveKey(s.Model, s.Serial)] = s
	}
	n := len(list)
	for _, s := range cur {
		k := driveKey(s.Model, s.Serial)
		if k == "" {
			continue
		}
		if l, ok := last[k]; ok && l.Health == s.Health && s.Time.Sub(l.Time) < smartHistEvery && !s.Time.Before(l.Time) {
			continue
		}
		list, last[k] = append(list, s), s
	}
	if len(list) == n {
		return
	}
	if len(list) > smartHistMax {
		list = list[len(list)-smartHistMax:]
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	tmp := p + ".neu"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	enc := json.NewEncoder(f)
	for _, s := range list {
		if err = enc.Encode(s); err != nil {
			break
		}
	}
	if cerr := f.Close(); err != nil || cerr != nil || os.Rename(tmp, p) != nil {
		_ = os.Remove(tmp)
	}
}

// allSamples: eigener Verlauf der Oberfläche plus der von „fpt monitor“, zeitlich geordnet.
func allSamples() []monSample {
	var all []monSample
	if p := smartHistPath(); p != "" {
		smartHistMu.Lock()
		all = readSmartHist(p)
		smartHistMu.Unlock()
	}
	_, certDir, _ := defaultDirs()
	if c := config.Load().CertDir; c != "" {
		certDir = c
	}
	all = append(all, readSmartHist(filepath.Join(certDir, monitorLogName))...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Time.Before(all[j].Time) })
	return all
}

// smartHistory liefert den Verlauf eines Laufwerks (?model=…&serial=…), auf höchstens 200 Punkte ausgedünnt.
func (s *guiServer) smartHistory(w http.ResponseWriter, r *http.Request) {
	out := []monSample{}
	if key := driveKey(r.URL.Query().Get("model"), r.URL.Query().Get("serial")); key != "" {
		for _, m := range allSamples() {
			if driveKey(m.Model, m.Serial) == key {
				out = append(out, m)
			}
		}
		out = thinSamples(out, 200)
	}
	writeJSON(w, out)
}

// smartChange: eine Verschlechterung, die sich aus dem Verlauf ergibt – auch wenn das Laufwerk selbst noch
// „gut“ meldet.
type smartChange struct {
	Model  string    `json:"model"`
	Serial string    `json:"serial"`
	Kind   string    `json:"kind"` // life, realloc, pending, uncorr, media, crc
	From   int64     `json:"from"`
	To     int64     `json:"to"`
	Since  time.Time `json:"since"`
}

const (
	lifeWindow = 365 * 24 * time.Hour // Lebensdauer: über ein Jahr vergleichen
	lifeDrop   = 10                   // … ab so vielen Prozentpunkten melden
	errWindow  = 90 * 24 * time.Hour  // Fehlerzähler: nur neue Fehler der letzten 3 Monate
)

// smartChanges vergleicht die letzte Messung eines Laufwerks (l: zeitlich geordnet) mit den früheren.
func smartChanges(l []monSample) []smartChange {
	// Betriebsstunden laufen nie zurück. Tun sie es, meldet ein USB-Gehäuse dieselbe Nummer für eine andere
	// Platte – ältere Messungen gehören dann nicht dazu.
	for i := len(l) - 1; i > 0; i-- {
		if l[i-1].PowerOnH > l[i].PowerOnH {
			l = l[i:]
			break
		}
	}
	if len(l) < 2 {
		return nil
	}
	last := l[len(l)-1]
	var out []smartChange
	add := func(kind string, from, to int64, since time.Time) {
		out = append(out, smartChange{last.Model, last.Serial, kind, from, to, since})
	}
	for _, m := range l {
		if m.HealthPct < 0 || last.Time.Sub(m.Time) > lifeWindow {
			continue
		}
		if last.HealthPct >= 0 && m.HealthPct-last.HealthPct >= lifeDrop {
			add("life", int64(m.HealthPct), int64(last.HealthPct), m.Time)
		}
		break
	}
	for _, c := range []struct {
		kind string
		get  func(monSample) int64
	}{
		{"realloc", func(m monSample) int64 { return m.Reallocated }},
		{"pending", func(m monSample) int64 { return m.Pending }},
		{"uncorr", func(m monSample) int64 { return m.Uncorrect }},
		{"media", func(m monSample) int64 { return m.MediaErrors }},
		{"crc", func(m monSample) int64 { return m.CRCErrors }},
	} {
		to, first := c.get(last), -1
		for i, m := range l {
			if last.Time.Sub(m.Time) <= errWindow {
				first = i
				break
			}
		}
		from := c.get(l[first])
		if to <= from {
			continue
		}
		since := l[first].Time // letzter Tag, an dem es noch der alte Wert war
		for _, m := range l[first:] {
			if c.get(m) == from {
				since = m.Time
			}
		}
		add(c.kind, from, to, since)
	}
	return out
}

func (s *guiServer) smartChangesH(w http.ResponseWriter, r *http.Request) {
	by := map[string][]monSample{}
	var order []string
	for _, m := range allSamples() {
		k := driveKey(m.Model, m.Serial)
		if by[k] == nil {
			order = append(order, k)
		}
		by[k] = append(by[k], m)
	}
	out := []smartChange{}
	for _, k := range order {
		out = append(out, smartChanges(by[k])...)
	}
	writeJSON(w, out)
}

// thinSamples dünnt gleichmäßig auf höchstens max Punkte aus (erste und letzte Messung bleiben).
func thinSamples(l []monSample, max int) []monSample {
	if len(l) <= max || max < 2 {
		return l
	}
	out := make([]monSample, 0, max)
	for i := 0; i < max; i++ {
		out = append(out, l[i*(len(l)-1)/(max-1)])
	}
	return out
}

// newestFiles liefert die n zuletzt geänderten Dateien.
func newestFiles(files []string, n int) []string {
	mt := make(map[string]time.Time, len(files))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			mt[f] = st.ModTime()
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return mt[files[i]].After(mt[files[j]]) })
	if len(files) > n {
		files = files[:n]
	}
	return files
}

// listMark lässt sich in Tests ersetzen.
var listMark = disk.Mark

var markCache struct {
	sync.Mutex
	at  time.Time
	val string
}

// diskMark: kurze Kennung der angeschlossenen Laufwerke. Die Oberfläche fragt sie alle 2 Sekunden ab und
// liest nur neu ein, wenn sie sich geändert hat (Laufwerk an- oder abgesteckt). Mehrere offene Fenster
// (PC und Handy) teilen sich eine Abfrage.
func (s *guiServer) diskMark(w http.ResponseWriter, r *http.Request) {
	markCache.Lock()
	defer markCache.Unlock()
	if time.Since(markCache.at) > time.Second {
		sum := sha256.Sum256([]byte(listMark()))
		markCache.at, markCache.val = time.Now(), hex.EncodeToString(sum[:8])
	}
	writeJSON(w, map[string]string{"mark": markCache.val})
}
