package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "report", aliases: []string{"melden", "berichte"}, group: "Werkzeuge",
		short: "Berichte über erledigte Aufträge ansehen und auf GitHub melden, auch später vom fpt-Stick",
		usage: `report [list] [--all]           (Berichte anzeigen; --all auch schon gemeldete)
       report send NR|DATEI [--no-open]  (Text ansehen und das fertig ausgefüllte Formular auf GitHub öffnen)
       report done NR|DATEI              (als gemeldet abhaken, ohne etwas zu öffnen)
       fpt schreibt nach jedem Auftrag einen Bericht: was gemacht wurde, womit und mit welchem Ergebnis, ohne Namen,
       Seriennummern, Dateinamen und Kennwörter. Abgeschickt wird nie etwas von selbst. Berichte von einem angesteckten
       fpt-Stick (Bereich FPT-DATEN) oder einem anderen Stick mit dem Ordner fpt-Berichte erscheinen mit in der Liste.`,
		run: cmdReport})
}

const sentFile = "gemeldet.txt" // im Ordner der Berichte: Namen der schon gemeldeten

// reportEntry ist ein Bericht in der Liste, egal ob über einen Auftrag, eine Reparatur oder eine Hardware-Prüfung.
type reportEntry struct {
	File  string    `json:"file"`
	Time  time.Time `json:"time"`
	Title string    `json:"title"` // deutsch, übersetzt wird beim Anzeigen
	Drive string    `json:"drive,omitempty"`
	OK    bool      `json:"ok"`
	Sent  bool      `json:"sent"`
	Stick string    `json:"stick,omitempty"` // Einhängeort des Sticks, leer = auf diesem Rechner
}

// reportText ist ein Bericht, fertig zum Melden.
type reportText struct{ title, body, link, quick, template string }

// reportFolders sind die Ordner mit Berichten; der Wert ist der Stick, leer für diesen Rechner.
func reportFolders() (dirs []string, stick map[string]string) {
	stick = map[string]string{}
	_, certs, _ := defaultDirs()
	dirs = []string{recordDir(), sysReportDir(), certs, "hwtest-protokolle"}
	list, _ := disk.List()
	for _, d := range list {
		if d.Transport != "usb" && !d.Removable {
			continue
		}
		for _, p := range d.Partitions {
			for _, mp := range p.Mountpoints {
				if len(mp) == 2 && mp[1] == ':' {
					mp += `\`
				}
				if dir := filepath.Join(mp, stickReports); dirExists(dir) && stick[dir] == "" {
					dirs, stick[dir] = append(dirs, dir), mp
				}
			}
		}
	}
	return dirs, stick
}

// listReports liest alle Berichte, die neuesten zuerst. Liegt derselbe zweimal da, zählt der erste Fund.
func listReports() []reportEntry {
	dirs, stick := reportFolders()
	out := []reportEntry{}
	seen := map[string]bool{}
	for _, dir := range dirs {
		sent := sentReports(dir)
		for _, pat := range []string{recordPattern, sysReportPattern, "fpt-hwtest-*.json"} {
			files, _ := filepath.Glob(filepath.Join(dir, pat))
			sort.Sort(sort.Reverse(sort.StringSlice(files)))
			if len(files) > recordKeep {
				files = files[:recordKeep]
			}
			for _, f := range files {
				if p, err := filepath.Abs(f); err == nil {
					f = p
				}
				e, _, err := openReport(f)
				if err != nil || seen[filepath.Base(f)] {
					continue
				}
				seen[filepath.Base(f)] = true
				e.Sent, e.Stick = sent[filepath.Base(f)], stick[dir]
				out = append(out, *e)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// openReport liest einen Bericht; text wird erst auf Abruf gebaut.
func openReport(file string) (e *reportEntry, text func(lang string) reportText, err error) {
	if rec, err := loadRecord(file); err == nil {
		e = &reportEntry{File: file, Time: rec.Time, Title: recordNames[rec.Name][0], OK: rec.OK}
		if len(rec.Drives) > 0 {
			e.Drive = rec.Drives[0].Model
		}
		return e, rec.text, nil
	}
	st, err := os.Stat(file)
	if err != nil {
		return nil, nil, err
	}
	bad := fmt.Errorf("%s ist kein Bericht von fpt", file)
	if st.Size() > 8<<20 {
		return nil, nil, bad
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	var sys sysReport
	if json.Unmarshal(b, &sys) == nil && sys.Format == sysIssueMarker && len(sys.Systems) > 0 {
		last := sys.Systems[len(sys.Systems)-1]
		return &reportEntry{File: file, Time: st.ModTime(), Title: ui.N("System startet nicht"), Drive: last.Name, OK: sys.Error == ""},
			func(string) reportText {
				title, body, link := sysIssue(&sys)
				return reportText{title, body, link, sysQuickLink(&sys), "reparatur-protokoll.md"}
			}, nil
	}
	var hw hwReport
	if json.Unmarshal(b, &hw) == nil && hw.Tool != "" && len(hw.Steps) > 0 {
		ok := true
		for _, s := range hw.Steps {
			ok = ok && s.Status != "FEHLER"
		}
		return &reportEntry{File: file, Time: hw.Date, Title: ui.N("Hardware-Prüfung"), Drive: strings.TrimSpace(hw.Model), OK: ok},
			func(string) reportText {
				title, body, link := hwIssue(&hw)
				return reportText{title, body, link, "", "hardware-protokoll.md"}
			}, nil
	}
	return nil, nil, bad
}

// text baut Meldung, Link und die Kurzfassung für den QR-Code.
func (r *jobRecord) text(lang string) reportText {
	r.fillMachine()
	title, body := r.issue(lang)
	mk := func(t, b string) string {
		v := url.Values{"title": {t}}
		if b != "" {
			v.Set("body", b)
		}
		return hwRepo + "/issues/new?" + v.Encode()
	}
	link := mk(title, body)
	for len(loginURL(link)) > hwLoginMax && len(r.Lines) > 0 {
		r.Lines = r.Lines[(len(r.Lines)+1)/2:] // das Ende zählt: Dort steht, woran es lag
		title, body = r.issue(lang)
		link = mk(title, body)
	}
	quick := ""
	for _, n := range []int{110, 80, 60, 40, 25} {
		res := "ok"
		if !r.OK {
			res = "fail"
		}
		quick = mk(clip(title, n)+fmt.Sprintf(" (fpt %s %s %s)", r.Version, strings.Join(strings.Fields(r.System), ""), res), "")
		if _, err := qr.Encode(quick); err == nil {
			break
		}
	}
	return reportText{title, body, link, quick, "fehler.yml"}
}

// ---------- gemeldet ----------

func sentReports(dir string) map[string]bool {
	m := map[string]bool{}
	b, _ := os.ReadFile(filepath.Join(dir, sentFile))
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			m[l] = true
		}
	}
	return m
}

// markSent merkt sich im Ordner des Berichts, dass er gemeldet ist. Am Stick wandert der Vermerk so mit.
func markSent(file string) error {
	dir, name := filepath.Dir(file), filepath.Base(file)
	m := sentReports(dir)
	if m[name] {
		return nil
	}
	m[name] = true
	var l []string
	for n := range m {
		if fileExistsApp(filepath.Join(dir, n)) {
			l = append(l, n)
		}
	}
	sort.Strings(l)
	if err := atomicfile.Write(filepath.Join(dir, sentFile), []byte(strings.Join(l, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	if desktopUser() != nil {
		_ = chownTree(dir)
	}
	return nil
}

// ---------- Befehl ----------

func cmdReport(args []string) error {
	c := find("report")
	fs := flags(c)
	all := fs.Bool("all", false, "auch schon gemeldete Berichte zeigen")
	noOpen := fs.Bool("no-open", false, "den Bericht nicht im Browser öffnen, nur anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || pos[0] == "list" {
		showReports(listReports(), *all)
		return nil
	}
	if pos[0] != "send" && pos[0] != "done" {
		return fmt.Errorf("unbekannter Unterbefehl %q (list, send, done)", pos[0])
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	file, err := pickReport(pos[1])
	if err != nil {
		return err
	}
	if pos[0] == "send" {
		_, text, err := openReport(file)
		if err != nil {
			return err
		}
		t := text(ui.Lang)
		showSubmission("Bericht melden", t.body, t.link, t.quick, t.template, file, *noOpen)
		if *noOpen || runningLive() { // nur angesehen; ob das Handy es abgeschickt hat, weiß fpt nicht
			ui.Info("Wenn es gemeldet ist, abhaken: %s", "fpt report done "+filepath.Base(file))
			return nil
		}
	}
	if err := markSent(file); err != nil {
		return err
	}
	ui.OK("Als gemeldet abgehakt: %s", filepath.Base(file))
	return nil
}

// showReports zeigt die Liste. Die Nummern zählen über alle Berichte, damit --all sie nicht verschiebt.
func showReports(list []reportEntry, all bool) {
	ui.Header("Berichte")
	n := 0
	for i, e := range list {
		if e.Sent && !all {
			continue
		}
		n++
		state := ui.Green("✔")
		if !e.OK {
			state = ui.Red("✖")
		}
		where := ""
		if e.Stick != "" {
			where = ui.Tf(" · Stick %s", e.Stick)
		}
		if e.Sent {
			where += ui.T(" · schon gemeldet")
		}
		fmt.Printf("  %3d  %s  %s  %s\n", i+1, state, e.Time.Local().Format("02.01.2006 15:04"), strings.TrimSuffix(ui.T(e.Title)+" – "+e.Drive, " – ")+ui.Dim(where))
	}
	if n == 0 {
		ui.Info("Keine offenen Berichte. Sie entstehen nach jedem Auftrag.")
		return
	}
	ui.Println()
	ui.Info("Melden: %s", "fpt report send NR")
}

func pickReport(s string) (string, error) {
	if n, err := strconv.Atoi(s); err == nil {
		if list := listReports(); n >= 1 && n <= len(list) {
			return list[n-1].File, nil
		}
		return "", fmt.Errorf("Bericht %d gibt es nicht – „fpt report“ zeigt die Liste", n)
	}
	if fileExistsApp(s) {
		return filepath.Abs(s)
	}
	for _, e := range listReports() {
		if filepath.Base(e.File) == s {
			return e.File, nil
		}
	}
	return "", errors.New("diesen Bericht gibt es nicht – „fpt report“ zeigt die Liste")
}

// menuReport ist Menüpunkt 30.
func menuReport() {
	list := listReports()
	showReports(list, false)
	open := false
	for _, e := range list {
		open = open || !e.Sent
	}
	if open {
		if n := ui.Ask("Welchen Bericht melden? (Nummer, leer = keinen)", ""); n != "" {
			runSub("report", "send", n)
			return
		}
	}
	ui.ReadLine(ui.Dim(ui.T("\n[Eingabe] weiter ...")))
}
