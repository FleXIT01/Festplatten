package app

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/backup"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "backup", aliases: []string{"sicherung", "sichern"}, group: "Sichern",
		short: "Laufwerke regelmäßig sichern: nur Änderungen, komprimiert, auf Wunsch verschlüsselt – mit Zeitplan und Wiederherstellen",
		usage: `backup run QUELLE ORDNER [--note TEXT] [--all] [--encrypt] [--keep-last N] [--keep-daily N] [--keep-weekly N]
              [--keep-monthly N] [--keep-yearly N] [--mail-to ADRESSE --smtp HOST:PORT [--mail-from ADRESSE]] [--no-vss]
       backup list ORDNER [--json]          backup check ORDNER [--full]
       backup prune ORDNER --keep-… [--dry-run]
       backup restore ORDNER[@STAND] ZIEL [--force-system]     (Laufwerk zurückspielen)
       backup files ORDNER[@STAND] --out ZIELORDNER [--filter *.docx] [--part N]   (einzelne Dateien holen)
       backup export ORDNER[@STAND] DATEI.vhdx|.img|.E01       (Stand als Image, z. B. für eine VM)
       backup schedule add NAME QUELLE ORDNER [--every täglich|stündlich|wöchentlich] [--at 02:30] [--day mo] [--encrypt] [--keep-… --mail-…]
       backup schedule list | backup schedule remove NAME
       Jeder Stand ist eine vollständige Sicherung, gespeichert werden aber nur Blöcke, die es im Ordner noch nicht
       gibt (Deduplizierung) – die zweite Sicherung eines Laufwerks braucht meist nur wenige Prozent Platz.
       Standardmäßig werden nur belegte Bereiche gesichert (NTFS, ext, FAT, exFAT; --all = alles).
       --encrypt beim ersten Lauf: AES-256-GCM, Schlüssel aus dem Kennwort (Argon2id); Kennwort über FPT_KEY oder Abfrage.
       Unter Windows sichert fpt eingehängte Partitionen über eine Schattenkopie – im laufenden Betrieb stimmig.
       STAND: Name, Anfang des Namens, Nummer (1 = ältester, -1 = neuester) oder leer (= neuester).
       Ein Stand ist auch direkt als Quelle nutzbar: sicherung:ORDNER@STAND (z. B. für undelete, os, image create).
       Ältere Aufrufe „backup create|verify …“ (= image) funktionieren weiter.`,
		run: cmdBackup})
	backup.AskPassword = func(p string) string { return ui.ReadPassword(ui.T(p)) }
}

func cmdBackup(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("Unterbefehl fehlt.\nAufruf: fpt %s", find("backup").usage)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "create", "verify", "erstellen", "pruefen":
		return cmdImage(args) // frühere Bedeutung von „fpt backup“ (= image)
	case "run", "jetzt", "start":
		return backupRun(rest)
	case "init":
		return backupInit(rest)
	case "list", "ls", "liste", "staende":
		return backupList(rest)
	case "check", "pruefe", "prüfen":
		return backupCheck(rest)
	case "prune", "aufraeumen", "aufräumen":
		return backupPrune(rest)
	case "restore", "zurueck", "zurück":
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			if dir, _ := splitStand(rest[0]); !backup.IsRepo(dir) {
				return cmdImage(args) // „backup restore DATEI.img ZIEL“ (früher)
			}
		}
		return backupRestore(rest)
	case "files", "dateien":
		return backupFiles(rest)
	case "export":
		return backupExport(rest)
	case "schedule", "zeitplan", "plan":
		return backupSchedule(rest)
	case "run-job":
		return backupRunJob(rest)
	}
	return fmt.Errorf("unbekannter Unterbefehl %q.\nAufruf: fpt %s", sub, find("backup").usage)
}

// splitStand trennt „ORDNER@STAND“ (ein @ in Ordnernamen bleibt erhalten, wenn danach ein Pfadtrenner kommt).
func splitStand(s string) (dir, sel string) {
	if i := strings.LastIndex(s, "@"); i > 0 && !strings.ContainsAny(s[i:], `/\`) {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func standSpec(arg string) string {
	dir, sel := splitStand(arg)
	if sel == "" {
		return "sicherung:" + dir
	}
	return "sicherung:" + dir + "@" + sel
}

type backupFlags struct {
	keep                  backup.Retention
	mailTo, smtp, mailFrm string
}

func addKeepFlags(fs interface {
	IntVar(*int, string, int, string)
	StringVar(*string, string, string, string)
}, b *backupFlags, mail bool) {
	fs.IntVar(&b.keep.Last, "keep-last", 0, "die letzten N Stände behalten")
	fs.IntVar(&b.keep.Daily, "keep-daily", 0, "je Tag den letzten Stand behalten, für N Tage")
	fs.IntVar(&b.keep.Weekly, "keep-weekly", 0, "je Woche den letzten Stand behalten, für N Wochen")
	fs.IntVar(&b.keep.Monthly, "keep-monthly", 0, "je Monat den letzten Stand behalten, für N Monate")
	fs.IntVar(&b.keep.Yearly, "keep-yearly", 0, "je Jahr den letzten Stand behalten, für N Jahre")
	if mail {
		fs.StringVar(&b.mailTo, "mail-to", "", "Ergebnis per E-Mail an diese Adresse(n), durch Komma getrennt")
		fs.StringVar(&b.smtp, "smtp", "", "SMTP-Server HOST:PORT (Anmeldung über FPT_SMTP_USER/FPT_SMTP_PASSWORD)")
		fs.StringVar(&b.mailFrm, "mail-from", "", "Absender (Standard: erste Empfängeradresse)")
	}
}

func (b *backupFlags) mail() (mailConfig, bool, error) {
	mc := mailConfig{From: b.mailFrm, Server: b.smtp, User: os.Getenv("FPT_SMTP_USER"), Pass: os.Getenv("FPT_SMTP_PASSWORD")}
	for _, a := range strings.Split(b.mailTo, ",") {
		if a = strings.TrimSpace(a); a != "" {
			mc.To = append(mc.To, a)
		}
	}
	if (len(mc.To) > 0) != (mc.Server != "") {
		return mc, false, fmt.Errorf("für E-Mails sind --mail-to und --smtp nötig")
	}
	return mc, len(mc.To) > 0, nil
}

// newPassword fragt ein neues Kennwort (zweimal) oder nimmt FPT_KEY.
func newPassword() (string, error) {
	if v := backup.Password(); v != "" {
		return v, nil
	}
	if !ui.IsTerminal(os.Stdin) {
		return "", fmt.Errorf("für eine verschlüsselte Sicherung das Kennwort über FPT_KEY angeben")
	}
	a := ui.ReadPassword(ui.T("Neues Kennwort für die Sicherung: "))
	if len(a) < 8 {
		return "", fmt.Errorf("Kennwort zu kurz (mindestens 8 Zeichen)")
	}
	if ui.ReadPassword(ui.T("Kennwort wiederholen: ")) != a {
		return "", fmt.Errorf("Kennwörter stimmen nicht überein")
	}
	ui.Warn("Kennwort gut aufheben – ohne Kennwort lässt sich die Sicherung NICHT wiederherstellen.")
	return a, nil
}

func backupInit(args []string) error {
	c := find("backup")
	fs := flags(c)
	enc := fs.Bool("encrypt", false, "verschlüsseln (AES-256-GCM, Kennwort über FPT_KEY oder Abfrage)")
	chunk := fs.String("chunk", "4M", "Blockgröße (Vielfaches von 4K, höchstens 64M)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	cs, err := ui.ParseSize(*chunk)
	if err != nil {
		return err
	}
	pw := ""
	if *enc {
		if pw, err = newPassword(); err != nil {
			return err
		}
	}
	r, err := backup.Init(pos[0], pw, int(cs))
	if err != nil {
		return err
	}
	ui.OK("Sicherungsordner angelegt: %s%s", r.Dir, map[bool]string{true: ui.T(" (verschlüsselt)"), false: ""}[r.Encrypted()])
	return nil
}

func openRepo(dir string) (*backup.Repo, error) {
	r, err := backup.OpenWithPassword(dir)
	if err == backup.ErrPassword {
		return nil, fmt.Errorf("Sicherung %s ist verschlüsselt: Kennwort falsch oder fehlt (FPT_KEY setzen)", dir)
	}
	return r, err
}

func backupRun(args []string) error {
	c := find("backup")
	fs := flags(c)
	note := fs.String("note", "", "Notiz zum Stand (z. B. „vor Windows-Update“)")
	all := fs.Bool("all", false, "auch freie Bereiche sichern (sonst nur belegte bei NTFS, ext, FAT, exFAT)")
	enc := fs.Bool("encrypt", false, "neuen Sicherungsordner verschlüsseln")
	noVSS := fs.Bool("no-vss", false, "Windows: keine Schattenkopie (nur für nicht eingehängte Laufwerke sinnvoll)")
	var bf backupFlags
	addKeepFlags(fs, &bf, true)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	return doBackup(pos[0], pos[1], *note, *all, *enc, *noVSS, bf)
}

func doBackup(srcPath, dir, note string, all, enc, noVSS bool, bf backupFlags) (err error) {
	mc, wantMail, err := bf.mail()
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	if wantMail {
		defer func() {
			subj := fmt.Sprintf(ui.T("fpt-Sicherung %s auf %s: erfolgreich"), srcPath, host)
			body := lastBackupSummary
			if err != nil {
				subj = fmt.Sprintf(ui.T("fpt-Sicherung %s auf %s: FEHLGESCHLAGEN"), srcPath, host)
				body = ui.T("Fehler: ") + err.Error() + "\n"
			}
			if merr := sendMail(mc, subj, body); merr != nil {
				ui.Warn("E-Mail nicht gesendet: %v", merr)
			} else {
				ui.Info("E-Mail an %s gesendet", strings.Join(mc.To, ", "))
			}
		}()
	}
	var r *backup.Repo
	if backup.IsRepo(dir) {
		if r, err = openRepo(dir); err != nil {
			return err
		}
	} else {
		pw := ""
		if enc {
			if pw, err = newPassword(); err != nil {
				return err
			}
		}
		if r, err = backup.Init(dir, pw, 0); err != nil {
			return err
		}
		ui.Info("Neuer Sicherungsordner %s%s", dir, map[bool]string{true: ui.T(" (verschlüsselt)"), false: ""}[r.Encrypted()])
	}
	adminHint()
	src, err := disk.Open(srcPath, disk.OpenOptions{})
	if err != nil {
		return err
	}
	defer src.Close()
	inf := disk.InfoFor(srcPath)
	ui.Printf("  Quelle: %s\n  Ziel:   %s\n", describe(inf), dir)
	var unused [][2]int64
	if !all {
		unused = usedOnly(src)
	}
	readSrc := src
	if !noVSS && isDev(disk.ResolvePath(srcPath)) {
		var cleanup func()
		if readSrc, cleanup, err = liveSnapshot(src, disk.ResolvePath(srcPath)); err != nil {
			return err
		}
		defer cleanup()
	}
	stop := make(chan struct{})
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-finished:
				return
			case <-t.C:
				if atomic.LoadInt32(&Stop) != 0 {
					close(stop)
					return
				}
			}
		}
	}()
	p := ui.NewProgress("Sichern", src.Size())
	o := backup.Options{Source: srcPath, Note: note, Unused: unused, Stop: stop, Progress: func(d, t int64) { p.Set(d) }}
	if inf != nil {
		o.SourceInfo = strings.TrimSpace(inf.Model + " " + inf.Serial)
	}
	s, err := r.Run(readSrc, o)
	p.Finish()
	if err == backup.ErrStopped {
		return fmt.Errorf("abgebrochen – der Sicherungsordner bleibt gültig, der nächste Lauf verwendet das bereits Gesicherte wieder")
	}
	if err != nil {
		return err
	}
	st := s.Stats
	sum := fmt.Sprintf(ui.T("Stand %s gesichert: %s gelesen, %s neu gespeichert (%d neue Blöcke), %s schon vorhanden, %s frei übersprungen – %.0f s"),
		s.Name, ui.SI(st.ReadBytes), ui.SI(st.NewBytes), st.NewChunks, ui.SI(st.ReusedBytes), ui.SI(st.SkipBytes), st.Seconds)
	ui.OK("%s", sum)
	lastBackupSummary = sum + "\n"
	if !bf.keep.Empty() {
		n, freed, err := applyRetention(r, bf.keep, false)
		if err != nil {
			return err
		}
		if n > 0 {
			line := fmt.Sprintf(ui.T("Aufbewahrung: %d alte Stände entfernt, %s frei"), n, ui.SI(freed))
			ui.Info("%s", line)
			lastBackupSummary += line + "\n"
		}
	}
	cnt, size := r.RepoUsage()
	all2, _ := r.Snapshots()
	line := fmt.Sprintf(ui.T("Sicherungsordner: %d Stände, %d Blöcke, %s"), len(all2), cnt, ui.SI(size))
	ui.Info("%s", line)
	lastBackupSummary += line + "\n"
	return nil
}

var lastBackupSummary string

func applyRetention(r *backup.Repo, k backup.Retention, dry bool) (int, int64, error) {
	unlock, err := r.Lock("Aufräumen")
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	all, err := r.Snapshots()
	if err != nil {
		return 0, 0, err
	}
	_, drop := k.Apply(all)
	for _, s := range drop {
		if dry {
			ui.Printf("  %s %s\n", ui.T("würde entfernen:"), s.Describe())
			continue
		}
		if err := r.DeleteSnapshot(s.Name); err != nil {
			return 0, 0, err
		}
	}
	if dry || len(drop) == 0 {
		return len(drop), 0, nil
	}
	_, freed, err := r.GC(false)
	return len(drop), freed, err
}

func backupList(args []string) error {
	c := find("backup")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "als JSON ausgeben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	r, err := openRepo(pos[0])
	if err != nil {
		return err
	}
	all, err := r.Snapshots()
	if err != nil {
		return err
	}
	if *asJSON {
		type row struct {
			Nr     int          `json:"nr"`
			Name   string       `json:"name"`
			Time   string       `json:"time"`
			Source string       `json:"source"`
			Info   string       `json:"source_info,omitempty"`
			Note   string       `json:"note,omitempty"`
			Size   int64        `json:"size"`
			Stats  backup.Stats `json:"stats"`
		}
		out := []row{}
		for i, s := range all {
			out = append(out, row{i + 1, s.Name, s.Time, s.Source, s.SourceInfo, s.Note, s.Size, s.Stats})
		}
		printJSON(out)
		return nil
	}
	if len(all) == 0 {
		ui.Info("Noch kein Stand im Sicherungsordner.")
		return nil
	}
	for i, s := range all {
		ui.Printf("  %3d  %-24s  %s  %s  (%s, %s neu)\n", i+1, s.Name, s.When().Local().Format("02.01.2006 15:04"), s.Source, ui.SI(s.Size), ui.SI(s.Stats.NewBytes))
		if s.Note != "" {
			ui.Printf("       %s\n", s.Note)
		}
	}
	n, size := r.RepoUsage()
	ui.Printf("\n  %d %s, %d %s, %s%s\n", len(all), ui.T("Stände"), n, ui.T("Blöcke"), ui.SI(size), map[bool]string{true: ui.T(", verschlüsselt"), false: ""}[r.Encrypted()])
	ui.Printf("  %s fpt backup restore %s@NR ZIEL   ·   fpt backup files %s@NR --out ORDNER\n", ui.T("Zurückspielen:"), pos[0], pos[0])
	return nil
}

func backupCheck(args []string) error {
	c := find("backup")
	fs := flags(c)
	full := fs.Bool("full", false, "jeden Block lesen, entschlüsseln und gegen seine Prüfsumme prüfen (gründlich, dauert)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	r, err := openRepo(pos[0])
	if err != nil {
		return err
	}
	var p *ui.Progress
	res, err := r.Check(*full, func(d, t int64) {
		if p == nil {
			p = ui.NewProgress("Prüfen", t)
		}
		p.Set(d)
	})
	if p != nil {
		p.Finish()
	}
	if err != nil {
		return err
	}
	if res.OK() {
		how := ui.T("alle Blöcke vorhanden")
		if *full {
			how = ui.T("alle Blöcke gelesen und Prüfsummen korrekt")
		}
		ui.OK("Sicherung in Ordnung: %d Stände, %d Blöcke – %s", res.Snapshots, res.Chunks, how)
		return nil
	}
	ui.Err("Sicherung beschädigt: %d Blöcke fehlen, %d beschädigt", len(res.Missing), len(res.Damaged))
	for _, s := range res.Affected {
		ui.Printf("  %s %s\n", ui.T("betroffener Stand:"), s)
	}
	return fmt.Errorf("Prüfung fehlgeschlagen – betroffene Stände sind nicht vollständig wiederherstellbar; nicht betroffene Stände sind weiter nutzbar")
}

func backupPrune(args []string) error {
	c := find("backup")
	fs := flags(c)
	dry := fs.Bool("dry-run", false, "nur anzeigen, was entfernt würde")
	var bf backupFlags
	addKeepFlags(fs, &bf, false)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	r, err := openRepo(pos[0])
	if err != nil {
		return err
	}
	if bf.keep.Empty() {
		// nur übrige Blöcke (z. B. abgebrochener Läufe) entfernen
		unlock, err := r.Lock("Aufräumen")
		if err != nil {
			return err
		}
		defer unlock()
		n, b, err := r.GC(*dry)
		if err != nil {
			return err
		}
		ui.OK("%d nicht mehr benötigte Blöcke%s (%s)", n, map[bool]string{true: ui.T(" würden entfernt"), false: ui.T(" entfernt")}[*dry], ui.SI(b))
		return nil
	}
	n, freed, err := applyRetention(r, bf.keep, *dry)
	if err != nil {
		return err
	}
	if *dry {
		ui.Info("%d Stände würden entfernt", n)
	} else {
		ui.OK("%d Stände entfernt, %s frei", n, ui.SI(freed))
	}
	return nil
}

func backupRestore(args []string) error {
	c := find("backup")
	fs := flags(c)
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk als Ziel erlauben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	a := []string{standSpec(pos[0]), pos[1]}
	if *forceSys {
		a = append(a, "--force-system")
	}
	return cmdClone(a)
}

func backupFiles(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("zu wenige Argumente.\nAufruf: fpt %s", find("backup").usage)
	}
	return cmdUndelete(append([]string{standSpec(args[0]), "--all"}, args[1:]...))
}

func backupExport(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("zu wenige Argumente.\nAufruf: fpt %s", find("backup").usage)
	}
	return cmdImage(append([]string{"create", standSpec(args[0])}, args[1:]...))
}
