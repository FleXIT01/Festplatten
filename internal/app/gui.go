package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

//go:embed web
var webFiles embed.FS

func init() {
	register(&command{name: "gui", aliases: []string{"web", "oberflaeche", "app"}, group: "Werkzeuge",
		short: "Grafische Oberfläche im eigenen Programmfenster (lokal, mit Zugangsschlüssel)",
		usage: "gui [--browser] [--no-window] [--port 0]\n" +
			"       Öffnet ein eigenes Fenster (Edge, Chrome, Chromium oder Brave im App-Modus); Schließen beendet fpt.\n" +
			"       --browser: im normalen Standardbrowser öffnen, --no-window: nur Adresse ausgeben\n" +
			"       --remote [--listen :8444]: Fernbedienung über das Netz (HTTPS, QR-Code für Handy/Laptop) – z. B. im Live-System", run: cmdGUI})
}

// ---------- Aufträge ----------

type job struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Args     []string          `json:"args"`
	Started  time.Time         `json:"started"`
	Ended    time.Time         `json:"ended,omitempty"`
	Done     bool              `json:"done"`
	Code     int               `json:"code"`
	Progress []json.RawMessage `json:"progress,omitempty"` // letzte Fortschrittsmeldung (je Gerät)
	JSON     bool              `json:"json"`
	Kind     string            `json:"kind,omitempty"` // z. B. "undelete-scan"
	Meta     map[string]string `json:"meta,omitempty"`

	mu     sync.Mutex
	lines  []string
	result bytes.Buffer
	rescue *rescueJobReport
	cmd    *exec.Cmd
	stopW  io.WriteCloser // siehe stopFromPipe
	subs   []chan struct{}
}

const maxLines = 5000

func (j *job) isDone() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Done
}

func (j *job) notify() {
	for _, c := range j.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (j *job) addLine(l string) {
	j.lines = append(j.lines, l)
	if len(j.lines) > maxLines {
		j.lines = append([]string{"… (ältere Ausgaben gekürzt)"}, j.lines[len(j.lines)-maxLines+1:]...)
	}
}

type guiServer struct {
	certDirs map[string]bool // Zertifikatsordner, die die Oberfläche gelistet hat (certFile liefert nur daraus)
	token    string
	host     string
	mu       sync.Mutex
	jobs     map[string]*job
	order    []string
	lastBeat atomic.Int64 // letztes Lebenszeichen der Oberfläche (Unix-Millisekunden); atomic.Int64 ist auch auf 32-Bit richtig ausgerichtet
	beats    int32
	lastReq  atomic.Int64 // letzte Anfrage der Oberfläche (Unix-Millisekunden); sie fragt alle 2 Sekunden die Aufträge ab
	byeAt    atomic.Int64 // Seite wurde verlassen (Fenster zu oder neu geladen), Unix-Millisekunden
	quit     chan struct{}
	tmp      string
	allowed  map[string]bool // Fernbedienung: erlaubte Host-Angaben (eigene Adressen)
	remote   *remoteState    // Fernbedienung: Zertifikat und bekannte Adressen (wachsen mit dem Netz)
	rights   string          // Rechtestufe: lesen, retten, alles
	writeMu  sync.Mutex
	writers  map[string]guiWriteReservation
	extern   map[string]externLink // kurze Adressen für den Standardbrowser (externGo)
	restart  func() error          // Neustart nach dem Aktualisieren (nil: nicht möglich, z. B. Fernbedienung)
}

func (s *guiServer) activeJobs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, j := range s.jobs {
		j.mu.Lock()
		if !j.Done {
			n++
		}
		j.mu.Unlock()
	}
	return n
}

func openBrowser(url string) { go func() { _ = startBrowser(url) }() }

// ---------- Zugriffsschutz ----------

func (s *guiServer) hostOK(r *http.Request) bool {
	if s.allowed != nil {
		return s.remoteHostOK(r.Host)
	}
	return r.Host == s.host || strings.HasPrefix(r.Host, "localhost:") // Schutz vor DNS-Rebinding
}

func (s *guiServer) hostOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "ungültiger Host", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func (s *guiServer) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r) {
			http.Error(w, "ungültiger Host", http.StatusForbidden)
			return
		}
		t := r.Header.Get("X-FPT-Token")
		if t == "" {
			t = r.URL.Query().Get("t")
		}
		if !tokenEqual(t, s.token) {
			http.Error(w, "Zugangsschlüssel fehlt oder falsch", http.StatusUnauthorized)
			return
		}
		s.lastReq.Store(time.Now().UnixMilli())
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", guiCSP(""))
		h(w, r)
	}
}

// guiCSP: Skripte nur aus eigenen Dateien (/static/…) und – für die Starteinstellungen – das eine
// Inline-Skript mit dieser Nonce. Kein 'unsafe-inline' für Skripte: eingeschleustes HTML (etwa ein
// Dateiname mit <img onerror=…>) wird nicht ausgeführt. Inline-Styles bleiben erlaubt.
// guiCSP: Vorschau von Bildern, Videos, Ton und PDF läuft über blob:-Adressen, die die Seite selbst
// aus /api/preview erzeugt – deshalb blob: für img/media/frame, Skripte bleiben streng.
func guiCSP(nonce string) string {
	script := "script-src 'self'"
	if nonce != "" {
		script += " 'nonce-" + nonce + "'"
	}
	return "default-src 'self'; " + script + "; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *guiServer) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !tokenEqual(r.URL.Query().Get("t"), s.token) {
		// z. B. Web-App am Handy nach einem Neustart von fpt: der Zugangsschlüssel ist dann neu
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(expiredPage))
		return
	}
	b, _ := webFiles.ReadFile("web/index.html")
	b = bytes.ReplaceAll(b, []byte("{{TOKEN}}"), []byte(s.token))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	nonce := randHex(16)
	w.Header().Set("Content-Security-Policy", guiCSP(nonce))
	b = bytes.ReplaceAll(b, []byte("{{VERSION}}"), []byte(fpt.Version))
	w.Write(bytes.Replace(b, []byte("{{PREFS}}"), prefsScript(nonce), 1))
}

// Seite bei fehlendem oder veraltetem Zugangsschlüssel – verständlich, auf Deutsch und Englisch.
const expiredPage = `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>Festplatten-Toolkit</title>
<style>body{font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#f3f5f8;color:#18202b}
@media(prefers-color-scheme:dark){body{background:#0f141a;color:#e6edf3}.c{background:#161c24!important}}
.c{background:#fff;border-radius:14px;padding:24px;margin:16px;max-width:440px;box-shadow:0 2px 12px rgba(0,0,0,.12)}h1{font-size:20px;margin:0 0 10px}p{margin:0 0 12px}.en{opacity:.75;font-size:14px;border-top:1px solid rgba(127,127,127,.3);padding-top:12px}</style></head>
<body><div class="c"><h1>Verbindung abgelaufen</h1>
<p>Der Zugangscode passt nicht mehr – fpt wurde neu gestartet oder der Link ist unvollständig.</p>
<p><b>Bitte den QR-Code am Rechner neu scannen</b> bzw. den Link aus dem Programmfenster oder Terminal verwenden.</p>
<p class="en">Connection expired: the access code no longer matches (fpt was restarted). Please scan the QR code on the computer again.</p></div></body></html>`

// Web-App-Beschreibung („Zum Startbildschirm hinzufügen“): öffnet fpt im Vollbild wie eine App.
func (s *guiServer) manifest(w http.ResponseWriter, r *http.Request) {
	if !tokenEqual(r.URL.Query().Get("t"), s.token) {
		http.Error(w, "Zugangsschlüssel fehlt oder falsch", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	writeJSONTo(w, map[string]interface{}{
		"name": "Festplatten-Toolkit", "short_name": "fpt", "id": "/fpt", "lang": "de",
		"start_url": "/?t=" + s.token, "scope": "/", "display": "standalone", "orientation": "any",
		"background_color": "#f3f5f8", "theme_color": "#1f6feb",
		"icons": []map[string]string{
			{"src": "/static/icon.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
			{"src": "/static/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
		},
	})
}

func writeJSONTo(w http.ResponseWriter, v interface{}) { _ = json.NewEncoder(w).Encode(v) }

// ---------- Informationen ----------

func defaultDirs() (home, certDir, outDir string) {
	home, _ = os.UserHomeDir()
	if u := desktopUser(); u != nil && u.home != "" { // mit erhöhten Rechten für den angemeldeten Benutzer
		home = u.home
	}
	docs := home
	if d := filepath.Join(home, "Documents"); dirExists(d) {
		docs = d
	} else if d := filepath.Join(home, "Dokumente"); dirExists(d) {
		docs = d
	}
	return home, filepath.Join(docs, "fpt-Zertifikate"), filepath.Join(docs, "fpt-Rettung")
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (s *guiServer) info(w http.ResponseWriter, r *http.Request) {
	home, certDir, outDir := defaultDirs()
	host, _ := os.Hostname()
	writeJSON(w, map[string]interface{}{
		"version": fpt.Version, "admin": isAdmin(), "os": runtime.GOOS, "arch": runtime.GOARCH, "host": host,
		"home": home, "certDir": certDir, "outDir": outDir, "assets": findAssets(""), "liveIso": findLiveISO(), "linux": linuxCatalogJSON(), "sep": string(filepath.Separator),
		"beats":  atomic.LoadInt32(&s.beats), // Lebenszeichen der geöffneten Oberfläche
		"rights": s.rights,
		"local":  s.allowed == nil, // lokale Oberfläche (nicht Fernbedienung)
		"live":   runningLive(),    // Live-System: Neustart/Ausschalten anbieten
		"oldOS":  oldWindows(),     // Windows ohne Sicherheitsupdates: Hinweis zeigen
	})
}

func (s *guiServer) methods(w http.ResponseWriter, r *http.Request) {
	type m struct {
		ID, Name, Description string
		Passes                int
	}
	out := []m{{"auto", "Automatisch – passend zur Laufwerksart (empfohlen)", "Festplatte: überschreiben. SSD, NVMe, Hybridplatte: Firmware-Löschung inkl. Reservebereiche mit Markerkontrolle, sonst einmal überschreiben + TRIM. USB-Stick/Speicherkarte: einmal überschreiben, vollständig prüfen, TRIM.", 0}}
	for id, x := range wipe.Methods {
		out = append(out, m{id, x.Name, x.Description, len(x.Passes)})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Passes < out[j].Passes || out[i].Passes == out[j].Passes && out[i].Name < out[j].Name
	})
	writeJSON(w, out)
}

type diskRow struct {
	disk.Info
	Media  string `json:"media"`
	Health string `json:"health,omitempty"`
	Temp   int    `json:"temp"`
	// FptLive: fpt-Live-Stick mit dieser Version ("?" = älter, ohne Versionseintrag)
	FptLive string `json:"fptLive,omitempty"`
	Table   *struct {
		Kind  string    `json:"kind"`
		Parts []partRow `json:"parts"`
	} `json:"table,omitempty"`
}

type partRow struct {
	Index int    `json:"index"`
	Start int64  `json:"start"`
	Size  int64  `json:"size"`
	Type  string `json:"type"`
	Name  string `json:"name,omitempty"`
	FS    string `json:"fs,omitempty"`
	Label string `json:"label,omitempty"`
	Boot  bool   `json:"boot,omitempty"`
}

func partRows(t *part.Table) []partRow {
	out := []partRow{}                              // nie null: die Oberfläche erwartet eine Liste (auch bei leerer Tabelle)
	if len(t.Partitions) == 0 && t.WholeFS != nil { // Dateisystem direkt auf dem Gerät (ohne Tabelle)
		size := t.WholeFS.Size
		if size <= 0 {
			size = int64(t.DiskSectors) * int64(t.SectorSize)
		}
		return []partRow{{Index: 0, Start: 0, Size: size, Type: "ganzes Laufwerk", FS: t.WholeFS.Type, Label: t.WholeFS.Label}}
	}
	for _, p := range t.Partitions {
		r := partRow{Index: p.Index, Start: int64(p.StartLBA) * int64(t.SectorSize), Size: int64(p.Sectors()) * int64(t.SectorSize), Type: p.TypeName, Name: p.Name, Boot: p.Bootable}
		if p.FS != nil {
			r.FS, r.Label = p.FS.Type, p.FS.Label
			if p.FS.Encrypted && r.FS == "" {
				r.FS = "verschlüsselt"
			}
		}
		out = append(out, r)
	}
	return out
}

func (s *guiServer) disks(w http.ResponseWriter, r *http.Request) {
	list, err := disk.List()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// Virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder) nur mit ?all=1 oder per Einstellung – echte zuerst.
	all := r.URL.Query().Get("all") == "1" || showVirtualDrives()
	list, hidden := disk.Visible(list, all)
	w.Header().Set("X-Hidden-Virtual", fmt.Sprint(hidden))
	// ?only=PFAD (mehrfach): nur diese Laufwerke lesen. ?brief=1: kein Laufwerk öffnen. Beides für die
	// automatische Erkennung – ein neu angesteckter Stick soll nicht alle anderen Platten aufwecken.
	if only := r.URL.Query()["only"]; len(only) > 0 {
		var l []disk.Info
		for _, d := range list {
			for _, p := range only {
				if d.Path == p {
					l = append(l, d)
					break
				}
			}
		}
		list = l
	}
	brief := r.URL.Query().Get("brief") == "1"
	out := make([]diskRow, len(list))
	samples := make([]monSample, len(list))
	var wg sync.WaitGroup
	for i, d := range list {
		out[i] = diskRow{Info: d, Media: d.MediaType(), Temp: -1}
		if brief {
			continue
		}
		wg.Add(1)
		go func(i int, d disk.Info) {
			defer wg.Done()
			dev, err := openRead(d.Path, false)
			if err != nil {
				return
			}
			defer dev.Close()
			if ok, v := liveMediumVersion(dev); ok {
				if v == "" {
					v = "?"
				}
				out[i].FptLive = v
			}
			if t, err := part.Read(dev); err == nil {
				out[i].Table = &struct {
					Kind  string    `json:"kind"`
					Parts []partRow `json:"parts"`
				}{t.Kind, partRows(t)}
			}
			if r.URL.Query().Get("smart") == "1" {
				if rep, err := smart.Read(dev); err == nil {
					out[i].Health, out[i].Temp = rep.Health, rep.TemperatureC
					if !d.Virtual && rep.Health != "UNBEKANNT" {
						samples[i] = newSample(d.Path, rep, &d)
					}
				}
			}
		}(i, d)
	}
	wg.Wait()
	rememberSmart(samples)
	writeJSON(w, out)
}

func (s *guiServer) diskDetail(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	dev, err := openRead(p, false)
	if err != nil {
		w.Header().Set("X-FPT-Grund", diskProblem(err))
		http.Error(w, err.Error(), 400)
		return
	}
	defer dev.Close()
	res := map[string]interface{}{"path": p, "size": dev.Size(), "sector": dev.SectorSize()}
	if inf := disk.FindInfo(p); inf != nil {
		res["info"] = inf
		res["media"] = inf.MediaType()
	}
	if t, err := part.Read(dev); err == nil {
		res["table"] = map[string]interface{}{"kind": t.Kind, "parts": partRows(t), "problems": t.Problems}
	} else {
		res["tableError"] = err.Error()
	}
	if r.URL.Query().Get("smart") == "1" {
		if rep, err := smart.Read(dev); err == nil {
			res["smart"] = rep
		} else {
			res["smartError"] = err.Error()
		}
	}
	writeJSON(w, res)
}

// ---------- Dateiauswahl ----------

func (s *guiServer) browse(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	home, _, _ := defaultDirs()
	if dir == "" {
		dir = home
	}
	dir = filepath.Clean(dir)
	for i := 0; i < 64 && !dirExists(dir); i++ { // nicht vorhanden: nächster existierender Elternordner
		p := filepath.Dir(dir)
		if p == dir {
			dir = home
			break
		}
		dir = p
	}
	type ent struct {
		Name  string    `json:"name"`
		Path  string    `json:"path"`
		Dir   bool      `json:"dir"`
		Size  int64     `json:"size"`
		MTime time.Time `json:"mtime"`
	}
	var roots []ent
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			p := string(c) + `:\`
			if _, err := os.Stat(p); err == nil {
				roots = append(roots, ent{Name: string(c) + ":", Path: p, Dir: true})
			}
		}
	} else {
		roots = append(roots, ent{Name: "/", Path: "/", Dir: true})
		for _, m := range []string{"/media", "/mnt", "/run/media", "/Volumes"} {
			if dirExists(m) {
				roots = append(roots, ent{Name: m, Path: m, Dir: true})
			}
		}
	}
	roots = append([]ent{{Name: "Persönlicher Ordner", Path: home, Dir: true}}, roots...)
	list, err := os.ReadDir(dir)
	res := map[string]interface{}{"dir": dir, "parent": filepath.Dir(dir), "roots": roots}
	if err != nil {
		res["error"] = err.Error()
		writeJSON(w, res)
		return
	}
	var out []ent
	for _, e := range list {
		if strings.HasPrefix(e.Name(), ".") && r.URL.Query().Get("hidden") != "1" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		isDir := e.IsDir()
		if info.Mode()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, ent{Name: e.Name(), Path: filepath.Join(dir, e.Name()), Dir: isDir, Size: info.Size(), MTime: info.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	res["entries"] = out
	writeJSON(w, res)
}

// tempFile speichert Text (z. B. eine Dateiauswahl) und liefert den Pfad.
func (s *guiServer) tempFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	name, err := writeTemp(s.tmp, "auswahl-*.txt", b)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]string{"path": name})
}

// jobEnvVars lässt nur bekannte Variablen für Aufträge zu (Geheimnisse nie in der Befehlszeile).
func jobEnvVars(env map[string]string) ([]string, error) {
	var out []string
	for k, v := range env {
		switch k {
		case "FPT_KEY", "FPT_KEY2", "FPT_KEYFILE", "FPT_TOKEN", "FPT_OPAL_PASSWORD", "FPT_FALL", "FPT_LANG", "FPT_BASIS", "FPT_SMTP_USER", "FPT_SMTP_PASSWORD", "FPT_KENNWORT", expectEnv:
			if v != "" {
				out = append(out, k+"="+v)
			}
		default:
			return nil, fmt.Errorf("Variable nicht erlaubt: %s", k)
		}
	}
	return out, nil
}

// preview stellt eine gefundene Datei (höchstens 20 MB) in einen Zwischenordner wieder her und
// liefert sie zur Ansicht – ohne etwas am Quelllaufwerk zu verändern.
func (s *guiServer) preview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct {
		Dev, Member, Key, Part, Sector, Snapshot, ApfsVol string
		Env                                               map[string]string
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Dev == "" || req.Key == "" {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	extra, err := jobEnvVars(req.Env)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	dir, err := os.MkdirTemp(s.tmp, "vorschau-")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer os.RemoveAll(dir)
	sel := filepath.Join(dir, "auswahl.txt")
	_ = os.WriteFile(sel, []byte(req.Key), 0o600)
	out := filepath.Join(dir, "datei")
	exe, _ := os.Executable()
	args := []string{"--no-color", "--yes", "undelete", req.Dev, "--all", "--select", sel, "--out", out, "--limit", "20M"}
	if req.Member != "" {
		args = append(args, "--member", req.Member)
	}
	if req.Part != "" {
		args = append(args, "--part="+req.Part)
	}
	if req.Sector != "" {
		args = append(args, "--sector-size="+req.Sector)
	}
	if req.Snapshot != "" {
		args = append(args, "--snapshot", req.Snapshot)
	}
	if req.ApfsVol != "" {
		args = append(args, "--apfs-volume", req.ApfsVol)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(append(os.Environ(), "FPT_NO_ELEVATE=1", "FPT_GUI=1"), extra...)
	hideWindow(cmd)
	msg, runErr := cmd.CombinedOutput()
	var file string
	_ = filepath.Walk(out, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && file == "" {
			file = p
		}
		return nil
	})
	if file == "" {
		m := strings.TrimSpace(string(msg))
		if runErr != nil && m == "" {
			m = runErr.Error()
		}
		http.Error(w, "Vorschau nicht möglich: "+lastLine(m), 422)
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(file)))
	if ct == "" || strings.HasPrefix(ct, "application/octet") {
		ct = http.DetectContentType(b)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox") // Vorschau darf nichts ausführen
	w.Header().Set("X-FPT-Name", url.PathEscape(filepath.Base(file)))
	w.Write(b)
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

var historyMu sync.Mutex

// ---------- Aufträge ausführen ----------

// jobRequest: ein Auftrag, wie ihn die Oberfläche schickt.
type jobRequest struct {
	Args  []string          `json:"args"`
	Env   map[string]string `json:"env"` // Geheimnisse (Kennwort, Token) – nie in der Befehlszeile
	Title string            `json:"title"`
	JSON  bool              `json:"json"`
	Kind  string            `json:"kind"`
	Meta  map[string]string `json:"meta"`
}

func (s *guiServer) run(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req jobRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || len(req.Args) == 0 {
		http.Error(w, "ungültige Anfrage", 400)
		return
	}
	lang := req.Env["FPT_LANG"] // Sprache der Browser-Oberfläche – Ablehnungen in derselben Sprache melden
	if lang == "" {
		lang = ui.Lang
	}
	c := find(req.Args[0])
	if c == nil || c.name == "gui" || c.name == "menu" {
		http.Error(w, ui.TEFor(lang, "Befehl nicht erlaubt"), 400)
		return
	}
	if c.name == "rescue" {
		if err := req.hideRescueToken(c); err != nil {
			http.Error(w, ui.TEFor(lang, err.Error()), 400)
			return
		}
	}
	if err := rightsAllow(s.rights, req.Args); err != nil {
		http.Error(w, ui.TEFor(lang, err.Error()), 403)
		return
	}
	j, err := s.newJob(c, &req)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	release, err := s.reserveWriteTargets(j.ID, j.Title, guiWritePaths(c, req.Args))
	if err != nil {
		http.Error(w, ui.TEFor(lang, err.Error()), http.StatusConflict)
		return
	}
	if err := s.startJob(j, c, release); err != nil {
		release()
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]string{"id": j.ID})
}

// hideRescueToken nimmt das Token einer Netzwerkquelle aus Befehlszeile und Titel und gibt es über die Umgebung weiter.
func (req *jobRequest) hideRescueToken(c *command) error {
	pos, _, _ := guiRescueArgs(c, req.Args)
	if len(pos) == 0 || !isRescueNetworkSource(pos[0]) {
		return nil
	}
	address, token, err := networkRescueAddress(pos[0])
	if err != nil {
		return err
	}
	for i, arg := range req.Args[1:] {
		if arg == pos[0] {
			req.Args[i+1] = address
		}
	}
	req.Title = strings.ReplaceAll(req.Title, pos[0], address)
	if token != "" {
		if req.Env == nil {
			req.Env = make(map[string]string)
		}
		req.Env["FPT_TOKEN"] = token
	}
	return nil
}

func (s *guiServer) newJob(c *command, req *jobRequest) (*job, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	extra, err := jobEnvVars(req.Env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, append([]string{"--no-color", "--yes"}, req.Args...)...)
	cmd.Env = append(os.Environ(), "FPT_PROGRESS=json", "FPT_NO_ELEVATE=1", "FPT_GUI=1")
	cmd.Env = append(cmd.Env, extra...)
	// Rechtestufe zuletzt anhängen (bei doppelten Namen gilt der letzte Eintrag): Der Auftrag setzt sie
	// beim tatsächlichen Schreiben selbst durch, auch wenn die Vorprüfung ein Ziel nicht erkennt.
	cmd.Env = append(cmd.Env, "FPT_RIGHTS="+s.rights)
	hideWindow(cmd)
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	line := "fpt " + strings.Join(req.Args, " ")
	j := &job{ID: hex.EncodeToString(b), Title: req.Title, Args: req.Args, Started: time.Now(), JSON: req.JSON, Kind: req.Kind, Meta: req.Meta, cmd: cmd}
	if j.Title == "" {
		j.Title = line
	}
	if c.name == "rescue" {
		j.Kind = c.name
	}
	j.addLine("$ " + line)
	return j, nil
}

// startJob startet den Auftrag und liest seine Ausgabe mit; release gibt am Ende die Ziellaufwerke frei.
func (s *guiServer) startJob(j *job, c *command, release func()) error {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	j.cmd.Stdout, j.cmd.Stderr = outW, errW
	if err := j.attachStop(); err != nil {
		return err
	}
	if err := j.cmd.Start(); err != nil {
		return err
	}
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.order = append(s.order, j.ID)
	s.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); j.follow(outR, true, c.name == "rescue") }()
	go func() { defer wg.Done(); j.follow(errR, false, false) }()
	go func() {
		err := j.cmd.Wait()
		outW.Close()
		errW.Close()
		wg.Wait()
		j.mu.Lock()
		defer j.mu.Unlock()
		s.captureRescueMap(j)
		release()
		j.Done = true
		j.Ended = time.Now()
		if err != nil {
			j.Code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				j.Code = ee.ExitCode()
			}
		}
		j.notify()
		s.remember(j)
	}()
	return nil
}

// follow liest die Ausgabe eines Auftrags Zeile für Zeile, bis sie endet.
func (j *job) follow(rd io.Reader, isStdout, rescue bool) {
	br := bufio.NewReaderSize(rd, 1<<16)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			j.mu.Lock()
			j.take(strings.TrimRight(line, "\r\n"), isStdout, rescue)
			j.notify()
			j.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// take ordnet eine Zeile ein: Fortschritt, Bericht, JSON-Ergebnis oder Text. j.mu ist gesperrt.
func (j *job) take(line string, isStdout, rescue bool) {
	switch {
	case strings.HasPrefix(line, ui.ProgressPrefix):
		var items []json.RawMessage
		if json.Unmarshal([]byte(line[len(ui.ProgressPrefix):]), &items) == nil {
			j.Progress = items
		}
	case rescue && strings.HasPrefix(line, rescueReportPrefix):
		var report rescueJobReport
		if json.Unmarshal([]byte(strings.TrimPrefix(line, rescueReportPrefix)), &report) == nil {
			j.rescue = &report
		}
	case isStdout && j.JSON:
		j.result.WriteString(line)
		j.result.WriteByte('\n')
	default:
		// Wagenrücklauf-Zeilen (Textbalken) auf den letzten Stand reduzieren
		if i := strings.LastIndex(line, "\r"); i >= 0 {
			line = line[i+1:]
		}
		j.addLine(line)
	}
}

func (s *guiServer) listJobs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	ids := append([]string(nil), s.order...)
	s.mu.Unlock()
	var out []map[string]interface{}
	for i := len(ids) - 1; i >= 0; i-- {
		s.mu.Lock()
		j := s.jobs[ids[i]]
		s.mu.Unlock()
		if j == nil {
			continue
		}
		j.mu.Lock()
		last := ""
		if len(j.lines) > 0 {
			last = j.lines[len(j.lines)-1]
		}
		out = append(out, map[string]interface{}{"id": j.ID, "title": j.Title, "args": j.Args, "started": j.Started, "ended": j.Ended,
			"done": j.Done, "code": j.Code, "progress": j.Progress, "kind": j.Kind, "meta": j.Meta, "last": last})
		j.mu.Unlock()
	}
	if out == nil {
		out = []map[string]interface{}{}
	}
	writeJSON(w, out)
}

func (s *guiServer) jobByID(r *http.Request) *job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[r.URL.Query().Get("id")]
}

func (s *guiServer) getJob(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	res := map[string]interface{}{"id": j.ID, "title": j.Title, "args": j.Args, "started": j.Started, "ended": j.Ended,
		"done": j.Done, "code": j.Code, "progress": j.Progress, "kind": j.Kind, "meta": j.Meta, "lines": j.lines}
	if j.Done && j.rescue != nil {
		res["rescue"] = j.rescue
	}
	if j.JSON && j.Done {
		res["result"] = json.RawMessage(bytes.TrimSpace(j.result.Bytes()))
		if !json.Valid(res["result"].(json.RawMessage)) {
			res["result"] = nil
		}
	}
	writeJSON(w, res)
}

func (s *guiServer) stream(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming nicht unterstützt", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan struct{}, 1)
	j.mu.Lock()
	j.subs = append(j.subs, ch)
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		for i, sub := range j.subs {
			if sub == ch {
				j.subs = append(j.subs[:i], j.subs[i+1:]...)
				break
			}
		}
	}()
	sent := 0
	for {
		j.mu.Lock()
		if sent > len(j.lines) {
			sent = 0
		}
		lines := append([]string(nil), j.lines[sent:]...)
		sent = len(j.lines)
		prog, _ := json.Marshal(j.Progress)
		done, code := j.Done, j.Code
		j.mu.Unlock()
		for _, l := range lines {
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "event: line\ndata: %s\n\n", b)
		}
		fmt.Fprintf(w, "event: progress\ndata: %s\n\n", prog)
		if done {
			fmt.Fprintf(w, "event: done\ndata: %d\n\n", code)
			fl.Flush()
			return
		}
		fl.Flush()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *guiServer) stop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	j := s.jobByID(r)
	if j == nil || j.cmd == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	j.stop()
	io.WriteString(w, "ok")
}

func (s *guiServer) forget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.URL.Query().Get("id")
	if j := s.jobs[id]; j != nil {
		j.mu.Lock()
		done := j.Done
		j.mu.Unlock()
		if done {
			go forgetHistory(id)
			if j.rescue != nil && j.rescue.HasMap {
				_ = os.Remove(s.rescueSnapshotPath(id))
			}
			delete(s.jobs, id)
			for i, x := range s.order {
				if x == id {
					s.order = append(s.order[:i], s.order[i+1:]...)
					break
				}
			}
		}
	}
	io.WriteString(w, "ok")
}

func (s *guiServer) heartbeat(w http.ResponseWriter, r *http.Request) {
	s.lastBeat.Store(time.Now().UnixMilli())
	atomic.AddInt32(&s.beats, 1)
	writeJSON(w, map[string]int{"active": s.activeJobs()})
}

// bye: Die Seite wird verlassen (Fenster geschlossen oder neu geladen) – per navigator.sendBeacon.
func (s *guiServer) bye(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	s.byeAt.Store(time.Now().UnixMilli())
	io.WriteString(w, "ok")
}

func (s *guiServer) quitH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	io.WriteString(w, "ok")
	go func() {
		time.Sleep(300 * time.Millisecond)
		select {
		case <-s.quit:
		default:
			close(s.quit)
		}
	}()
}

// powerH startet das Live-System neu oder schaltet es aus (nur Live-System, nur mit Rechtestufe „alles“).
func (s *guiServer) powerH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	var req struct{ What string }
	_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	if req.What != "reboot" && req.What != "poweroff" {
		http.Error(w, "reboot oder poweroff", 400)
		return
	}
	if !runningLive() {
		http.Error(w, ui.T("nur im fpt-Live-System – sonst bitte über das Betriebssystem neu starten bzw. ausschalten"), 403)
		return
	}
	if r := s.rights; r != "" && rightsLevels[r] < 3 {
		http.Error(w, "nicht erlaubt: Neustart/Ausschalten braucht die Rechtestufe „alles“", 403)
		return
	}
	io.WriteString(w, "ok")
	go func() {
		time.Sleep(500 * time.Millisecond) // Antwort noch zustellen
		s.stopAll(30 * time.Second)        // Mapdatei, Fortsetzungsstand
		_ = livePower(req.What)
	}()
}

// ---------- Zertifikate ----------

func (s *guiServer) certDir(r *http.Request) string {
	if d := r.URL.Query().Get("dir"); d != "" {
		return filepath.Clean(d)
	}
	_, d, _ := defaultDirs()
	return d
}

// certRow ist eine Zeile der Zertifikatsliste.
type certRow struct {
	File       string    `json:"file"`
	HTML       string    `json:"html,omitempty"`
	PDF        string    `json:"pdf,omitempty"`
	Kind       string    `json:"kind"`
	Created    time.Time `json:"created"`
	Result     string    `json:"result"`
	Standard   string    `json:"standard"`
	Device     string    `json:"device"`
	Serial     string    `json:"serial"`
	Operator   string    `json:"operator"`
	Customer   string    `json:"customer"`
	Valid      bool      `json:"valid"`
	Seq        int       `json:"seq,omitempty"`
	ChainErr   string    `json:"chain_err,omitempty"`
	Confidence string    `json:"confidence,omitempty"`
	Level      string    `json:"level,omitempty"` // Einstufung nach NIST SP 800-88 Rev. 2 / IEEE 2883
	Timestamp  string    `json:"timestamp,omitempty"`
	TSBad      bool      `json:"ts_bad,omitempty"`
	Smart      string    `json:"smart,omitempty"`
	HPA        string    `json:"hpa,omitempty"`
	DCO        string    `json:"dco,omitempty"`
}

func (s *guiServer) certs(w http.ResponseWriter, r *http.Request) {
	dir := s.certDir(r)
	if real := realDir(dir); real != "" {
		s.mu.Lock()
		if s.certDirs == nil {
			s.certDirs = map[string]bool{}
		}
		s.certDirs[real] = true
		s.mu.Unlock()
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit")) // Übersicht: nur die neuesten, ohne Prüfkette
	if limit > 0 {
		files = newestFiles(files, limit)
	}
	out := []certRow{}
	// Prüfkette des Ordners einmal auswerten → Nr. und etwaige Bruchstelle je Datei.
	chainSeq := map[string]int{}
	chainErr := map[string]string{}
	chainIntact := false
	chainLen := 0
	if limit > 0 {
		// Prüfkette nur auf der Zertifikatsseite
	} else if entries, intact, err := cert.VerifyChain(dir, ""); err == nil && len(entries) > 0 {
		chainIntact, chainLen = intact, len(entries)
		for _, e := range entries {
			chainSeq[e.File] = e.Seq
			chainErr[e.File] = e.Problem
		}
	}
	for _, f := range files {
		rw, ok := readCertRow(f)
		if !ok {
			continue
		}
		rw.Seq, rw.ChainErr = chainSeq[f], chainErr[f]
		out = append(out, rw)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	writeJSON(w, map[string]interface{}{"dir": dir, "certs": out, "chainIntact": chainIntact, "chainLen": chainLen})
}

// readCertRow liest und prüft ein Zertifikat; false, wenn die Datei keines ist.
func readCertRow(f string) (rw certRow, ok bool) {
	b, err := os.ReadFile(f)
	if err != nil {
		return rw, false
	}
	var env cert.Envelope
	if json.Unmarshal(b, &env) != nil || len(env.Payload) == 0 {
		return rw, false
	}
	var p cert.Payload
	if json.Unmarshal(env.Payload, &p) != nil {
		return rw, false
	}
	rw = certRow{File: f, Kind: p.Kind, Created: p.Created, Result: p.Result, Standard: p.Standard, Operator: p.Operator, Customer: p.Customer}
	if p.Device != nil {
		rw.Device, rw.Serial = p.Device.Model, p.Device.Serial
		rw.HPA, rw.DCO = p.Device.HPA, p.Device.DCO
		if b, a := p.Device.SmartBefore, p.Device.SmartAfter; b != nil && a != nil {
			rw.Smart = fmt.Sprintf("%s → %s (defekte Sektoren %d/%d → %d/%d)", b.Health, a.Health, b.Reallocated, b.Pending, a.Reallocated, a.Pending)
		} else if p.Device.SmartHealth != "" {
			rw.Smart = p.Device.SmartHealth
		}
	}
	for _, kv := range p.Summary {
		if kv.K == "Statistische Konfidenz" {
			rw.Confidence = kv.V
		}
	}
	if c := p.Compliance; c != nil && c.Level != "" {
		rw.Level = c.Level
		if c.Technique != "" {
			rw.Level += " – " + c.Technique
		}
	}
	if inf, err := checkTimestamp(f, ""); err != nil {
		rw.Timestamp, rw.TSBad = err.Error(), true
	} else if inf != nil {
		rw.Timestamp = inf.Time.Format("02.01.2006 15:04:05") + " UTC · " + inf.Signer
	}
	if _, _, err := cert.Verify(f, ""); err == nil {
		rw.Valid = true
	}
	if h := strings.TrimSuffix(f, ".json") + ".html"; fileExistsApp(h) {
		rw.HTML = h
	}
	if pf := strings.TrimSuffix(f, ".json") + ".pdf"; fileExistsApp(pf) {
		rw.PDF = pf
	}
	return rw, true
}

func fileExistsApp(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// certFile liefert eine Zertifikatsdatei (nur .pdf/.html/.json/.txt) – und nur aus dem
// Standard-Zertifikatsordner oder einem Ordner, den die Oberfläche zuvor über /api/certs
// gelistet hat. Verknüpfungen werden aufgelöst, bevor geprüft wird; nur normale Dateien.
// HTML läuft in einer Sandbox ohne Skripte (eigener Ursprung): eine untergeschobene Seite
// kann so weder die Oberfläche noch ihren Zugangsschlüssel erreichen.
// Mit ?download=1 (bei PDF immer) wird die Datei zum Herunterladen angeboten.
func (s *guiServer) certFile(w http.ResponseWriter, r *http.Request) {
	p := filepath.Clean(r.URL.Query().Get("path"))
	ext := strings.ToLower(filepath.Ext(p))
	ct := map[string]string{".pdf": "application/pdf", ".html": "text/html; charset=utf-8", ".json": "application/json", ".txt": "text/plain; charset=utf-8"}[ext]
	if ct == "" || !strings.Contains(strings.ToLower(filepath.Base(p)), "zertifikat") || !s.inCertDir(p) {
		http.Error(w, "nicht erlaubt", 403)
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	// PDF immer als Download; andere Formate auf Wunsch (?download=1).
	if ext == ".pdf" || r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(p)+`"`)
	}
	w.Write(b)
}

// realDir: absoluter Ordner mit aufgelösten Verknüpfungen ("" wenn es ihn nicht gibt).
func realDir(d string) string {
	a, err := filepath.Abs(d)
	if err != nil {
		return ""
	}
	r, err := filepath.EvalSymlinks(a)
	if err != nil {
		return ""
	}
	return r
}

// inCertDir: p ist eine normale Datei direkt in einem erlaubten Zertifikatsordner.
func (s *guiServer) inCertDir(p string) bool {
	a, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false
	}
	if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
		return false
	}
	dir := filepath.Dir(real)
	_, def, _ := defaultDirs()
	if dir == realDir(def) {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.certDirs[dir]
}

// datamapHTML liefert die Karte eines fertigen Datenkarten-Auftrags – nur die Datei, die dieser
// Auftrag selbst geschrieben hat (Pfad aus seinen Argumenten), keine beliebigen Dateien.
func (s *guiServer) datamapHTML(w http.ResponseWriter, r *http.Request) {
	j := s.jobByID(r)
	if j == nil {
		http.Error(w, "unbekannter Auftrag", 404)
		return
	}
	j.mu.Lock()
	args, done, code := append([]string(nil), j.Args...), j.Done, j.Code
	j.mu.Unlock()
	path := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--html" {
			path = args[i+1]
		}
	}
	// Nur nach erfolgreichem Ende: dann hat dieser Auftrag die Datei eben selbst geschrieben.
	if len(args) == 0 || args[0] != "datamap" || !done || code != 0 || path == "" {
		http.Error(w, "keine Datenkarte", 404)
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Nur in der eigenen Oberfläche einbettbar (Auftragsansicht), sonst wie überall gesperrt.
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'self'")
	w.Write(b)
}

// updateCheck fragt die Update-Quelle ab und meldet, ob eine neuere Version vorliegt.
// Die Prüfung läuft nur auf Anfrage (Knopf in der Oberfläche), nie von selbst.
func (s *guiServer) updateCheck(w http.ResponseWriter, r *http.Request) {
	info, err := checkUpdate("")
	if err != nil {
		writeJSON(w, map[string]interface{}{"error": err.Error(), "current": fpt.Version})
		return
	}
	writeJSON(w, info)
}

// guiResumeEnv übergibt beim Neustart nach dem Aktualisieren Adresse, Zugangsschlüssel und
// Arbeitsordner (durch Tabulator getrennt) an die neue Fassung.
const guiResumeEnv = "FPT_GUI_RESUME"

// listenRetry: Nach einem Neustart kann die alte Fassung den Port noch kurz belegen (Windows).
func listenRetry(addr string, retry bool) (net.Listener, error) {
	deadline := time.Now().Add(15 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil || !retry || time.Now().After(deadline) {
			return ln, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// restartH startet die Oberfläche mit der (eben aktualisierten) Programmdatei neu.
func (s *guiServer) restartH(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST erwartet", 405)
		return
	}
	if s.restart == nil {
		writeJSON(w, map[string]string{"error": ui.T("Neustart hier nicht möglich – fpt bitte von Hand neu starten.")})
		return
	}
	if n := s.activeJobs(); n > 0 {
		writeJSON(w, map[string]string{"error": fmt.Sprintf(ui.T("Neustart danach. Noch laufende Aufträge: %d"), n)})
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if err := s.restart(); err != nil {
			ui.Warn("Neustart fehlgeschlagen: %v", err)
		}
	}()
}

// randHex: n Zufallsbytes als Hex (Nonce für die CSP).
func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tokenEqual vergleicht Zugangsschlüssel in konstanter Zeit (keine Rückschlüsse über die Antwortzeit).
func tokenEqual(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
