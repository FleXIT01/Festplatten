package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/resize"
	"github.com/flexit01/festplatten/internal/ui"
)

// umbauOpts sind die Schalter für „part resize/move/umbau“.
type umbauOpts struct {
	journal, probe, probeDir string
	resume, noVerify, dryRun bool
	noJournal, asJSON        bool
	forceSys                 bool
}

// layoutPart ist eine Partition, wie sie die Oberfläche für den Editor braucht.
type layoutPart struct {
	Index   int      `json:"index"`
	Start   uint64   `json:"start"`
	End     uint64   `json:"end"`
	FS      string   `json:"fs,omitempty"`
	Label   string   `json:"label,omitempty"`
	Type    string   `json:"type,omitempty"`
	Shrink  bool     `json:"shrink"`
	Grow    bool     `json:"grow"`
	Move    bool     `json:"move"`
	Mounted []string `json:"mounted,omitempty"`
	Why     string   `json:"why,omitempty"` // warum nicht umbaubar
}

type layoutInfo struct {
	Device      string       `json:"device"`
	Kind        string       `json:"kind"`
	SectorSize  int          `json:"sector_size"`
	Sectors     uint64       `json:"sectors"`
	FirstUsable uint64       `json:"first_usable"`
	LastUsable  uint64       `json:"last_usable"`
	Align       uint64       `json:"align"`
	Parts       []layoutPart `json:"partitions"`
	Tools       bool         `json:"tools"` // Linux-Werkzeuge vorhanden (sonst nur Windows-Bordmittel)
	OS          string       `json:"os"`
}

// mountedParts liefert je Partitionsanfang (Byte) die Einhängepunkte.
func mountedParts(dev string) map[int64][]string {
	m := map[int64][]string{}
	inf := disk.InfoFor(dev)
	if inf == nil {
		return m
	}
	for _, p := range inf.Partitions {
		if len(p.Mountpoints) > 0 {
			m[p.Start] = p.Mountpoints
		}
	}
	return m
}

func layoutOf(dev string, t *part.Table) layoutInfo {
	ss := uint64(t.SectorSize)
	li := layoutInfo{Device: dev, Kind: t.Kind, SectorSize: t.SectorSize, Sectors: t.DiskSectors, FirstUsable: t.FirstUsable,
		LastUsable: t.LastUsable, Align: uint64(part.Align) / ss, OS: runtime.GOOS}
	li.Tools = true // Linux-Werkzeuge, Windows-Bordmittel bzw. diskutil; was fehlt, meldet der Plan
	mounted := mountedParts(dev)
	for _, p := range t.Partitions {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 {
			continue
		}
		lp := layoutPart{Index: p.Index, Start: p.StartLBA, End: p.EndLBA, Type: ui.T(p.TypeName), Move: true}
		if p.FS != nil {
			lp.FS, lp.Label = p.FS.Type, p.FS.Label
		}
		c := resize.FSCaps(lp.FS)
		lp.Shrink, lp.Grow = c.Shrink, c.Grow
		switch {
		case p.Logical:
			lp.Why = "logische Partition (MBR) – vorher in GPT umwandeln"
		case p.TypeID == "bios":
			lp.Why = "BIOS-Boot-Partition – darf nicht verändert werden"
		}
		if mp := mounted[int64(p.StartLBA*ss)]; len(mp) > 0 {
			lp.Mounted = mp
			lp.Why = "eingehängt (" + strings.Join(mp, ", ") + ") – erst aushängen"
		}
		if lp.Why != "" {
			lp.Shrink, lp.Grow, lp.Move = false, false, false
		}
		li.Parts = append(li.Parts, lp)
	}
	return li
}

// parseWant liest „NR:start=1M,size=60G“ (Größen in Byte, mit Einheit; size=max erlaubt).
func parseWant(s string, t *part.Table) (resize.Want, error) {
	ss := uint64(t.SectorSize)
	var w resize.Want
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return w, fmt.Errorf("%q: Form NR:start=…,size=… erwartet", s)
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return w, fmt.Errorf("%q: Partitionsnummer fehlt", s)
	}
	w.Index = n
	for _, kv := range strings.Split(s[i+1:], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return w, fmt.Errorf("%q: %q ist keine Angabe der Form schlüssel=wert", s, kv)
		}
		switch k {
		case "start", "anfang":
			b, err := ui.ParseSize(v)
			if err != nil {
				return w, err
			}
			if uint64(b)%ss != 0 {
				return w, fmt.Errorf("Anfang %s ist kein Vielfaches der Sektorgröße", v)
			}
			w.Start = uint64(b) / ss
		case "size", "groesse", "größe":
			if v == "max" {
				w.Sectors = ^uint64(0)
				continue
			}
			b, err := ui.ParseSize(v)
			if err != nil {
				return w, err
			}
			w.Sectors = uint64(b) / ss
		default:
			return w, fmt.Errorf("unbekannte Angabe %q (start, size)", k)
		}
	}
	return w, nil
}

// resolveMax setzt „size=max“: bis zur nächsten Partition (in der neuen Lage) bzw. zum Ende.
func resolveMax(ws []resize.Want, t *part.Table) {
	align := uint64(part.Align) / uint64(t.SectorSize)
	start := map[int]uint64{}
	size := map[int]uint64{}
	for _, p := range t.Partitions {
		start[p.Index], size[p.Index] = p.StartLBA, p.Sectors()
	}
	for _, w := range ws {
		if w.Start != 0 {
			start[w.Index] = w.Start
		}
		if w.Sectors != 0 && w.Sectors != ^uint64(0) {
			size[w.Index] = w.Sectors
		}
	}
	for i := range ws {
		if ws[i].Sectors != ^uint64(0) {
			continue
		}
		s := start[ws[i].Index]
		limit := t.LastUsable + 1
		for idx, o := range start {
			if idx != ws[i].Index && o > s && o < limit {
				limit = o
			}
		}
		end := limit / align * align // auf 1 MiB abrunden
		if end <= s {
			end = limit
		}
		ws[i].Sectors = end - s
	}
}

func cmdPartUmbau(c *command, sub string, pos []string, o umbauOpts) error {
	dev := pos[1]
	if o.resume {
		return umbauResume(dev, o)
	}
	d, err := openRead(dev, false)
	if err != nil {
		return err
	}
	t, err := part.Read(d)
	if err != nil {
		d.Close()
		return err
	}
	size := d.Size()
	d.Close()
	if sub == "layout" {
		printJSON(layoutOf(dev, t))
		return nil
	}
	wants, err := umbauWants(sub, pos, t)
	if err != nil {
		return err
	}
	return umbauExec(dev, t, size, wants, o)
}

// umbauWants übersetzt den Unterbefehl in die gewünschten Partitionen.
func umbauWants(sub string, pos []string, t *part.Table) ([]resize.Want, error) {
	one := func(w resize.Want, err error) ([]resize.Want, error) { return []resize.Want{w}, err }
	switch sub {
	case "resize", "groesse":
		if len(pos) < 4 {
			return nil, fmt.Errorf("Form: part resize GERÄT NR GRÖSSE|max")
		}
		return one(parseWant(pos[2]+":size="+pos[3], t))
	case "grow", "vergroessern":
		if len(pos) < 3 {
			return nil, fmt.Errorf("Form: part grow GERÄT NR")
		}
		return one(parseWant(pos[2]+":size=max", t))
	case "shrink", "verkleinern":
		if len(pos) < 4 {
			return nil, fmt.Errorf("Form: part shrink GERÄT NR GRÖSSE")
		}
		return one(parseWant(pos[2]+":size="+pos[3], t))
	case "move", "verschieben":
		if len(pos) < 4 {
			return nil, fmt.Errorf("Form: part move GERÄT NR ZIEL (Anfang in Byte, +500M/-500M oder anfang/ende)")
		}
		return one(moveWant(pos[2], pos[3], t))
	case "ausdehnen", "extend", "c-vergroessern":
		idx, err := partArg(pos, 2, t, resize.PickGrow)
		if err != nil {
			return nil, err
		}
		ui.Info("Vergrößere %s um den freien Platz dahinter.", resize.Describe(t, idx))
		return resize.WantsGrowInto(t, idx)
	case "platz", "make-space":
		if len(pos) < 3 {
			return nil, fmt.Errorf("Form: part platz GERÄT GRÖSSE [NR]")
		}
		b, err := ui.ParseSize(pos[2])
		if err != nil {
			return nil, err
		}
		idx, err := partArg(pos, 3, t, resize.PickShrink)
		if err != nil {
			return nil, err
		}
		ui.Info("Verkleinere %s um %s; der Platz wird dahinter frei.", resize.Describe(t, idx), ui.SI(b))
		return resize.WantsMakeSpace(t, idx, b)
	}
	if len(pos) < 3 { // umbau
		return nil, fmt.Errorf("Form: part umbau GERÄT NR:start=…,size=… [NR:…]")
	}
	var wants []resize.Want
	for _, a := range pos[2:] {
		w, err := parseWant(a, t)
		if err != nil {
			return nil, err
		}
		wants = append(wants, w)
	}
	return wants, nil
}

// partArg liest die Partitionsnummer an Stelle i; fehlt sie, sucht pick die passende.
func partArg(pos []string, i int, t *part.Table, pick func(*part.Table) (int, error)) (int, error) {
	if len(pos) <= i {
		return pick(t)
	}
	n, err := strconv.Atoi(pos[i])
	if err != nil {
		return 0, fmt.Errorf("Partitionsnummer %q ungültig", pos[i])
	}
	return n, nil
}

// umbauExec plant und führt die Wünsche aus (gemeinsam für alle Umbau-Befehle und Assistenten).
func umbauExec(dev string, t *part.Table, size int64, wants []resize.Want, o umbauOpts) error {
	resolveMax(wants, t)
	tools := resize.SystemTools{Log: func(s string) { ui.Info("%s", s) }}
	path := disk.ResolvePath(dev)
	minSize := func(p part.Partition) (int64, error) {
		if p.FS != nil && resize.NativeFS(p.FS.Type) {
			// FAT16/FAT32/exFAT: fpt rechnet selbst (auf jedem System)
			d, err := openRead(dev, false)
			if err != nil {
				return 0, err
			}
			defer d.Close()
			return resize.FATMinSize(d, int64(p.StartLBA)*int64(t.SectorSize))
		}
		if p.FS == nil {
			return 0, fmt.Errorf("unbekanntes Dateisystem")
		}
		return tools.MinSize(p.FS.Type, resize.Region{Path: path, Off: int64(p.StartLBA) * int64(t.SectorSize), Size: int64(p.Sectors()) * int64(t.SectorSize)})
	}
	pl, err := resize.NewPlan(path, size, t, wants, minSize)
	if err != nil {
		if o.asJSON {
			printJSON(map[string]interface{}{"error": err.Error(), "layout": layoutOf(dev, t)})
			return nil
		}
		return err
	}
	if runtime.GOOS == "windows" && ntfsInPlace(pl) {
		// nur NTFS an Ort und Stelle verkleinern/vergrößern: das macht Windows im laufenden Betrieb –
		// so geht auch „C: vergrößern“, ohne das Systemlaufwerk zu sperren
		return windowsResize(dev, t, wants, o)
	}
	if o.asJSON {
		var texts []string
		for _, s := range pl.Steps {
			texts = append(texts, s.Text(pl.SectorSize))
		}
		printJSON(map[string]interface{}{"plan": pl, "steps": texts, "layout": layoutOf(dev, t)})
		return nil
	}
	showPlan(pl)
	if o.dryRun {
		ui.OK("Nur angezeigt (--dry-run) – nichts verändert.")
		return nil
	}
	if err := umbauChecks(dev, t, pl); err != nil {
		return err
	}
	if err := umbauCheckFS(dev, path, t, pl, tools); err != nil {
		return err
	}
	if err := umbauProbe(path, size, pl, o, tools); err != nil {
		return err
	}
	journal, done, err := umbauJournal(o, pl)
	if err != nil {
		return err
	}
	if done != nil {
		defer done()
	}
	if !ui.Confirm(fmt.Sprintf("Umbau von %s jetzt ausführen? (vorher eine Datensicherung wird dringend empfohlen)", dev)) {
		return fmt.Errorf("abgebrochen")
	}
	if err := saveTableBackup(dev); err != nil {
		ui.Warn("Sicherung der Partitionstabelle: %v", err)
	}
	w, _, err := openForWrite(dev, o.forceSys, false)
	if err != nil {
		return err
	}
	defer w.Close()
	if journal != "" {
		ui.Info("Journal: %s – nach einem Abbruch: fpt part umbau %s --resume --journal %s", journal, dev, resumeArg(o, journal))
	}
	if err := resize.Run(w, pl, umbauRunOpts(journal, o, tools)); err != nil {
		return umbauFailed(err, dev, journal, o)
	}
	if journal != "" {
		os.Remove(journal)
	}
	ui.OK("Umbau abgeschlossen; alle Dateisysteme geprüft.")
	for _, wmsg := range pl.Warnings {
		ui.Warn("%s", wmsg)
	}
	return nil
}

// umbauCheckFS prüft die Dateisysteme vor dem ersten Schreiben. Ein schon beschädigtes wird nicht umgebaut.
func umbauCheckFS(dev, path string, t *part.Table, pl *resize.Plan, tools resize.Tools) error {
	ui.Info("Prüfe die Dateisysteme vor dem Umbau …")
	ss := int64(t.SectorSize)
	rd, err := openRead(dev, false)
	if err != nil {
		return err
	}
	defer rd.Close()
	checked := map[int]bool{}
	for _, s := range pl.Steps {
		if checked[s.Index] || !resize.FSCheckable(s.FS) {
			continue
		}
		checked[s.Index] = true
		if err := resize.CheckFS(rd, tools, s.FS, resize.Region{Path: path, Off: int64(s.From.Start) * ss, Size: int64(s.From.Sectors()) * ss}); err != nil {
			return fmt.Errorf("Partition %d (%s) ist schon vor dem Umbau nicht in Ordnung – zuerst reparieren:\n%v", s.Index, s.FS, err)
		}
	}
	return nil
}

// umbauFailed sagt dazu, wie es weitergeht.
func umbauFailed(err error, dev, journal string, o umbauOpts) error {
	if journal == "" {
		return err
	}
	return fmt.Errorf("%v\nFortsetzen: fpt part umbau %s --resume --journal %s", err, dev, resumeArg(o, journal))
}

// ntfsInPlace: der Plan ändert nur NTFS-Partitionen an Ort und Stelle (kein Verschieben, kein FAT).
func ntfsInPlace(pl *resize.Plan) bool {
	n := 0
	for _, s := range pl.Steps {
		if strings.ToLower(s.FS) != "ntfs" || s.Kind == resize.StepMove || s.From.Start != s.To.Start {
			return false
		}
		if s.Kind == resize.StepShrink || s.Kind == resize.StepGrow {
			n++
		}
	}
	return n > 0
}

func moveWant(nr, to string, t *part.Table) (resize.Want, error) {
	n, err := strconv.Atoi(nr)
	if err != nil {
		return resize.Want{}, fmt.Errorf("Partitionsnummer %q ungültig", nr)
	}
	var p *part.Partition
	for i := range t.Partitions {
		if t.Partitions[i].Index == n {
			p = &t.Partitions[i]
		}
	}
	if p == nil {
		return resize.Want{}, fmt.Errorf("Partition %d gibt es nicht", n)
	}
	ss := uint64(t.SectorSize)
	align := uint64(part.Align) / ss
	switch to {
	case "anfang", "links", "start":
		lo := t.FirstUsable
		for _, o := range t.Partitions {
			if o.Index != n && o.EndLBA < p.StartLBA && o.EndLBA+1 > lo {
				lo = o.EndLBA + 1
			}
		}
		return resize.Want{Index: n, Start: (lo + align - 1) / align * align}, nil
	case "ende", "rechts", "end":
		hi := t.LastUsable + 1
		for _, o := range t.Partitions {
			if o.Index != n && o.StartLBA > p.EndLBA && o.StartLBA < hi {
				hi = o.StartLBA
			}
		}
		s := (hi - p.Sectors()) / align * align
		return resize.Want{Index: n, Start: s}, nil
	}
	if strings.HasPrefix(to, "+") || strings.HasPrefix(to, "-") {
		b, err := ui.ParseSize(to[1:])
		if err != nil {
			return resize.Want{}, err
		}
		d := uint64(b) / ss
		if to[0] == '-' {
			if d > p.StartLBA {
				return resize.Want{}, fmt.Errorf("so weit nach vorn geht es nicht")
			}
			return resize.Want{Index: n, Start: p.StartLBA - d}, nil
		}
		return resize.Want{Index: n, Start: p.StartLBA + d}, nil
	}
	b, err := ui.ParseSize(to)
	if err != nil {
		return resize.Want{}, err
	}
	return resize.Want{Index: n, Start: uint64(b) / ss}, nil
}

func showPlan(pl *resize.Plan) {
	ui.Println(ui.Bold("Geplanter Umbau:"))
	for i, s := range pl.Steps {
		ui.Printf("  %d. %s\n", i+1, s.Text(pl.SectorSize))
	}
	for _, w := range pl.Warnings {
		ui.Warn("%s", w)
	}
}

// umbauChecks: Werkzeuge vorhanden, nichts Betroffenes eingehängt.
func umbauChecks(dev string, t *part.Table, pl *resize.Plan) error {
	var miss []string
	seen := map[string]bool{}
	for _, s := range pl.Steps {
		for _, m := range resize.Available(s.FS) {
			if !seen[m] {
				seen[m] = true
				miss = append(miss, m)
			}
		}
	}
	if len(miss) > 0 {
		return fmt.Errorf("es fehlen Programme: %s – im fpt-Live-System sind sie dabei; unter Linux nachinstallieren (e2fsprogs, ntfs-3g, xfsprogs, btrfs-progs)", strings.Join(miss, ", "))
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		// Windows sperrt beim Öffnen alle Volumes des Laufwerks, macOS hängt sie aus – beides scheitert
		// verständlich, wenn eines in Benutzung ist (z. B. C: bzw. das Startvolume)
		return nil
	}
	mounted := mountedParts(dev)
	ss := int64(t.SectorSize)
	for _, s := range pl.Steps {
		if mp := mounted[int64(s.From.Start)*ss]; len(mp) > 0 {
			return fmt.Errorf("Partition %d ist eingehängt (%s) – erst aushängen; eine Partition, von der das System läuft, nur aus dem fpt-Live-System umbauen", s.Index, strings.Join(mp, ", "))
		}
	}
	return nil
}

func umbauProbe(path string, size int64, pl *resize.Plan, o umbauOpts, tools resize.Tools) error {
	if o.probe == "nein" || o.probe == "no" {
		ui.Warn("Probelauf abgeschaltet (--probe nein).")
		return nil
	}
	dir := o.probeDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := resize.ProbeAvailable(pl, dir); err != nil {
		if o.probe == "ja" || o.probe == "yes" {
			return fmt.Errorf("Probelauf nicht möglich: %v", err)
		}
		ui.Warn("Kein Probelauf: %v. Die Dateisysteme wurden vorab geprüft; der Umbau selbst ist nicht vorab erprobt.", err)
		return nil
	}
	ui.Info("Probelauf auf einer Schattenkopie (das Laufwerk bleibt dabei unverändert) …")
	popt := resize.Options{Verify: false, Tools: tools, Log: func(s string) { ui.Info("  Probe: %s", s) }}
	if err := resize.Probe(path, size, pl, dir, popt); err != nil {
		if errors.Is(err, resize.ErrProbeSpace) && o.probe != "ja" && o.probe != "yes" {
			ui.Warn("Kein vollständiger Probelauf: der Platz für die Schattenkopie in %s reichte nicht (mit --probe-dir mehr Platz geben). Am Laufwerk wurde nichts verändert; die Dateisysteme wurden vorab geprüft.", dir)
			return nil
		}
		return fmt.Errorf("Probelauf fehlgeschlagen – am Laufwerk wurde nichts verändert:\n%v", err)
	}
	ui.OK("Probelauf erfolgreich: alle Schritte gingen durch und die Dateisysteme sind danach in Ordnung.")
	return nil
}

// umbauJournal bestimmt die Journal-Datei: --journal DATEI|ORDNER|USB-GERÄT, sonst im Einstellungsordner.
// Im Live-System liegt der Einstellungsordner im Arbeitsspeicher – dort muss ein Stick angegeben werden.
const umbauJournalName = "fpt-umbau.json"

func umbauJournalDefault() (string, error) {
	d, err := os.UserConfigDir()
	return filepath.Join(d, "fpt", umbauJournalName), err
}

func umbauJournal(o umbauOpts, pl *resize.Plan) (string, func(), error) {
	if o.noJournal {
		ui.Warn("Ohne Journal (--no-journal): ein Abbruch beim Verschieben kann nicht fortgesetzt werden.")
		return "", nil, nil
	}
	if o.journal == "" {
		if runningLive() {
			return "", nil, fmt.Errorf("im Live-System muss das Journal auf einen zweiten USB-Stick: --journal /dev/sdX (der Stick wird eingehängt) – sonst geht es bei Stromausfall verloren. Bewusst ohne: --no-journal")
		}
		p, err := umbauJournalDefault()
		if err != nil {
			return "", nil, err
		}
		os.MkdirAll(filepath.Dir(p), 0o700)
		return p, nil, nil
	}
	st, err := os.Stat(o.journal)
	switch {
	case err == nil && st.IsDir():
		return filepath.Join(o.journal, umbauJournalName), nil, nil
	case err == nil && st.Mode()&os.ModeDevice != 0:
		mnt, done, err := mountForCerts(o.journal, false)
		if err != nil {
			return "", nil, err
		}
		cl := func() {
			if done != nil {
				done()
			}
		}
		return filepath.Join(mnt, umbauJournalName), cl, nil
	}
	return o.journal, nil, nil
}

// resumeArg: was beim Fortsetzen hinter --journal stehen muss (das Gerät des Sticks bzw. die Datei).
func resumeArg(o umbauOpts, journal string) string {
	if o.journal != "" {
		return o.journal
	}
	return journal
}

func umbauRunOpts(journal string, o umbauOpts, tools resize.Tools) resize.Options {
	var pr *ui.Progress
	cur := -1
	warned := false
	return resize.Options{Journal: journal, Verify: !o.noVerify, Tools: tools, Stop: stopped,
		Log: func(s string) {
			if pr != nil {
				pr.Finish()
				pr, cur = nil, -1
			}
			ui.Info("%s", s)
		},
		Progress: func(step int, text string, done, total int64) {
			if pr == nil || cur != step {
				if pr != nil {
					pr.Finish()
				}
				pr, cur = ui.NewProgress(text, total), step
				pr.Resume(done)
			}
			pr.Set(done)
			if journal == "" && stopped() && !warned {
				warned = true
				ui.Warn("Ohne Journal lässt sich der Umbau nicht anhalten – er läuft fertig. Bitte nicht ausschalten.")
			}
		}}
}

func umbauResume(dev string, o umbauOpts) error {
	if o.journal == "" && !runningLive() {
		if d, err := os.UserConfigDir(); err == nil {
			o.journal = filepath.Join(d, "fpt")
		}
	}
	if o.journal == "" {
		return fmt.Errorf("zum Fortsetzen das Journal angeben: --journal /dev/sdX bzw. DATEI")
	}
	journal, done, err := umbauJournal(o, nil)
	if err != nil {
		return err
	}
	if done != nil {
		defer done()
	}
	st, err := resize.ReadJournal(journal)
	if os.IsNotExist(err) {
		return fmt.Errorf("kein unterbrochener Umbau gefunden (%s)", journal)
	}
	if err != nil {
		return err
	}
	ui.Info("Unterbrochener Umbau gefunden: Schritt %d von %d.", st.Step+1, len(st.Plan.Steps))
	showPlan(st.Plan)
	if !ui.Confirm("Umbau fortsetzen?") {
		return fmt.Errorf("abgebrochen")
	}
	w, _, err := openForWrite(dev, o.forceSys, false)
	if err != nil {
		return err
	}
	defer w.Close()
	tools := resize.SystemTools{Log: func(s string) { ui.Info("%s", s) }}
	if err := resize.Resume(w, umbauRunOpts(journal, o, tools)); err != nil {
		return umbauFailed(err, dev, journal, o)
	}
	os.Remove(journal)
	ui.OK("Umbau abgeschlossen.")
	return nil
}

// saveTableBackup legt vor dem Umbau eine Sicherung der Partitionstabelle im Einstellungsordner ab.
func saveTableBackup(dev string) error {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(cfg, "fpt", "tabellen")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	d, err := openRead(dev, false)
	if err != nil {
		return err
	}
	defer d.Close()
	name := strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(filepath.Base(dev))
	f := filepath.Join(dir, name+"-vor-umbau.json")
	if _, err := part.SaveBackup(d, f); err != nil {
		return err
	}
	ui.Info("Partitionstabelle gesichert: %s (zurück: fpt part restore %s %s --force)", f, dev, f)
	return nil
}
