package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fall"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/hashset"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/xz"
)

// undeleteJob ist ein Aufruf von 'fpt undelete': Optionen, Auswahl und Zwischenstand über alle Dateisysteme.
type undeleteJob struct {
	src   string // Laufwerk oder Image, wie angegeben
	out   string // Zielordner, leer = nur auflisten
	limit int64  // höchstens so viele Bytes je Datei

	filter         string
	all, existing  bool
	onlyGood       bool
	asJSON         bool
	known          *hashset.Set    // bekannte Dateien ausblenden
	sel            map[string]bool // nur diese Schlüssel oder Pfade
	body, csv, htm string          // Zeitachse: Bodyfile, CSV, HTML

	apfsVol, snap string
	listSnaps     bool

	total, recovered, failed, knownHidden int
	full                                  error // Zielordner voll: weitere Dateien kämen nur noch halb an
	gaps                                  int   // davon gerettet, aber mit nicht lesbaren Stellen
	opened, listed, apfsSeen              int
	lastErr                               error
	entries                               []undeleteEntry
	tl                                    []tlEntry
	usn                                   []usnEntry  // NTFS-Änderungsjournal für die Zeitachse
	rescued                               [][2]string // bei aktiver Fallakte: gerettete Datei, Originalpfad
	filterFehlt                           error       // ein Zusatzfilter, den fpt nicht kann: beim Retten ein Fehler
	nl                                    *atomicfile.Nachlauf
}

// undeleteEntry ist eine Datei in der JSON-Liste (--json) für Skripte und die Oberfläche.
type undeleteEntry struct {
	Key      string    `json:"key"`
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Deleted  bool      `json:"deleted"`
	Chance   string    `json:"chance"`
	Note     string    `json:"note,omitempty"`
	FS       string    `json:"fs"`
	Offset   int64     `json:"offset"`
}

func cmdUndelete(args []string) error {
	c := find("undelete")
	fs := flags(c)
	u := &undeleteJob{}
	defer u.wait() // auch nach einem Abbruch soll nichts Fertiges ohne Namen liegen bleiben
	partN := fs.Int("part", 0, "Partitionsnummer (0 = alle unterstützten)")
	sector := fs.Int("sector-size", 0, "logische Sektorgröße eines rohen Images (0 = automatisch)")
	offS := fs.String("offset", "", "Dateisystem-Offset in Bytes (statt --part)")
	fs.StringVar(&u.out, "out", "", "Zielordner für wiederhergestellte Dateien (ohne: nur auflisten)")
	fs.StringVar(&u.filter, "filter", "", "Dateinamenmuster, z. B. *.docx oder *urlaub*")
	fs.BoolVar(&u.all, "all", false, "auch nicht gelöschte Dateien (Kopie ganzer Laufwerke)")
	fs.BoolVar(&u.existing, "existing", false, "nur vorhandene Dateien, keine gelöschten")
	members := fs.String("member", "", "weitere Mitglieder mehrteiliger Dateisysteme (btrfs-RAID, ZFS-Spiegel/-Stripe), Komma-getrennt")
	fs.BoolVar(&u.onlyGood, "only-good", false, "nur Dateien mit guter Wiederherstellungschance")
	fs.BoolVar(&u.asJSON, "json", false, "Ergebnisliste als JSON (für Skripte und die GUI)")
	selFile := fs.String("select", "", "nur diese Dateien retten: Textdatei mit je einem Pfad (oder Pfad#ID) pro Zeile")
	limitS := fs.String("limit", "", "höchstens so viele Bytes je Datei wiederherstellen (Vorschau), z. B. 20M")
	deep := fs.Bool("deep", false, "Tiefensuche: ganzes Laufwerk nach verlorenen/formatierten Dateisystemen durchsuchen (langsam)")
	knownS := fs.String("known", "", "bekannte Dateien ausblenden: Hashliste(n), z. B. NSRL (NSRLFile.txt), hashdeep, sha256sum – Komma-getrennt")
	fs.StringVar(&u.body, "bodyfile", "", "Zeitstempel aller Einträge als Bodyfile (The Sleuth Kit: mactime, Autopsy, Plaso) – mit --all vollständig")
	fs.StringVar(&u.csv, "timeline", "", "Zeitachse als CSV (Excel/LibreOffice): jede Änderung, jeder Zugriff, jede Erstellung")
	fs.StringVar(&u.htm, "timeline-html", "", "Zeitachse als durchsuchbare HTML-Seite (im Browser öffnen)")
	fs.StringVar(&u.apfsVol, "apfs-volume", "", "APFS: Volume nach Nummer oder Name (Standard: Datenvolume)")
	fs.StringVar(&u.snap, "snapshot", "", "APFS: Inhalt dieses Snapshots (Name oder Transaktion) – zeigt, was seitdem gelöscht oder geändert wurde")
	fs.BoolVar(&u.listSnaps, "snapshots", false, "APFS: Volumes und Snapshots (lokale Time-Machine-Sicherungen) auflisten")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	u.all = u.all || u.existing
	if *knownS != "" {
		if u.known, err = hashset.Load(*knownS); err != nil {
			return err
		}
		ui.Info("Hashliste: bekannte Werte: %d – bekannte Dateien werden ausgeblendet (liest jede Datei einmal)", u.known.Len())
	}
	if *limitS != "" {
		if u.limit, err = ui.ParseSize(*limitS); err != nil {
			return err
		}
	}
	for _, m := range strings.Split(*members, ",") {
		if m = strings.TrimSpace(m); m != "" {
			extraMembers = append(extraMembers, m)
		}
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	u.src = pos[0]
	if u.sel, err = readSelection(*selFile); err != nil {
		return err
	}
	if u.asJSON {
		ui.Quiet = true
	}
	src, err := openRead(u.src, false)
	if err != nil {
		return err
	}
	defer src.Close()
	if !u.asJSON {
		warnTrim(u.src)
	}
	if *sector != 0 {
		if !src.IsFile() || !validImageSectorSize(*sector) {
			return fmt.Errorf("Ungültige Sektorgröße für das Image")
		}
		src = imageSectorSize{Device: src, sector: *sector}
	}
	r := disk.NewAlignedReader(src)
	var targets []udTarget
	if *offS != "" {
		o, err := ui.ParseSize(*offS)
		if err != nil {
			return err
		}
		targets = []udTarget{{r: r, off: o, key: o}}
	} else if targets, err = undeleteTargets(src, r, *partN, *deep); err != nil {
		return err
	}
	for _, tg := range targets {
		if !stopped() {
			u.target(tg)
		}
	}
	if stopped() {
		if u.out == "" {
			return fmt.Errorf("abgebrochen – die Suche war noch nicht fertig")
		}
		return fmt.Errorf("abgebrochen – schon wiederhergestellte Dateien: %d", u.recovered)
	}
	if err := writeTimeline(u.tl, u.usn, u.body, u.csv, u.htm); err != nil {
		return err
	}
	return u.finish(src)
}

// readSelection liest die Auswahlliste (--select); ohne Datei gibt es keine Einschränkung (nil).
func readSelection(file string) (map[string]bool, error) {
	if file == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	sel := map[string]bool{}
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			sel[l] = true
		}
	}
	return sel, nil
}

// target wertet ein Dateisystem aus. Fehler stehen danach in lastErr, die übrigen Dateisysteme laufen weiter.
func (u *undeleteJob) target(tg udTarget) {
	fsys, err := fsx.OpenAny(stopAt{tg.r}, tg.off)
	if err != nil {
		if tg.label != "" {
			ui.Warn("%s (Offset %d): %v", tg.label, tg.key, err)
		} else {
			ui.Warn("Offset %d: %v", tg.key, err)
		}
		u.lastErr = err
		return
	}
	u.opened++
	if u.full != nil {
		return
	}
	files, ok := u.list(fsys, tg.key)
	if !ok {
		return
	}
	u.listed++
	if nt, ok := fsys.(*fsx.NTFS); ok && (u.csv != "" || u.htm != "") {
		u.readJournal(nt, tg.key)
	}
	var rows [][]string
	for _, f := range files {
		if stopped() {
			return
		}
		if key, ok := u.wanted(f, tg.key); ok {
			rows = append(rows, u.take(f, fsys.Kind(), key, tg.key))
			if u.full != nil {
				break
			}
		}
	}
	if len(rows) > 2000 && u.out == "" {
		rows = rows[:2000]
		ui.Info("(Anzeige auf 2000 Einträge begrenzt – mit --filter eingrenzen)")
	}
	if !u.asJSON {
		ui.Table(os.Stdout, []string{"Pfad", "Größe", "Geändert", "Chance"}, rows)
	}
}

// list liest die Einträge eines Dateisystems (off = Lage auf dem Laufwerk). false: nichts mehr zu tun – Fehler, nur
// Snapshots aufgelistet oder kein APFS, obwohl ein Snapshot verlangt ist.
func (u *undeleteJob) list(fsys fsx.Lister, off int64) ([]*fsx.FileEntry, bool) {
	progress := func(done, tot int64) {
		ui.EmitProgress("Metadaten lesen", done, tot)
		if !ui.Quiet && !ui.JSONProgress {
			ui.Printf("\r  Metadaten lesen: %d / %d", done, tot)
		}
	}
	var files []*fsx.FileEntry
	var err error
	fromSnapshot := false
	if a, ok := fsys.(*fsx.APFS); ok && (u.apfsVol != "" || u.snap != "" || u.listSnaps) {
		u.apfsSeen++
		if u.apfsVol != "" {
			if err := a.FindVolume(u.apfsVol); err != nil {
				ui.Err("%v", err)
				u.lastErr = err
				return nil, false
			}
		}
		if u.listSnaps {
			u.listed++
			printAPFSSnapshots(a, off)
			return nil, false
		}
		if u.snap != "" {
			var snap *fsx.APFSSnapshot
			files, snap, err = a.ListSnapshot(u.snap, !u.all, progress)
			if snap != nil && !u.asJSON {
				ui.Header(fmt.Sprintf("%s bei Offset %d", fsys.Kind(), off))
				ui.Info("Snapshot vom %s – gezeigt wird, was seitdem gelöscht oder geändert wurde (--all: alles)", snap.Created.Local().Format("02.01.2006 15:04"))
			}
			fromSnapshot = true
		}
	} else if u.snap != "" || u.listSnaps {
		return nil, false // Snapshots gibt es nur bei APFS
	}
	if !fromSnapshot {
		if !u.asJSON {
			ui.Header(fmt.Sprintf("%s bei Offset %d", fsys.Kind(), off))
		}
		files, err = fsys.List(!u.all, progress)
	}
	if !ui.Quiet {
		ui.Println()
	}
	if z, ok := fsys.(*fsx.ZFS); ok {
		for _, w := range z.Warnings {
			ui.Warn("%s", ui.TE(w))
		}
	}
	if iso, ok := fsys.(*fsx.ISO9660); ok {
		u.isoNotes(iso)
	}
	if sq, ok := fsys.(*fsx.SquashFS); ok {
		u.squashNotes(sq)
	}
	if stopped() {
		return nil, false
	}
	if err != nil {
		ui.Err("%v", err)
		u.lastErr = err
		return nil, false
	}
	return files, true
}

// isoNotes sagt, was auf einer CD anders ist oder fehlt.
func (u *undeleteJob) isoNotes(iso *fsx.ISO9660) {
	if !u.all {
		ui.Info("Auf CDs und ISO-Abbildern gibt es keine gelöschten Dateien – alle Dateien zeigt --existing.")
	}
	if iso.AusUDF {
		ui.Info("Diese CD hat auch ein UDF-Verzeichnis mit mehr Dateien – gezeigt wird dieses.")
	}
	if iso.UDFFehler != nil {
		ui.Warn("UDF-Verzeichnis nicht vollständig lesbar, dort können Dateien fehlen: %v", iso.UDFFehler)
	}
	for _, p := range iso.Unlesbar {
		ui.Warn("Ordner nicht vollständig lesbar, dort können Dateien fehlen: %s", p)
	}
}

// squashNotes sagt, was bei einem SquashFS-Abbild anders ist oder fehlt.
func (u *undeleteJob) squashNotes(sq *fsx.SquashFS) {
	if !u.all {
		ui.Info("In SquashFS-Abbildern gibt es keine gelöschten Dateien – alle Dateien zeigt --existing.")
	}
	if sq.FilterFehlt != nil { // schon beim Auflisten: dann fehlen ganze Ordner
		u.filterFehlt = sq.FilterFehlt
	}
	if sq.XZFilter {
		ui.Warn("Dieses Abbild ist mit einem xz-Zusatzfilter (BCJ) gepackt, den fpt nicht kann – Teile von Dateien, vor allem von Programmen, bleiben leer.")
	}
	for _, p := range sq.Unlesbar {
		ui.Warn("Ordner nicht vollständig lesbar, dort können Dateien fehlen: %s", p)
	}
}

// readJournal nimmt das NTFS-Änderungsjournal in die Zeitachse auf.
func (u *undeleteJob) readJournal(nt *fsx.NTFS, off int64) {
	recs, err := nt.USNJournal(0)
	if err != nil {
		ui.Warn("Änderungsjournal: %v", err)
		return
	}
	if len(recs) == 0 {
		return
	}
	ui.Info("Änderungsjournal ($UsnJrnl): Einträge: %d – kommen in die Zeitachse", len(recs))
	for _, r := range recs {
		u.usn = append(u.usn, usnEntry{r: r, off: off})
	}
}

// wanted prüft Filter und Auswahl und liefert den Auswahlschlüssel der Datei.
func (u *undeleteJob) wanted(f *fsx.FileEntry, off int64) (string, bool) {
	if f.Dir || u.existing && f.Deleted {
		return "", false
	}
	if u.filter != "" {
		if ok, _ := path.Match(strings.ToLower(u.filter), strings.ToLower(f.Name)); !ok {
			return "", false
		}
	}
	if u.known != nil {
		hr, hw := io.Pipe()
		go func() { hw.CloseWithError(f.WriteContent(hw)) }()
		isKnown, _ := u.known.Match(hr)
		hr.Close()
		if isKnown {
			u.knownHidden++
			return "", false
		}
	}
	fsx.CheckContent(f) // gelöschte Datei: passt der Anfang noch zum Typ?
	if u.onlyGood && !strings.HasPrefix(f.Chance, "gut") {
		return "", false
	}
	key := fmt.Sprintf("%s#%d#%d", f.Path, off, f.ID)
	if f.Deleted {
		key += "#d" + f.Modified.Format("20060102150405") + fmt.Sprint(f.Size)
	}
	return key, u.sel == nil || u.sel[key] || u.sel[f.Path]
}

// take nimmt eine Datei in Liste und Zeitachse auf, rettet sie bei --out und liefert ihre Tabellenzeile.
func (u *undeleteJob) take(f *fsx.FileEntry, kind, key string, off int64) []string {
	u.total++
	if u.body != "" || u.csv != "" || u.htm != "" {
		u.tl = append(u.tl, tlEntry{f: f, off: off, fs: kind})
	}
	if u.asJSON {
		u.entries = append(u.entries, undeleteEntry{Key: key, Path: f.Path, Size: f.Size, Modified: f.Modified, Deleted: f.Deleted, Chance: f.Chance, Note: f.Note, FS: kind, Offset: off})
	}
	ch := ui.T(f.Chance)
	switch {
	case strings.HasPrefix(f.Chance, "gut"):
		ch = ui.Green(ch)
	case strings.HasPrefix(f.Chance, "teil"):
		ch = ui.Yellow(ch)
	case f.Chance == "überschrieben":
		ch = ui.Red(ch)
	}
	mt := ""
	if !f.Modified.IsZero() {
		mt = f.Modified.Format("02.01.2006 15:04")
	}
	if u.out != "" {
		u.recover(f)
	}
	return []string{ui.Raw(trunc(f.Path, 70)), ui.SI(f.Size), mt, ch}
}

// recover schreibt eine Datei in den Zielordner. Unter ihrem Namen erscheint sie erst, wenn sie ganz da ist.
func (u *undeleteJob) recover(f *fsx.FileEntry) {
	// Pfad stammt aus dem (womöglich manipulierten) Dateisystem: nie aus dem Zielordner hinaus
	dst, err := safeJoin(u.out, f.Path)
	tmp := ""
	if err == nil {
		if u.nl == nil {
			u.nl = atomicfile.NewNachlauf()
		}
		dst = uniquePath(dst, u.nl.Taken)
		tmp = atomicfile.Temp(filepath.Dir(dst))
		err = atomicfile.Named(f.RecoverLimited(tmp, u.limit), tmp, dst)
	}
	if stopped() {
		if tmp != "" {
			_ = os.Remove(tmp) // vermutlich nur halb
		}
		return
	}
	origin := f.Path
	var gap *fsx.GapError
	if errors.As(err, &gap) {
		u.gaps++
		ui.Warn("%s: %s nicht lesbar – dort stehen Nullen", f.Path, ui.SI(gap.Missing))
		origin += "; " + gap.Error()
		err = nil
	}
	if err != nil {
		u.recoverFailed(f.Path, tmp, dst, err)
	} else {
		u.nl.Commit(tmp, dst)
		u.recovered++
		if activeCase != "" {
			u.rescued = append(u.rescued, [2]string{dst, origin})
		}
	}
	ui.EmitProgress("Wiederherstellen", int64(u.recovered+u.failed), -1)
}

// recoverFailed meldet eine nicht gerettete Datei. Was schon gelesen war, bleibt mit dem Zusatz UNVOLLSTAENDIG
// liegen; bei vollem Ziel wird es entfernt.
func (u *undeleteJob) recoverFailed(path, tmp, dst string, err error) {
	u.failed++
	var filter *xz.FilterError
	if errors.As(err, &filter) {
		u.filterFehlt = filter
	}
	ui.Err("%s: %v", path, err)
	full := disk.SaysFull(err)
	if full {
		u.full = err
	}
	st, serr := os.Stat(tmp)
	if serr != nil {
		return
	}
	if full || st.Size() == 0 {
		_ = os.Remove(tmp)
		return
	}
	ext := filepath.Ext(dst)
	part := uniquePath(strings.TrimSuffix(dst, ext)+".UNVOLLSTAENDIG"+ext, u.nl.Taken)
	u.nl.Commit(tmp, part)
	ui.Warn("%s: nur teilweise gerettet, liegt unter %s", path, part)
}

// wait gibt allen geretteten Dateien ihre Namen und zählt die, bei denen das nicht ging.
func (u *undeleteJob) wait() {
	if u.nl == nil {
		return
	}
	for _, f := range u.nl.Wait() {
		ui.Err("%s: %v", f.Path, f.Err)
		if u.recovered > 0 {
			u.recovered--
		}
		u.failed++
		if disk.SaysFull(f.Err) {
			u.full = f.Err
			_ = os.Remove(f.Temp)
		} else {
			ui.Warn("Der Inhalt liegt noch unter %s", f.Temp)
		}
		for i, r := range u.rescued {
			if r[0] == f.Path {
				u.rescued = append(u.rescued[:i], u.rescued[i+1:]...)
				break
			}
		}
	}
}

// finish gibt das Ergebnis aus. Ein Fehler ist es nur, wenn sich kein einziges Dateisystem lesen ließ.
func (u *undeleteJob) finish(src disk.Device) error {
	u.wait()
	var unread error
	if u.listed == 0 {
		unread = u.lastErr
	}
	if u.asJSON {
		if u.entries == nil {
			u.entries = []undeleteEntry{}
		}
		b, _ := json.Marshal(u.entries)
		os.Stdout.Write(append(b, '\n'))
		if unread == nil && u.filterFehlt != nil {
			return u.incomplete()
		}
		return unread
	}
	if (u.snap != "" || u.listSnaps || u.apfsVol != "") && u.apfsSeen == 0 && u.opened > 0 {
		return fmt.Errorf("kein APFS-Dateisystem gefunden – Volumes und Snapshots gibt es nur bei APFS")
	}
	if u.listSnaps {
		return unread
	}
	ui.Printf("\nDateien gefunden: %d", u.total)
	if u.knownHidden > 0 {
		ui.Printf(" (laut Hashliste bekannte, ausgeblendete Dateien: %d)", u.knownHidden)
	}
	if u.out != "" {
		ui.Printf(", wiederhergestellt: %d, nach %s, Fehler: %d", u.recovered, u.out, u.failed)
		if u.gaps > 0 {
			ui.Printf(" – %d davon mit Lücken (nicht lesbare Stellen)", u.gaps)
		}
		if len(u.rescued) > 0 {
			u.writeHashList()
		}
	} else {
		ui.Printf(" – zum Wiederherstellen --out ORDNER angeben (nicht auf dem Quelllaufwerk!)")
	}
	ui.Println()
	if unread == nil {
		return u.incomplete()
	}
	if u.opened > 0 {
		return fmt.Errorf("Dateisystem nicht lesbar")
	}
	if h := lvmHint(src, u.src); h != "" {
		return errors.New(h)
	}
	if h := spacesHint(src, u.src); h != "" {
		return errors.New(h)
	}
	return fmt.Errorf("kein unterstütztes Dateisystem gefunden")
}

// incomplete: Ein voller Zielordner, fehlende vorhandene Dateien oder gar kein Treffer sind ein Fehler – sonst hält man
// eine halbe Rettung für fertig. Dass sich einzelne gelöschte Dateien nicht mehr lesen lassen, ist dagegen normal.
func (u *undeleteJob) incomplete() error {
	switch {
	case u.full != nil:
		return fmt.Errorf("Rettung unvollständig, fertige Dateien: %d: %w", u.recovered, u.full)
	case u.failed > 0 && (u.existing || u.recovered == 0):
		return fmt.Errorf("Rettung unvollständig, fehlende Dateien: %d, die Gründe stehen oben", u.failed)
	case u.filterFehlt != nil && u.out != "":
		return fmt.Errorf("Rettung unvollständig: %w", u.filterFehlt)
	}
	return nil
}

// writeHashList legt für die Fallakte eine Hashliste aller geretteten Dateien in den Zielordner.
func (u *undeleteJob) writeHashList() {
	var hl strings.Builder
	hl.WriteString("# SHA-256  gerettete Datei  (Originalpfad)\n")
	for _, r := range u.rescued {
		h, _, err := fall.FileHash(r[0])
		if err != nil {
			h = "FEHLER:" + err.Error()
		}
		rel, _ := filepath.Rel(u.out, r[0])
		fmt.Fprintf(&hl, "%s  %s  (%s)\n", h, filepath.ToSlash(rel), r[1])
	}
	lp := filepath.Join(u.out, "fpt-hashliste-"+time.Now().Format("20060102-150405")+".txt")
	if err := writeOutput(lp, []byte(hl.String()), 0o644); err == nil {
		caseFile(fmt.Sprintf("Hashliste der %d geretteten Dateien", len(u.rescued)), lp, map[string]string{"quelle": u.src, "ziel": u.out})
	}
}

// printAPFSSnapshots listet die Volumes eines APFS-Containers und die Snapshots des gewählten Volumes.
func printAPFSSnapshots(a *fsx.APFS, off int64) {
	ui.Header(ui.Tf("APFS-Container bei Offset %d", off))
	var rows [][]string
	for _, v := range a.VolumeList() {
		mark := ""
		if v.Name == a.VolumeName() {
			mark = "*"
		}
		enc := ""
		if v.Encrypted {
			enc = ui.T("verschlüsselt")
		}
		rows = append(rows, []string{fmt.Sprint(v.Index) + mark, ui.Raw(v.Name), ui.T(v.Role), fmt.Sprint(v.Snapshots), enc})
	}
	ui.Table(os.Stdout, []string{"Nr.", "Volume", "Rolle", "Snapshots", ""}, rows)
	snaps, err := a.Snapshots()
	if err != nil {
		ui.Warn("%v", err)
		return
	}
	if len(snaps) == 0 {
		ui.Info("Volume %q hat keine Snapshots", a.VolumeName())
		return
	}
	ui.Printf("\n%s\n", ui.Tf("Snapshots von %q (älteste zuerst):", a.VolumeName()))
	rows = nil
	for _, s := range snaps {
		rows = append(rows, []string{s.Created.Local().Format("02.01.2006 15:04:05"), fmt.Sprint(s.XID), ui.Raw(s.Name)})
	}
	ui.Table(os.Stdout, []string{"Erstellt", "Transaktion", "Name"}, rows)
	ui.Info("Inhalt eines Snapshots: fpt undelete QUELLE --snapshot NAME [--out ORDNER]")
}

func cleanPath(p string) string {
	r := strings.NewReplacer(":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "\x00", "")
	return r.Replace(p)
}

func uniquePath(p string, taken ...func(string) bool) string {
	used := func(q string) bool {
		for _, t := range taken { // zuerst: was noch auf seinen Namen wartet, ist auf der Platte nicht zu sehen
			if t(q) {
				return true
			}
		}
		_, err := os.Stat(q)
		return err == nil
	}
	if !used(p) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		q := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if !used(q) {
			return q
		}
	}
}
