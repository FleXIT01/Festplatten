package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "monitor", aliases: []string{"ueberwachen", "überwachen"}, group: "Diagnose",
		short: "Laufwerke dauerhaft überwachen: Temperatur, defekte Sektoren, Zustand – mit Verlauf und Warnung",
		usage: `monitor [GERÄT ...] [--interval 60] [--log DATEI] [--once] [--max-temp 55] [--json]
       Ohne Geräte werden alle überwacht. Schreibt je Messung eine Zeile in die Verlaufsdatei (JSONL) und
       warnt, wenn Temperatur, neu zugewiesene oder schwebende Sektoren einen Schwellwert überschreiten.
       Läuft bis Strg+C; --once misst einmal (für eigene Zeitpläne/Cron).`,
		run: cmdMonitor})
}

type monSample struct {
	Time        time.Time `json:"time"`
	Device      string    `json:"device"`
	Model       string    `json:"model,omitempty"`
	Health      string    `json:"health"`
	HealthPct   int       `json:"health_percent"`
	Temperature int       `json:"temperature_c"`
	Reallocated int64     `json:"reallocated"`
	Pending     int64     `json:"pending"`
	PowerOnH    int64     `json:"power_on_hours"`
	Warnings    []string  `json:"warnings,omitempty"`
}

func cmdMonitor(args []string) error {
	c := find("monitor")
	fs := flags(c)
	interval := fs.Int("interval", 60, "Sekunden zwischen den Messungen")
	logPath := fs.String("log", "", "Verlaufsdatei (JSONL); Standard: <Zertifikatsordner>/fpt-smart-verlauf.jsonl")
	once := fs.Bool("once", false, "nur einmal messen (für Cron/Zeitplan)")
	maxTemp := fs.Int("max-temp", 55, "Warnung ab dieser Temperatur (°C)")
	asJSON := fs.Bool("json", false, "jede Messung als JSON ausgeben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *logPath == "" {
		dir := config.Load().CertDir
		if dir == "" {
			dir = "."
		}
		*logPath = filepath.Join(dir, "fpt-smart-verlauf.jsonl")
	}
	_ = os.MkdirAll(filepath.Dir(*logPath), 0o755)
	prev := map[string]monSample{}
	measure := func() {
		var targets []string
		if len(pos) > 0 {
			targets = pos
		} else {
			ds, _ := disk.List()
			for _, d := range ds {
				if d.Transport != "file" {
					targets = append(targets, d.Path)
				}
			}
		}
		for _, path := range targets {
			d, err := openRead(path, false)
			if err != nil {
				continue
			}
			r, err := smart.Read(d)
			d.Close()
			if err != nil {
				continue
			}
			s := monSample{Time: time.Now(), Device: path, Health: r.Health, HealthPct: r.HealthPct,
				Temperature: r.TemperatureC, Reallocated: r.Reallocated, Pending: r.Pending, PowerOnH: r.PowerOnHours}
			if inf := disk.InfoFor(path); inf != nil {
				s.Model = inf.Model
			}
			// Warnungen (auch bei Verschlechterung gegenüber der letzten Messung)
			if *maxTemp > 0 && r.TemperatureC >= *maxTemp {
				s.Warnings = append(s.Warnings, fmt.Sprintf("Temperatur %d °C ≥ %d °C", r.TemperatureC, *maxTemp))
			}
			if r.Pending > 0 {
				s.Warnings = append(s.Warnings, fmt.Sprintf("%d schwebende Sektoren", r.Pending))
			}
			if p, ok := prev[path]; ok && r.Reallocated > p.Reallocated {
				s.Warnings = append(s.Warnings, fmt.Sprintf("neu zugewiesene Sektoren gestiegen: %d → %d", p.Reallocated, r.Reallocated))
			} else if r.Reallocated > 0 {
				s.Warnings = append(s.Warnings, fmt.Sprintf("%d neu zugewiesene (defekte) Sektoren", r.Reallocated))
			}
			if r.Health != "" && r.Health != "GUT" && r.Health != "UNBEKANNT" {
				s.Warnings = append(s.Warnings, "Zustand: "+r.Health)
			}
			prev[path] = s
			// Verlauf schreiben
			if f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
				b, _ := json.Marshal(s)
				f.Write(append(b, '\n'))
				f.Close()
			}
			if *asJSON {
				b, _ := json.Marshal(s)
				ui.Printf("%s\n", b)
				continue
			}
			line := fmt.Sprintf("%s  %-16s  %s  %d°C  Zustand %s", s.Time.Format("15:04:05"), trunc(s.Model, 16), path, s.Temperature, s.Health)
			if len(s.Warnings) > 0 {
				ui.Warn("%s  ⚠ %v", line, s.Warnings)
			} else {
				ui.Info("%s", line)
			}
		}
	}
	if *once {
		measure()
		ui.OK("Verlauf: %s", *logPath)
		return nil
	}
	ui.Header("Laufwerksüberwachung")
	ui.Info("Messung alle %d s, Verlauf in %s – beenden mit Strg+C.", *interval, *logPath)
	measure()
	t := time.NewTicker(time.Duration(*interval) * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			if atomic.LoadInt32(&Stop) != 0 {
				return nil
			}
			measure()
		}
		if atomic.LoadInt32(&Stop) != 0 {
			return nil
		}
	}
}
