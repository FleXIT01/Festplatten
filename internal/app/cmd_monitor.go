package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "monitor", aliases: []string{"ueberwachen", "überwachen"}, group: "Diagnose",
		short: "Laufwerke dauerhaft überwachen: Temperatur, defekte Sektoren, Zustand – mit Verlauf und Warnung",
		usage: `monitor [GERÄT ...] [--interval 60] [--log DATEI] [--once] [--json]
               [--max-temp 55] [--max-realloc 0] [--max-pending 0] [--max-wear 90] [--min-health 0]
               [--mail-to ADRESSE[,ADRESSE]] [--smtp HOST:PORT] [--mail-from ADRESSE] [--mail-test]
       Ohne Geräte werden alle überwacht. Schreibt je Messung eine Zeile in die Verlaufsdatei (JSONL) und
       warnt bei Überschreiten der Schwellen und bei jeder Verschlechterung gegenüber der letzten Messung
       (neu zugewiesene Sektoren, nicht korrigierbare und CRC-Fehler, NVMe-Medienfehler, Reserve, Abnutzung).
       Mit --mail-to wird bei NEUEN Warnungen eine E-Mail geschickt (Anmeldung über die Umgebungsvariablen
       FPT_SMTP_USER und FPT_SMTP_PASSWORD; Port 465 = TLS, sonst STARTTLS). --mail-test schickt eine Probe.
       Läuft bis Strg+C; --once misst einmal (für eigene Zeitpläne/Cron) und vergleicht mit dem Verlauf.`,
		run: cmdMonitor})
}

const monitorLogName = "fpt-smart-verlauf.jsonl"

type monSample struct {
	Time        time.Time `json:"time"`
	Device      string    `json:"device"`
	Model       string    `json:"model,omitempty"`
	Serial      string    `json:"serial,omitempty"`
	Health      string    `json:"health"`
	HealthPct   int       `json:"health_percent"`
	Temperature int       `json:"temperature_c"`
	Reallocated int64     `json:"reallocated"`
	Pending     int64     `json:"pending"`
	PowerOnH    int64     `json:"power_on_hours"`
	Uncorrect   int64     `json:"uncorrectable,omitempty"`
	CRCErrors   int64     `json:"crc_errors,omitempty"`
	WearPct     int       `json:"nvme_used_percent,omitempty"`
	MediaErrors int64     `json:"nvme_media_errors,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
}

// newSample macht aus einem SMART-Bericht eine Messung für den Verlauf.
func newSample(path string, r *smart.Report, inf *disk.Info) monSample {
	s := monSample{Time: time.Now(), Device: path, Health: r.Health, HealthPct: r.HealthPct,
		Temperature: r.TemperatureC, Reallocated: r.Reallocated, Pending: r.Pending, PowerOnH: r.PowerOnHours,
		Uncorrect: r.Uncorrect, CRCErrors: r.CRCErrors}
	if r.NVMe != nil {
		s.WearPct = r.NVMe.PercentageUsed
		if r.NVMe.MediaErrors != nil && r.NVMe.MediaErrors.IsInt64() {
			s.MediaErrors = r.NVMe.MediaErrors.Int64()
		}
	}
	if inf != nil {
		s.Model, s.Serial = inf.Model, inf.Serial
	}
	return s
}

func cmdMonitor(args []string) error {
	c := find("monitor")
	fs := flags(c)
	interval := fs.Int("interval", 60, "Sekunden zwischen den Messungen")
	logPath := fs.String("log", "", "Verlaufsdatei (JSONL); Standard: <Zertifikatsordner>/fpt-smart-verlauf.jsonl")
	once := fs.Bool("once", false, "nur einmal messen (für Cron/Zeitplan)")
	maxTemp := fs.Int("max-temp", 55, "Warnung ab dieser Temperatur (°C)")
	maxRealloc := fs.Int64("max-realloc", 0, "Warnung, wenn mehr neu zugewiesene Sektoren (jeder Anstieg warnt immer)")
	maxPending := fs.Int64("max-pending", 0, "Warnung, wenn mehr schwebende Sektoren")
	maxWear := fs.Int("max-wear", 90, "NVMe-Abnutzung in %, ab der gewarnt wird (0 = aus)")
	minHealth := fs.Int("min-health", 0, "Gesamtzustand in %, unter dem gewarnt wird (0 = aus)")
	mailTo := fs.String("mail-to", "", "bei neuen Warnungen E-Mail an diese Adresse(n), durch Komma getrennt")
	smtpSrv := fs.String("smtp", "", "SMTP-Server HOST:PORT (z. B. smtp.example.com:587)")
	mailFrom := fs.String("mail-from", "", "Absenderadresse (Standard: fpt@RECHNERNAME)")
	mailTest := fs.Bool("mail-test", false, "nur eine Probe-E-Mail schicken")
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
		*logPath = filepath.Join(dir, monitorLogName)
	}
	if err := os.MkdirAll(filepath.Dir(*logPath), 0o755); err != nil {
		return err
	}
	m := &monitor{targets: pos, logPath: *logPath, asJSON: *asJSON, prev: lastSamples(*logPath), // auch per Zeitplan mit dem Verlauf vergleichen
		th:     monThresholds{MaxTemp: *maxTemp, MaxRealloc: *maxRealloc, MaxPending: *maxPending, MaxWear: *maxWear, MinHealth: *minHealth},
		alerts: map[string][]string{}, samples: map[string]monSample{},
		mail: mailConfig{From: *mailFrom, Server: *smtpSrv, User: os.Getenv("FPT_SMTP_USER"), Pass: os.Getenv("FPT_SMTP_PASSWORD")}}
	for _, a := range strings.Split(*mailTo, ",") {
		if a = strings.TrimSpace(a); a != "" {
			m.mail.To = append(m.mail.To, a)
		}
	}
	if (len(m.mail.To) > 0) != (m.mail.Server != "") {
		return fmt.Errorf("für E-Mails sind --mail-to und --smtp nötig")
	}
	if *mailTest {
		return testMail(m.mail)
	}
	if *once {
		m.measure()
		ui.OK("Verlauf: %s", *logPath)
		return nil
	}
	ui.Header("Laufwerksüberwachung")
	ui.Info("Messung alle %d s, Verlauf in %s – beenden mit Strg+C.", *interval, *logPath)
	for !stopped() {
		m.measure()
		next := time.Now().Add(time.Duration(*interval) * time.Second)
		for !stopped() && time.Now().Before(next) {
			time.Sleep(200 * time.Millisecond)
		}
	}
	return nil
}

func testMail(mc mailConfig) error {
	if !mc.enabled() {
		return fmt.Errorf("--mail-test braucht --mail-to und --smtp")
	}
	if err := sendMail(mc, "fpt: Probe-E-Mail der Laufwerksüberwachung", "Diese Probe zeigt: Warnungen von fpt monitor kommen an.\n"); err != nil {
		return fmt.Errorf("E-Mail: %v", err)
	}
	ui.OK("Probe-E-Mail an %s verschickt.", strings.Join(mc.To, ", "))
	return nil
}

// monitor ist ein Lauf von 'fpt monitor'.
type monitor struct {
	targets   []string // leer = alle Laufwerke
	logPath   string
	logFailed bool // Warnung dazu kam schon
	asJSON    bool
	th        monThresholds
	mail      mailConfig

	prev, samples map[string]monSample
	alerts        map[string][]string // neue Warnungen, die noch niemand per E-Mail bekommen hat
}

// measure misst jedes Laufwerk einmal und verschickt neue Warnungen.
func (m *monitor) measure() {
	targets := m.targets
	if len(targets) == 0 {
		ds, _ := disk.List()
		for _, d := range ds {
			if d.Transport != "file" && !d.Virtual { // Loop/Snap/Abbilder haben kein SMART
				targets = append(targets, d.Path)
			}
		}
	}
	for _, path := range targets {
		if stopped() {
			break
		}
		d, err := openRead(path, false)
		if err != nil {
			continue
		}
		r, err := smart.Read(d)
		d.Close()
		if err == nil {
			m.record(path, r)
		}
	}
	m.notify()
}

// record vergleicht mit der letzten Messung, schreibt den Verlauf und gibt die Messung aus.
func (m *monitor) record(path string, r *smart.Report) {
	s := newSample(path, r, disk.InfoFor(path))
	var before *monSample
	if p, ok := m.prev[path]; ok {
		before = &p
	}
	s.Warnings = monWarnings(&s, r, before, m.th)
	fresh := s.Warnings
	if before != nil {
		fresh = newWarnings(s.Warnings, before.Warnings)
	}
	if len(fresh) > 0 {
		m.alerts[path] = append(newWarnings(m.alerts[path], fresh), fresh...)
	}
	m.samples[path], m.prev[path] = s, s
	if err := appendJSONLine(m.logPath, s); err != nil && !m.logFailed {
		m.logFailed = true
		ui.Warn("Der Verlauf %s lässt sich nicht schreiben: %v", m.logPath, err)
	}
	if m.asJSON {
		b, _ := json.Marshal(s)
		ui.Printf("%s\n", b)
		return
	}
	line := fmt.Sprintf("%s  %-16s  %s  %d°C  Zustand %s", s.Time.Format("15:04:05"), trunc(s.Model, 16), path, s.Temperature, s.Health)
	if len(s.Warnings) > 0 {
		ui.Warn("%s  ⚠ %v", line, s.Warnings)
	} else {
		ui.Info("%s", line)
	}
}

// notify verschickt offene Warnungen. Klappt es nicht, kommen sie nach der nächsten Messung noch einmal dran.
func (m *monitor) notify() {
	if len(m.alerts) == 0 || !m.mail.enabled() {
		return
	}
	host := hostnameOr("?")
	subj := fmt.Sprintf("fpt: Laufwerkswarnung auf %s (%d Laufwerk(e))", host, len(m.alerts))
	if err := sendMail(m.mail, subj, alertBody(host, m.alerts, m.samples)); err != nil {
		ui.Err("Warn-E-Mail nicht verschickt: %v", err)
		return
	}
	m.alerts = map[string][]string{}
	ui.OK("Warn-E-Mail an %s verschickt.", strings.Join(m.mail.To, ", "))
}

// appendJSONLine hängt v als eine Zeile an die Datei an.
func appendJSONLine(path string, v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := openOutput(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
