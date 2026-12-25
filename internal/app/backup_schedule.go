package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/backup"
	"github.com/flexit01/festplatten/internal/ui"
)

// backupJob: ein geplanter Sicherungsauftrag. Liegt in einem nur für Administratoren lesbaren Ordner,
// das Kennwort (verschlüsselte Sicherungen) daneben in einer eigenen Datei (Rechte 0600).
type backupJob struct {
	Name    string           `json:"name"`
	Source  string           `json:"source"`
	Dir     string           `json:"dir"`
	Every   string           `json:"every"` // daily, hourly, weekly
	At      string           `json:"at"`    // HH:MM
	Day     string           `json:"day,omitempty"`
	All     bool             `json:"all,omitempty"`
	Keep    backup.Retention `json:"keep"`
	MailTo  string           `json:"mail_to,omitempty"`
	SMTP    string           `json:"smtp,omitempty"`
	MailFrm string           `json:"mail_from,omitempty"`
	Exe     string           `json:"exe"`
}

// jobDirOverride: für Tests.
var jobDirOverride string

func jobDir() string {
	if jobDirOverride != "" {
		return jobDirOverride
	}
	switch runtime.GOOS {
	case "windows":
		pd := os.Getenv("ProgramData")
		if pd == "" {
			pd = `C:\ProgramData`
		}
		return filepath.Join(pd, "fpt", "sicherung")
	case "darwin":
		return "/Library/Application Support/fpt/sicherung"
	}
	return "/etc/fpt/sicherung"
}

var jobNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

var weekdays = map[string]int{"mo": 1, "di": 2, "mi": 3, "do": 4, "fr": 5, "sa": 6, "so": 0,
	"mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6, "sun": 0}

var weekdayEN = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

func normEvery(s string) (string, error) {
	switch strings.ToLower(s) {
	case "", "täglich", "taeglich", "daily", "tag":
		return "daily", nil
	case "stündlich", "stuendlich", "hourly", "stunde":
		return "hourly", nil
	case "wöchentlich", "woechentlich", "weekly", "woche":
		return "weekly", nil
	}
	return "", fmt.Errorf("--every: täglich, stündlich oder wöchentlich")
}

func parseHHMM(s string) (int, int, error) {
	f := strings.Split(s, ":")
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("--at: Uhrzeit als HH:MM, z. B. 02:30")
	}
	h, e1 := strconv.Atoi(f[0])
	m, e2 := strconv.Atoi(f[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, fmt.Errorf("--at: Uhrzeit als HH:MM, z. B. 02:30")
	}
	return h, m, nil
}

func backupSchedule(args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "add", "neu":
		return scheduleAdd(args[1:])
	case "remove", "rm", "entfernen":
		if len(args) < 2 {
			return fmt.Errorf("Name fehlt: fpt backup schedule remove NAME")
		}
		return scheduleRemove(args[1])
	case "list", "ls", "liste":
		return scheduleList()
	}
	return fmt.Errorf("backup schedule add|list|remove")
}

func scheduleAdd(args []string) error {
	c := find("backup")
	fs := flags(c)
	every := fs.String("every", "täglich", "wie oft: täglich, stündlich, wöchentlich")
	at := fs.String("at", "02:30", "Uhrzeit HH:MM (stündlich: nur die Minute zählt)")
	day := fs.String("day", "mo", "Wochentag bei wöchentlich: mo, di, mi, do, fr, sa, so")
	all := fs.Bool("all", false, "auch freie Bereiche sichern")
	enc := fs.Bool("encrypt", false, "neuen Sicherungsordner verschlüsseln (Kennwort wird für die geplanten Läufe gespeichert)")
	var bf backupFlags
	addKeepFlags(fs, &bf, true)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 3 {
		return fmt.Errorf("Aufruf: fpt backup schedule add NAME QUELLE ORDNER [--every täglich] [--at 02:30]")
	}
	name := pos[0]
	if !jobNameRe.MatchString(name) {
		return fmt.Errorf("Name nur aus Buchstaben, Ziffern, - und _ (höchstens 40 Zeichen)")
	}
	ev, err := normEvery(*every)
	if err != nil {
		return err
	}
	if _, _, err := parseHHMM(*at); err != nil {
		return err
	}
	if _, ok := weekdays[strings.ToLower(*day)]; !ok {
		return fmt.Errorf("--day: mo, di, mi, do, fr, sa oder so")
	}
	if _, _, err := bf.mail(); err != nil {
		return err
	}
	if !isAdmin() && jobDirOverride == "" {
		return fmt.Errorf("Zeitpläne brauchen Administratorrechte (die Sicherung läuft dann als System-Dienst, auch ohne Anmeldung)")
	}
	dir, err := filepath.Abs(pos[2])
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	job := backupJob{Name: name, Source: pos[1], Dir: dir, Every: ev, At: *at, Day: strings.ToLower(*day), All: *all,
		Keep: bf.keep, MailTo: bf.mailTo, SMTP: bf.smtp, MailFrm: bf.mailFrm, Exe: exe}
	pw, err := schedulePassword(dir, *enc)
	if err != nil {
		return err
	}
	jf, err := writeJobFiles(job, pw)
	if err != nil {
		return err
	}
	if err := installSchedule(job, jf); err != nil {
		return fmt.Errorf("Zeitplan eintragen: %v", err)
	}
	ui.OK("Sicherung „%s“ geplant: %s – %s → %s", name, describeWhen(job), job.Source, job.Dir)
	if strings.HasPrefix(exe, "/tmp") || strings.Contains(strings.ToLower(exe), "download") {
		ui.Warn("fpt liegt unter %s – der Zeitplan ruft genau diese Datei auf. Am besten fpt vorher an einen festen Ort legen.", exe)
	}
	return nil
}

// schedulePassword legt den Sicherungsordner jetzt an bzw. öffnet ihn – so fallen Kennwortfehler sofort auf, nicht
// erst nachts – und liefert das Kennwort für die geplanten Läufe (leer: unverschlüsselt).
func schedulePassword(dir string, enc bool) (pw string, err error) {
	if backup.IsRepo(dir) {
		r, err := openRepo(dir)
		if err != nil {
			return "", err
		}
		if r.Encrypted() {
			pw = backup.Password()
			if pw == "" {
				pw = ui.ReadPassword(ui.T("Kennwort der Sicherung: "))
			}
		}
	} else {
		if enc {
			if pw, err = newPassword(); err != nil {
				return "", err
			}
		}
		if _, err := backup.Init(dir, pw, 0); err != nil {
			return "", err
		}
	}
	return pw, nil
}

// writeJobFiles schreibt Auftrag, Kennwort und Mail-Zugang so, dass nur Administratoren sie lesen können.
func writeJobFiles(job backupJob, pw string) (jf string, err error) {
	jd := jobDir()
	if err := os.MkdirAll(jd, 0o700); err != nil {
		return "", err
	}
	restrictDir(jd)
	b, _ := json.MarshalIndent(job, "", "  ")
	jf = filepath.Join(jd, job.Name+".json")
	if err := atomicfile.Write(jf, b, 0o600); err != nil {
		return "", err
	}
	pf := filepath.Join(jd, job.Name+".kennwort")
	if pw != "" {
		if err := atomicfile.Write(pf, []byte(pw), 0o600); err != nil {
			return "", err
		}
		ui.Warn("Das Kennwort liegt für die nächtlichen Läufe in %s – nur für Administratoren lesbar. Wer Administratorrechte hat, kann es lesen.", pf)
	} else {
		os.Remove(pf)
	}
	sf := filepath.Join(jd, job.Name+".smtp")
	if u, pw := os.Getenv("FPT_SMTP_USER"), os.Getenv("FPT_SMTP_PASSWORD"); job.MailTo != "" && (u != "" || pw != "") {
		b, _ := json.Marshal(map[string]string{"user": u, "pass": pw})
		if err := atomicfile.Write(sf, b, 0o600); err != nil {
			return "", err
		}
	} else {
		os.Remove(sf)
	}
	return jf, nil
}

func describeWhen(j backupJob) string {
	switch j.Every {
	case "hourly":
		_, m, _ := parseHHMM(j.At)
		return fmt.Sprintf(ui.T("stündlich zur Minute %02d"), m)
	case "weekly":
		return fmt.Sprintf(ui.T("wöchentlich am %s um %s"), strings.ToUpper(j.Day[:1])+j.Day[1:], j.At)
	}
	return fmt.Sprintf(ui.T("täglich um %s"), j.At)
}

func loadJobs() ([]backupJob, error) {
	es, err := os.ReadDir(jobDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []backupJob
	for _, e := range es {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(jobDir(), e.Name()))
		if err != nil {
			continue
		}
		var j backupJob
		if json.Unmarshal(b, &j) == nil && jobNameRe.MatchString(j.Name) {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Name < out[k].Name })
	return out, nil
}

func scheduleList() error {
	jobs, err := loadJobs()
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		ui.Info("Keine geplanten Sicherungen. Neu: fpt backup schedule add NAME QUELLE ORDNER")
		return nil
	}
	for _, j := range jobs {
		ui.Printf("  %-16s %-28s %s → %s\n", j.Name, describeWhen(j), j.Source, j.Dir)
		if r, err := backup.Open(j.Dir, readJobPassword(j.Name)); err == nil {
			if all, _ := r.Snapshots(); len(all) > 0 {
				ui.Printf("  %-16s %s %s\n", "", ui.T("letzter Stand:"), all[len(all)-1].When().Local().Format("02.01.2006 15:04"))
			}
		}
	}
	return nil
}

func readJobPassword(name string) string {
	b, err := os.ReadFile(filepath.Join(jobDir(), name+".kennwort"))
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\r\n")
}

func scheduleRemove(name string) error {
	if !jobNameRe.MatchString(name) {
		return fmt.Errorf("ungültiger Name")
	}
	jf := filepath.Join(jobDir(), name+".json")
	if _, err := os.Stat(jf); err != nil {
		return fmt.Errorf("keine geplante Sicherung „%s“ (Liste: fpt backup schedule list)", name)
	}
	if err := uninstallSchedule(name); err != nil {
		ui.Warn("Zeitplan austragen: %v", err)
	}
	os.Remove(filepath.Join(jobDir(), name+".kennwort"))
	os.Remove(filepath.Join(jobDir(), name+".smtp"))
	if err := os.Remove(jf); err != nil {
		return err
	}
	ui.OK("Geplante Sicherung „%s“ entfernt (der Sicherungsordner bleibt erhalten)", name)
	return nil
}

// backupRunJob: vom Zeitplan aufgerufen.
func backupRunJob(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("run-job DATEI")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var j backupJob
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	if pw := readJobPassword(j.Name); pw != "" {
		os.Setenv("FPT_KEY", pw)
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(args[0]), j.Name+".smtp")); err == nil {
		var m map[string]string
		if json.Unmarshal(b, &m) == nil {
			os.Setenv("FPT_SMTP_USER", m["user"])
			os.Setenv("FPT_SMTP_PASSWORD", m["pass"])
		}
	}
	ui.AssumeYes = true
	bf := backupFlags{keep: j.Keep, mailTo: j.MailTo, smtp: j.SMTP, mailFrm: j.MailFrm}
	return doBackup(j.Source, j.Dir, fmt.Sprintf(ui.T("geplant (%s)"), j.Name), j.All, false, false, bf)
}

// ---------- Eintragen in den Zeitplaner des Systems ----------

func unitName(name string) string { return "fpt-sicherung-" + name }

func systemdOnCalendar(j backupJob) string {
	h, m, _ := parseHHMM(j.At)
	switch j.Every {
	case "hourly":
		return fmt.Sprintf("*-*-* *:%02d:00", m)
	case "weekly":
		return fmt.Sprintf("%s *-*-* %02d:%02d:00", weekdayEN[weekdays[j.Day]], h, m)
	}
	return fmt.Sprintf("*-*-* %02d:%02d:00", h, m)
}

func cronLine(j backupJob, jf string) string {
	h, m, _ := parseHHMM(j.At)
	spec := fmt.Sprintf("%d %d * * *", m, h)
	switch j.Every {
	case "hourly":
		spec = fmt.Sprintf("%d * * * *", m)
	case "weekly":
		spec = fmt.Sprintf("%d %d * * %d", m, h, weekdays[j.Day])
	}
	return fmt.Sprintf("%s root %s backup run-job %s\n", spec, shellQuote(j.Exe), shellQuote(jf))
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func launchdPlist(j backupJob, jf string) string {
	h, m, _ := parseHHMM(j.At)
	cal := fmt.Sprintf("<key>Hour</key><integer>%d</integer><key>Minute</key><integer>%d</integer>", h, m)
	switch j.Every {
	case "hourly":
		cal = fmt.Sprintf("<key>Minute</key><integer>%d</integer>", m)
	case "weekly":
		cal += fmt.Sprintf("<key>Weekday</key><integer>%d</integer>", weekdays[j.Day])
	}
	esc := func(s string) string {
		return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>at.fpt.sicherung.` + j.Name + `</string>
<key>ProgramArguments</key><array><string>` + esc(j.Exe) + `</string><string>backup</string><string>run-job</string><string>` + esc(jf) + `</string></array>
<key>StartCalendarInterval</key><dict>` + cal + `</dict>
<key>StandardOutPath</key><string>/var/log/fpt-sicherung-` + j.Name + `.log</string>
<key>StandardErrorPath</key><string>/var/log/fpt-sicherung-` + j.Name + `.log</string>
</dict></plist>
`
}

func schtasksArgs(j backupJob, jf string) []string {
	tr := fmt.Sprintf(`"%s" backup run-job "%s"`, j.Exe, jf)
	a := []string{"/Create", "/F", "/TN", `fpt\Sicherung ` + j.Name, "/TR", tr, "/RU", "SYSTEM", "/RL", "HIGHEST"}
	switch j.Every {
	case "hourly":
		_, m, _ := parseHHMM(j.At)
		a = append(a, "/SC", "HOURLY", "/ST", fmt.Sprintf("00:%02d", m))
	case "weekly":
		a = append(a, "/SC", "WEEKLY", "/D", strings.ToUpper(weekdayEN[weekdays[j.Day]]), "/ST", j.At)
	default:
		a = append(a, "/SC", "DAILY", "/ST", j.At)
	}
	return a
}

// scheduleRoot: für Tests (Dateien statt Systempfade, keine Systembefehle).
var scheduleRoot string

func runSys(name string, args ...string) error {
	if scheduleRoot != "" {
		return nil
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func sysPath(p string) string { return filepath.Join(scheduleRoot, p) }

func hasSystemd() bool {
	if scheduleRoot != "" {
		return true
	}
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func installSchedule(j backupJob, jf string) error {
	switch runtime.GOOS {
	case "windows":
		return runSys("schtasks", schtasksArgs(j, jf)...)
	case "darwin":
		p := sysPath("/Library/LaunchDaemons/at.fpt.sicherung." + j.Name + ".plist")
		runSys("launchctl", "bootout", "system", p)
		if err := os.WriteFile(p, []byte(launchdPlist(j, jf)), 0o644); err != nil {
			return err
		}
		return runSys("launchctl", "bootstrap", "system", p)
	}
	if hasSystemd() {
		u := unitName(j.Name)
		svc := fmt.Sprintf("[Unit]\nDescription=fpt-Sicherung %s\nAfter=local-fs.target\n\n[Service]\nType=oneshot\nNice=10\nIOSchedulingClass=idle\nExecStart=%s backup run-job %s\n", j.Name, systemdQuote(j.Exe), systemdQuote(jf))
		tmr := fmt.Sprintf("[Unit]\nDescription=Zeitplan fpt-Sicherung %s\n\n[Timer]\nOnCalendar=%s\nPersistent=true\nRandomizedDelaySec=60\n\n[Install]\nWantedBy=timers.target\n", j.Name, systemdOnCalendar(j))
		if err := os.WriteFile(sysPath("/etc/systemd/system/"+u+".service"), []byte(svc), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(sysPath("/etc/systemd/system/"+u+".timer"), []byte(tmr), 0o644); err != nil {
			return err
		}
		if err := runSys("systemctl", "daemon-reload"); err != nil {
			return err
		}
		return runSys("systemctl", "enable", "--now", u+".timer")
	}
	return os.WriteFile(sysPath("/etc/cron.d/"+unitName(j.Name)), []byte(cronLine(j, jf)), 0o644)
}

func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \"\\'") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func uninstallSchedule(name string) error {
	switch runtime.GOOS {
	case "windows":
		return runSys("schtasks", "/Delete", "/F", "/TN", `fpt\Sicherung `+name)
	case "darwin":
		p := sysPath("/Library/LaunchDaemons/at.fpt.sicherung." + name + ".plist")
		runSys("launchctl", "bootout", "system", p)
		return os.Remove(p)
	}
	u := unitName(name)
	if _, err := os.Stat(sysPath("/etc/systemd/system/" + u + ".timer")); err == nil {
		runSys("systemctl", "disable", "--now", u+".timer")
		os.Remove(sysPath("/etc/systemd/system/" + u + ".timer"))
		os.Remove(sysPath("/etc/systemd/system/" + u + ".service"))
		return runSys("systemctl", "daemon-reload")
	}
	return os.Remove(sysPath("/etc/cron.d/" + u))
}

// restrictDir: unter Windows nur SYSTEM und Administratoren Zugriff geben (Kennwortdateien).
func restrictDir(d string) {
	if runtime.GOOS == "windows" && scheduleRoot == "" {
		exec.Command("icacls", d, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F").Run()
	}
}
