package app

import (
	"bufio"
	"encoding/json"
	"fmt"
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

func stationKey(d disk.Info) string { return d.Path + "|" + d.Serial }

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
	initial := map[string]bool{}
	list, err := stationDisks()
	if err != nil {
		return err
	}
	for _, d := range list {
		initial[d.Path] = true
	}
	for _, x := range excl {
		initial[disk.ResolvePath(x)] = true
	}
	tty := ui.IsTerminal(os.Stdout) && !ui.JSONProgress
	ui.Header("Löschstation")
	ui.Warn("Jedes NEU angeschlossene Laufwerk wird nach %d s gelöscht (%s). Vorhandene %d Laufwerke bleiben unberührt.", *settle, *method, len(list))
	ui.Info("Zertifikate: %s · Beenden mit Strg+C", *certDir)
	var mu sync.Mutex
	slots := map[string]*stationSlot{}
	var finished int32
	var wg sync.WaitGroup
	event := func(f string, a ...interface{}) {
		if !tty {
			ui.Info(f, a...)
		}
	}
	start := func(s *stationSlot) {
		defer wg.Done()
		wargs := []string{"--yes", "--no-color", "wipe", s.info.Path, "--method", *method, "--verify", *verify, "--cert-dir", *certDir}
		if *method != "auto" {
			wargs = append(wargs, "--flash-passes") // für die Station ausdrücklich gewähltes Verfahren gilt als bestätigt
		}
		if *label {
			wargs = append(wargs, "--label")
		}
		if *report != "" {
			wargs = append(wargs, "--report", *report)
		}
		if *operator != "" {
			wargs = append(wargs, "--operator", *operator)
		}
		if *customer != "" {
			wargs = append(wargs, "--customer", *customer)
		}
		cmd := exec.Command(exe, wargs...)
		cmd.Env = append(os.Environ(), "FPT_PROGRESS=json", "FPT_NO_ELEVATE=1")
		hideWindow(cmd)
		out, _ := cmd.StdoutPipe()
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			mu.Lock()
			s.state, s.detail = "fehler", err.Error()
			mu.Unlock()
			return
		}
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		var last string
		for sc.Scan() {
			l := sc.Text()
			if strings.HasPrefix(l, ui.ProgressPrefix) {
				var items []struct{ Done, Total int64 }
				if json.Unmarshal([]byte(strings.TrimPrefix(l, ui.ProgressPrefix)), &items) == nil && len(items) > 0 && items[0].Total > 0 {
					mu.Lock()
					s.pct = float64(items[0].Done) * 100 / float64(items[0].Total)
					mu.Unlock()
				}
				continue
			}
			if t := strings.TrimSpace(l); t != "" {
				last = t
			}
		}
		err := cmd.Wait()
		mu.Lock()
		if err == nil {
			s.state, s.pct = "fertig", 100
			s.detail = "fertig – entnehmen"
			atomic.AddInt32(&finished, 1)
		} else {
			s.state, s.detail = "fehler", last
		}
		st, det := s.state, s.detail
		mu.Unlock()
		event("%s: %s (%s)", s.info.Path, det, st)
	}
	draw := func() {
		mu.Lock()
		defer mu.Unlock()
		var keys []string
		for k := range slots {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var rows [][]string
		for _, k := range keys {
			s := slots[k]
			st := s.detail
			switch s.state {
			case "löscht":
				st = ui.Tf("löscht %5.1f %%", s.pct)
			case "fertig":
				st = ui.Green(ui.T("✔ fertig – entnehmen"))
			case "fehler":
				st = ui.Red("✖ " + ui.TE(s.detail))
			}
			rows = append(rows, []string{s.info.Path, trunc(s.info.Model, 26), s.info.Serial, ui.SI(s.info.Size), st})
		}
		fmt.Print("\x1b[H\x1b[2J")
		ui.Header("Löschstation")
		ui.Printf("  %s · %s · %d fertig · Strg+C beendet\n\n", *method, time.Now().Format("15:04:05"), atomic.LoadInt32(&finished))
		if len(rows) == 0 {
			ui.Printf("  %s\n", ui.T("Warte auf Laufwerke …"))
			return
		}
		ui.Table(os.Stdout, []string{"Gerät", "Modell", "Seriennr.", "Größe", "Status"}, rows)
	}
	for atomic.LoadInt32(&Stop) == 0 {
		if *count > 0 && int(atomic.LoadInt32(&finished)) >= *count {
			break
		}
		list, err := stationDisks()
		if err == nil {
			now := time.Now()
			present := map[string]disk.Info{}
			for _, d := range list {
				if initial[d.Path] || d.System || d.Size <= 0 {
					continue
				}
				present[stationKey(d)] = d
			}
			mu.Lock()
			for k, d := range present {
				s := slots[k]
				if s == nil {
					s = &stationSlot{info: d, firstSeen: now, state: "wartet"}
					slots[k] = s
					event("%s erkannt: %s, SN %s, %s – Löschen in %d s (jetzt entfernen bricht ab)", d.Path, d.Model, d.Serial, ui.SI(d.Size), *settle)
				}
				if s.state == "wartet" {
					left := time.Duration(*settle)*time.Second - now.Sub(s.firstSeen)
					s.detail = fmt.Sprintf(ui.T("Löschen in %d s – jetzt entfernen bricht ab"), int(left.Seconds()+0.99))
					if left <= 0 {
						s.state, s.started, s.detail = "löscht", now, ""
						wg.Add(1)
						event("%s: Löschen beginnt", d.Path)
						go start(s)
					}
				}
			}
			for k, s := range slots { // entfernte Laufwerke
				if _, ok := present[k]; ok {
					continue
				}
				switch s.state {
				case "wartet":
					event("%s entfernt – nicht gelöscht", s.info.Path)
					delete(slots, k)
				case "fertig", "fehler":
					delete(slots, k)
				case "löscht":
					s.detail = "Laufwerk während des Löschens entfernt!"
				}
			}
			mu.Unlock()
		}
		if tty {
			draw()
		}
		time.Sleep(*interval)
	}
	wg.Wait()
	mu.Lock()
	ok, bad := 0, 0
	for _, s := range slots {
		if s.state == "fertig" {
			ok++
		} else if s.state == "fehler" {
			bad++
		}
	}
	mu.Unlock()
	n := atomic.LoadInt32(&finished)
	ui.OK("Löschstation beendet: %d Laufwerk(e) gelöscht", n)
	if bad > 0 {
		return fmt.Errorf("%d Laufwerk(e) nicht erfolgreich gelöscht – Zertifikate und Ausgabe prüfen", bad)
	}
	if labels, _ := filepath.Glob(filepath.Join(*certDir, "fpt-etikett-*.html")); len(labels) > 0 && ok > 0 {
		ui.Info("Etiketten: %s (alle zusammen: fpt cert label %s)", filepath.Join(*certDir, "fpt-etikett-….html"), filepath.Join(*certDir, "*.json"))
	}
	return nil
}
