package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "station", aliases: []string{"loeschstation"}, group: "Sicher löschen",
		short: "Löschstation: neu angeschlossene Laufwerke automatisch erkennen, löschen, Zertifikat und Etikett",
		usage: `station --confirm-station [--method auto] [--cert-dir DIR] [--settle 10] [--label] [--report fpts://…]
                [--operator NAME] [--customer K] [--exclude GERÄT …] [--count N]
       Alle beim Start vorhandenen Laufwerke bleiben unberührt. Jedes danach angeschlossene Laufwerk
       (Wechselrahmen, Docking-Station, USB) wird nach --settle Sekunden gelöscht – vorher entfernen bricht ab.
       Mehrere Laufwerke laufen gleichzeitig; nach „fertig – entnehmen“ ist der Platz wieder frei.`, run: cmdStation})
}

// stationDisks liefert die angeschlossenen Laufwerke (in Tests austauschbar).
var stationDisks = disk.List

// stationExe ist das Programm für die Löschaufträge (in Tests das Testprogramm selbst).
var stationExe = os.Executable

type stationSlot struct {
	info               disk.Info
	firstSeen, started time.Time
	state              string // wartet, löscht, fertig, fehler, entfernt
	pct                float64
	detail             string
}

func stationKey(d disk.Info) string { return d.Path + "|" + d.Serial + "|" + d.Instance }

// station ist eine laufende Löschstation. mu schützt slots und alles darin.
type station struct {
	exe      string // Programm für die Löschaufträge
	method   string
	certDir  string
	settle   int             // Sekunden zwischen Anschließen und Löschen
	wipeArgs []string        // Optionen für jeden Löschauftrag, ohne das Gerät
	initial  map[string]bool // beim Start vorhandene und ausgenommene Geräte: nie anfassen
	guarded  []disk.Info     // dieselben mit Seriennummer und Größe, falls sie neu angesteckt anders heißen
	told     map[string]bool // geschützte Laufwerke, die schon gemeldet sind
	tty      bool

	mu       sync.Mutex
	slots    map[string]*stationSlot
	finished int32 // nur über atomic
	wg       sync.WaitGroup
}

func cmdStation(args []string) error {
	c := find("station")
	fs := flags(c)
	method := fs.String("method", "auto", "Löschverfahren (auto = passend zur Laufwerksart)")
	verify := fs.String("verify", "last", "Verifikation (last/all/sample:10/none)")
	certDir := fs.String("cert-dir", "zertifikate", "Ordner für Zertifikate")
	settle := fs.Int("settle", 10, "Sekunden Wartezeit nach dem Anschließen (Entfernen bricht ab)")
	label := fs.Bool("label", true, "Etikett mit QR-Code je Laufwerk")
	report := fs.String("report", os.Getenv("FPT_REPORT"), "Zertifikate an die Zentrale melden (fpts://…)")
	operator := fs.String("operator", os.Getenv("FPT_OPERATOR"), "Bearbeiter")
	customer := fs.String("customer", "", "Kunde/Auftrag")
	count := fs.Int("count", 0, "nach N gelöschten Laufwerken beenden (0 = endlos)")
	confirm := fs.Bool("confirm-station", false, "bestätigt: jedes neu angeschlossene Laufwerk wird gelöscht")
	interval := fs.Duration("interval", 2*time.Second, "Abfrageintervall")
	var excl multiFlag
	fs.Var(&excl, "exclude", "Gerät nie löschen (mehrfach möglich)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if !*confirm {
		return fmt.Errorf("die Löschstation löscht JEDES neu angeschlossene Laufwerk – zum Starten --confirm-station angeben")
	}
	exe, err := stationExe()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*certDir, 0o755); err != nil {
		return err
	}
	list, err := stationDisks()
	if err != nil {
		return err
	}
	st := &station{exe: exe, method: *method, certDir: *certDir, settle: *settle,
		initial: map[string]bool{}, guarded: list, told: map[string]bool{}, slots: map[string]*stationSlot{}, tty: ui.IsTerminal(os.Stdout) && !ui.JSONProgress}
	for _, d := range list {
		st.initial[d.Path] = true
	}
	for _, x := range excl {
		st.initial[disk.ResolvePath(x)] = true
	}
	st.wipeArgs = []string{"--method", *method, "--verify", *verify, "--cert-dir", *certDir}
	if *method != "auto" {
		st.wipeArgs = append(st.wipeArgs, "--flash-passes") // für die Station ausdrücklich gewähltes Verfahren gilt als bestätigt
	}
	if *label {
		st.wipeArgs = append(st.wipeArgs, "--label")
	}
	for _, o := range [][2]string{{"--report", *report}, {"--operator", *operator}, {"--customer", *customer}} {
		if o[1] != "" {
			st.wipeArgs = append(st.wipeArgs, o[0], o[1])
		}
	}
	ui.Header("Löschstation")
	ui.Warn("Jedes NEU angeschlossene Laufwerk wird gelöscht, Wartezeit %d s (%s). Vorhandene Laufwerke bleiben unberührt: %d", *settle, *method, len(list))
	ui.Info("Zertifikate: %s · Beenden mit Strg+C", *certDir)
	for atomic.LoadInt32(&Stop) == 0 {
		if *count > 0 && int(atomic.LoadInt32(&st.finished)) >= *count {
			break
		}
		if list, err := stationDisks(); err == nil {
			st.scan(list)
		}
		if st.tty {
			st.draw()
		}
		time.Sleep(*interval)
	}
	st.wg.Wait()
	return st.summary()
}

// event meldet ein Ereignis als Zeile. Im Terminal zeigt stattdessen draw den Stand.
func (st *station) event(f string, a ...interface{}) {
	if !st.tty {
		ui.Info(f, a...)
	}
}

// isGuarded: Steckt hier ein Laufwerk, das beim Start schon da war? Nach einem Wackelkontakt oder Umstecken heißt
// es oft anders. Fehlt eine Seriennummer (manchmal kommt sie erst später), gelten gleiches Modell und gleiche
// Größe als dasselbe – lieber ein Laufwerk zu wenig löschen als das falsche. Das gilt auch bei anderer
// Seriennummer, solange das geschützte Laufwerk fehlt: Manche USB-Adapter melden je Buchse eine andere.
func (st *station) isGuarded(d disk.Info, list []disk.Info) bool {
	for _, g := range st.guarded {
		if g.Serial != "" && sameSerial(g.Serial, d.Serial) {
			return true
		}
		if g.Size == d.Size && g.Model == d.Model && (g.Serial == "" || d.Serial == "" || !stillThere(g, list)) {
			return true
		}
	}
	return false
}

// stillThere: Ist das beim Start gesehene Laufwerk g noch (oder wieder) erkennbar angeschlossen?
func stillThere(g disk.Info, list []disk.Info) bool {
	for _, d := range list {
		if g.Serial != "" && sameSerial(g.Serial, d.Serial) || d.Path == g.Path && d.Size == g.Size && d.Instance == g.Instance {
			return true
		}
	}
	return false
}

// scan gleicht die Plätze mit den angeschlossenen Laufwerken ab und startet fällige Löschungen.
func (st *station) scan(list []disk.Info) {
	now := time.Now()
	present := map[string]disk.Info{}
	for _, d := range list {
		if st.initial[d.Path] || d.System || d.Size <= 0 {
			continue
		}
		if st.isGuarded(d, list) {
			if !st.told[stationKey(d)] {
				st.told[stationKey(d)] = true
				st.event("%s: war beim Start schon angeschlossen (%s, %s) – wird nicht gelöscht", d.Path, d.Model, ui.SI(d.Size))
			}
			continue
		}
		present[stationKey(d)] = d
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, d := range present {
		s := st.slots[k]
		if s == nil {
			s = &stationSlot{info: d, firstSeen: now, state: "wartet"}
			st.slots[k] = s
			st.event("%s erkannt: %s, SN %s, %s – Löschen in %d s (jetzt entfernen bricht ab)", d.Path, d.Model, d.Serial, ui.SI(d.Size), st.settle)
		}
		if s.state == "wartet" {
			left := time.Duration(st.settle)*time.Second - now.Sub(s.firstSeen)
			s.detail = fmt.Sprintf(ui.T("Löschen in %d s – jetzt entfernen bricht ab"), int(left.Seconds()+0.99))
			if left <= 0 {
				s.state, s.started, s.detail = "löscht", now, ""
				st.wg.Add(1)
				st.event("%s: Löschen beginnt", d.Path)
				go st.wipe(s)
			}
		}
	}
	for k, s := range st.slots { // entfernte Laufwerke
		if _, ok := present[k]; ok {
			continue
		}
		switch s.state {
		case "wartet":
			st.event("%s entfernt – nicht gelöscht", s.info.Path)
			delete(st.slots, k)
		case "fertig", "fehler":
			delete(st.slots, k)
		case "löscht":
			s.detail = "Laufwerk während des Löschens entfernt!"
		}
	}
}

// wipe löscht ein Laufwerk in einem eigenen Prozess und hält den Fortschritt im Platz fest.
func (st *station) wipe(s *stationSlot) {
	defer st.wg.Done()
	// --expect: Gelöscht wird nur dieses eine Laufwerk, nicht was inzwischen unter seinem Namen steckt.
	cmd := exec.Command(st.exe, append([]string{"--yes", "--no-color", "--expect", expectArg(s.info), "wipe", s.info.Path}, st.wipeArgs...)...)
	cmd.Env = append(os.Environ(), "FPT_PROGRESS=json", "FPT_NO_ELEVATE=1")
	hideWindow(cmd)
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		st.mu.Lock()
		s.state, s.detail = "fehler", err.Error()
		st.mu.Unlock()
		return
	}
	last := st.follow(s, out)
	err := cmd.Wait()
	st.mu.Lock()
	if err == nil {
		s.state, s.pct = "fertig", 100
		s.detail = "fertig – entnehmen"
		atomic.AddInt32(&st.finished, 1)
	} else {
		s.state, s.detail = "fehler", last
	}
	state, det := s.state, s.detail
	st.mu.Unlock()
	st.event("%s: %s (%s)", s.info.Path, det, state)
}

// follow liest die Ausgabe eines Löschauftrags bis zum Ende und liefert die letzte Textzeile.
func (st *station) follow(s *stationSlot, out io.Reader) string {
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var last string
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, ui.ProgressPrefix) {
			var items []struct{ Done, Total int64 }
			if json.Unmarshal([]byte(strings.TrimPrefix(l, ui.ProgressPrefix)), &items) == nil && len(items) > 0 && items[0].Total > 0 {
				st.mu.Lock()
				s.pct = float64(items[0].Done) * 100 / float64(items[0].Total)
				st.mu.Unlock()
			}
			continue
		}
		if t := strings.TrimSpace(l); t != "" {
			last = t
		}
	}
	return last
}

// draw zeichnet die Übersicht im Terminal neu.
func (st *station) draw() {
	st.mu.Lock()
	defer st.mu.Unlock()
	var keys []string
	for k := range st.slots {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var rows [][]string
	for _, k := range keys {
		s := st.slots[k]
		text := s.detail
		switch s.state {
		case "löscht":
			text = ui.Tf("löscht %5.1f %%", s.pct)
		case "fertig":
			text = ui.Green(ui.T("✔ fertig – entnehmen"))
		case "fehler":
			text = ui.Red("✖ " + ui.TE(s.detail))
		}
		rows = append(rows, []string{s.info.Path, trunc(s.info.Model, 26), s.info.Serial, ui.SI(s.info.Size), text})
	}
	fmt.Print("\x1b[H\x1b[2J")
	ui.Header("Löschstation")
	ui.Printf("  %s · %s · %d fertig · Strg+C beendet\n\n", st.method, time.Now().Format("15:04:05"), atomic.LoadInt32(&st.finished))
	if len(rows) == 0 {
		ui.Printf("  %s\n", ui.T("Warte auf Laufwerke …"))
		return
	}
	ui.Table(os.Stdout, []string{"Gerät", "Modell", "Seriennr.", "Größe", "Status"}, rows)
}

// summary meldet das Ergebnis, wenn alle Löschungen beendet sind.
func (st *station) summary() error {
	st.mu.Lock()
	ok, bad := 0, 0
	for _, s := range st.slots {
		if s.state == "fertig" {
			ok++
		} else if s.state == "fehler" {
			bad++
		}
	}
	st.mu.Unlock()
	n := atomic.LoadInt32(&st.finished)
	ui.OK("Löschstation beendet: %d Laufwerk(e) gelöscht", n)
	if bad > 0 {
		return fmt.Errorf("%d Laufwerk(e) nicht erfolgreich gelöscht – Zertifikate und Ausgabe prüfen", bad)
	}
	if labels, _ := filepath.Glob(filepath.Join(st.certDir, "fpt-etikett-*.html")); len(labels) > 0 && ok > 0 {
		ui.Info("Etiketten: %s (alle zusammen: fpt cert label %s)", filepath.Join(st.certDir, "fpt-etikett-….html"), filepath.Join(st.certDir, "*.json"))
	}
	return nil
}
