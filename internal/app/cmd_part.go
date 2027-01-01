package app

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "part", aliases: []string{"partition", "partitionen"}, group: "Partitionen",
		short: "Partitionieren: anzeigen, anlegen, löschen, formatieren, vergrößern, reparieren, verlorene finden",
		usage: `part show GERÄT
       part create-table GERÄT gpt|mbr
       part add GERÄT [--size 10G] [--start BYTES] [--type linux|windows|efi|swap|fat32|...] [--name NAME] [--format fat32|ntfs|ext4|exfat|xfs|btrfs] [--label L]
       part delete GERÄT NR
       part resize GERÄT NR GRÖSSE|max          (Partition samt Dateisystem verkleinern/vergrößern)
       part grow GERÄT NR                       (samt Dateisystem bis zur nächsten Partition vergrößern)
       part shrink GERÄT NR GRÖSSE              (samt Dateisystem verkleinern, z. B. 200G)
       part move GERÄT NR ZIEL                  (verschieben: Anfang in Byte, +500M/-500M, anfang oder ende)
       part umbau GERÄT NR:start=…,size=… …     (mehrere Partitionen auf einmal; size=max erlaubt)
       part umbau GERÄT --resume --journal J    (unterbrochenen Umbau fortsetzen)
       part ausdehnen GERÄT [NR]                (Assistent „C: vergrößern“: freien Platz dazunehmen, Partitionen dahinter ans Ende)
       part platz GERÄT GRÖSSE [NR]             (Assistent „Platz schaffen“, z. B. für Linux: größte Partition verkleinern)
       part layout GERÄT                        (Aufteilung als JSON für den Editor)
       part format GERÄT NR --fs fat32|ntfs|ext4|exfat|xfs|btrfs|hfs+|apfs [--label L]
       part scan GERÄT [--deep] [--write gpt|mbr] (verlorene Partitionen finden & Tabelle neu schreiben)
       part fix GERÄT                           (GPT aus Sicherung reparieren / Sicherung ans Ende)
       part bootfix GERÄT NR                    (NTFS/FAT32/exFAT-Bootsektor aus Sicherung)
       part backup GERÄT DATEI.json | part restore GERÄT DATEI.json [--force]
       part convert GERÄT gpt|mbr [--dry-run]   (MBR ↔ GPT ohne Datenverlust, vorher automatische Sicherung)
       part types`, run: cmdPart})
}

func cmdPart(args []string) error {
	c := find("part")
	fs := flags(c)
	sizeS := fs.String("size", "", "Größe (z. B. 512M, 100G; leer = Rest)")
	startS := fs.String("start", "", "Startposition in Bytes (leer = automatisch, 1-MiB-ausgerichtet)")
	typ := fs.String("type", "", "Partitionstyp")
	name := fs.String("name", "", "GPT-Partitionsname")
	format := fs.String("format", "", "nach dem Anlegen formatieren")
	fsType := fs.String("fs", "", "Dateisystem für 'format'")
	label := fs.String("label", "", "Datenträgername")
	deep := fs.Bool("deep", false, "scan: jede Sektorgrenze prüfen")
	writeKind := fs.String("write", "", "scan: gefundene Partitionen als neue Tabelle schreiben (gpt|mbr)")
	force := fs.Bool("force", false, "restore: trotz abweichender Größe")
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben")
	dryRun := fs.Bool("dry-run", false, "convert/umbau: nur prüfen und anzeigen, nichts schreiben")
	journal := fs.String("journal", "", "umbau: Journal (Datei, Ordner oder USB-Stick wie /dev/sdc1) – zum Fortsetzen nach Abbruch")
	resume := fs.Bool("resume", false, "umbau: unterbrochenen Umbau anhand des Journals fortsetzen")
	noJournal := fs.Bool("no-journal", false, "umbau: ohne Journal (nicht fortsetzbar)")
	probe := fs.String("probe", "auto", "umbau: Probelauf auf Schattenkopie: auto|ja|nein")
	probeDir := fs.String("probe-dir", "", "umbau: Ordner für die Schattenkopie (Standard: temporärer Ordner)")
	noVerify := fs.Bool("no-verify", false, "umbau: verschobene Daten nicht nachlesen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) >= 1 && pos[0] == "types" {
		ui.Println("GPT-Typen (--type):")
		for _, t := range part.GPTTypeAliases() {
			ui.Println("  " + t)
		}
		ui.Println("\nMBR-Typen: linux, ntfs, exfat, fat32, fat16, swap, lvm, raid, efi, hfs oder Hex (0x83)")
		return nil
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	sub, dev := pos[0], pos[1]
	o := &partOpts{c: c, pos: pos, dev: dev, size: *sizeS, start: *startS, typ: *typ, name: *name, mkfs: *format, fsType: *fsType,
		label: *label, deep: *deep, writeKind: *writeKind, force: *force, asJSON: *asJSON, forceSys: *forceSys, dryRun: *dryRun}
	switch sub {
	case "show", "anzeigen":
		return o.show()
	case "create-table", "mklabel":
		return o.createTable()
	case "add", "neu":
		return o.add()
	case "delete", "del", "loeschen":
		return o.delete()
	case "shrink", "verkleinern", "grow", "vergroessern", "resize", "groesse", "move", "verschieben", "umbau", "layout",
		"ausdehnen", "extend", "c-vergroessern", "platz", "make-space":
		return cmdPartUmbau(c, sub, pos, umbauOpts{journal: *journal, probe: *probe, probeDir: *probeDir, resume: *resume,
			noVerify: *noVerify, dryRun: o.dryRun, noJournal: *noJournal, asJSON: o.asJSON, forceSys: o.forceSys})
	case "format":
		return o.format()
	case "scan", "suchen":
		return o.scan()
	case "convert", "umwandeln":
		return o.convert()
	case "fix", "reparieren":
		return o.fix()
	case "bootfix":
		return o.bootfix()
	case "backup", "sichern":
		return o.backup()
	case "restore":
		return o.restore()
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q", sub)
	}
}

// partOpts sind Laufwerk und Optionen eines 'fpt part'-Aufrufs. Je Unterbefehl gibt es eine Methode.
type partOpts struct {
	c   *command
	pos []string // Unterbefehl, Laufwerk, weitere Angaben
	dev string

	size, start, typ, name string
	mkfs                   string // --format: nach dem Anlegen formatieren
	fsType, label          string
	writeKind              string // --write: gefundene Partitionen als neue Tabelle schreiben
	deep, force, asJSON    bool
	forceSys, dryRun       bool
}

// openTable öffnet das Laufwerk nur zum Lesen und liest seine Tabelle.
func (o *partOpts) openTable() (disk.Device, *part.Table, error) {
	d, err := openRead(o.dev, false)
	if err != nil {
		return nil, nil, err
	}
	t, err := part.Read(d)
	if err != nil {
		d.Close()
		return nil, nil, err
	}
	return d, t, nil
}

func (o *partOpts) openWrite() (disk.Device, *disk.Info, error) {
	return openForWrite(o.dev, o.forceSys, false)
}

// show zeigt die Partitionstabelle.
func (o *partOpts) show() error {
	d, t, err := o.openTable()
	if err != nil {
		return err
	}
	defer d.Close()
	if o.asJSON {
		printJSON(t)
		return nil
	}
	ui.Println("  " + describe(disk.InfoFor(o.dev)))
	printTable(t)
	return nil
}

// createTable legt eine neue, leere Tabelle an.
func (o *partOpts) createTable() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	kind := strings.ToLower(o.pos[2])
	if kind != "gpt" && kind != "mbr" {
		return fmt.Errorf("Tabellentyp gpt oder mbr")
	}
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	if !ui.ConfirmDestructive("JA", "Neue leere %s-Tabelle auf %s", strings.ToUpper(kind), describe(inf)) {
		return fmt.Errorf("abgebrochen")
	}
	t := part.NewTable(d, kind)
	if kind == "mbr" && d.Size()/int64(d.SectorSize()) > 0xFFFFFFFF {
		ui.Warn("Laufwerk > 2 TiB: MBR kann nicht alles adressieren – GPT empfohlen")
	}
	if err := part.Write(d, t); err != nil {
		return err
	}
	ui.OK("%s-Partitionstabelle geschrieben", strings.ToUpper(kind))
	return nil
}

// add legt eine Partition an und formatiert sie auf Wunsch.
func (o *partOpts) add() error {
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	if t.Kind == "none" || t.Kind == "superfloppy" {
		t = part.NewTable(d, "gpt")
		ui.Info("Keine Partitionstabelle – lege GPT an")
	}
	var size, start int64
	if o.size != "" {
		if size, err = ui.ParseSize(o.size); err != nil {
			return err
		}
	}
	if o.start != "" {
		if start, err = ui.ParseSize(o.start); err != nil {
			return err
		}
	}
	ty := o.typ
	if ty == "" && o.mkfs != "" {
		g, m := part.TypeForFS(fsDisplay(o.mkfs))
		if t.Kind == "gpt" {
			ty = g
		} else {
			ty = fmt.Sprintf("0x%02x", m)
		}
	}
	p, err := t.Add(start, size, ty, o.name)
	if err != nil {
		return err
	}
	ss := int64(t.SectorSize)
	ui.Printf("  Neue Partition %d: LBA %d–%d (%s), %s\n", p.Index, p.StartLBA, p.EndLBA, ui.SI(int64(p.Sectors())*ss), p.TypeName)
	if !ui.Confirm(ui.Tf("Partitionstabelle von %s schreiben?", inf.Path)) {
		return fmt.Errorf("abgebrochen")
	}
	pc := *p
	if o.mkfs != "" { // sonst hängt Windows ein altes Dateisystem an dieser Stelle sofort ein und sperrt das Formatieren
		n := int64(part.Align)
		if s := int64(pc.Sectors()) * ss; s < n {
			n = s
		}
		if err := disk.WriteSectors(d, int64(pc.StartLBA)*ss, make([]byte, n)); err != nil {
			return err
		}
	}
	if err := part.Write(d, t); err != nil {
		return err
	}
	ui.OK("Partition %d angelegt", pc.Index)
	if o.mkfs != "" {
		return formatPartition(d, inf, t, &pc, o.mkfs, o.label)
	}
	return nil
}

// delete entfernt eine Partition aus der Tabelle.
func (o *partOpts) delete() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	n, _ := strconv.Atoi(o.pos[2])
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	if err := t.Delete(n); err != nil {
		return err
	}
	if !ui.ConfirmRisky("JA", "Partition %d auf %s entfernen (Daten bleiben bis zum Überschreiben erhalten)", n, inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	if err := part.Write(d, t); err != nil {
		return err
	}
	ui.OK("Partition %d entfernt. Rückgängig: 'fpt part scan %s --write %s'", n, inf.Path, t.Kind)
	return nil
}

// format formatiert eine Partition.
func (o *partOpts) format() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	n, _ := strconv.Atoi(o.pos[2])
	if o.fsType == "" {
		return fmt.Errorf("--fs fehlt")
	}
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	for i := range t.Partitions {
		if t.Partitions[i].Index == n {
			if !ui.ConfirmDestructive("JA", "Partition %d auf %s mit %s formatieren", n, inf.Path, o.fsType) {
				return fmt.Errorf("abgebrochen")
			}
			return formatPartition(d, inf, t, &t.Partitions[i], o.fsType, o.label)
		}
	}
	return fmt.Errorf("Partition %d nicht gefunden", n)
}

// scan sucht verlorene Partitionen und schreibt auf Wunsch eine neue Tabelle.
func (o *partOpts) scan() error {
	d, err := openRead(o.dev, false)
	if err != nil {
		return err
	}
	if old, err := part.Read(d); err == nil && len(old.Partitions) > 0 {
		ui.Info("Aktuelle Tabelle (%s), Partitionen: %d – Suche läuft trotzdem über das ganze Laufwerk", old.Kind, len(old.Partitions))
	}
	p := ui.NewProgress("Suche", d.Size())
	cands, err := part.Scan(d, part.ScanOptions{Deep: o.deep, Progress: p, Stop: &Stop})
	d.Close()
	if err != nil {
		return err
	}
	if o.asJSON {
		printJSON(cands)
		return nil
	}
	ui.Header("Gefundene Dateisysteme")
	var rows [][]string
	for _, c := range cands {
		src := c.Source
		rows = append(rows, []string{fmt.Sprint(c.Start / 512), candSize(c), c.FS.String(), src, fmt.Sprint(c.Score)})
	}
	ui.Table(os.Stdout, []string{"Start (LBA512)", "Größe", "Dateisystem", "gefunden über", "Punkte"}, rows)
	if stopped() { // aus einem halben Ergebnis nie eine Tabelle schreiben
		return fmt.Errorf("Suche angehalten – das Ergebnis ist unvollständig, es wurde nichts geschrieben")
	}
	chosen := part.SelectNonOverlapping(cands)
	if len(chosen) == 0 {
		if o.writeKind != "" {
			return fmt.Errorf("nichts zum Schreiben gefunden")
		}
		ui.Info("Keine Partitionen gefunden.")
		return nil
	}
	ui.Header("Vorschlag für neue Partitionstabelle")
	for i, c := range chosen {
		ui.Printf("  %d: Start %s, %s, %s\n", i+1, ui.SI(c.Start), candSize(c), c.FS.String())
	}
	if chosen[0].Start == 0 {
		const msg = "Das Dateisystem beginnt ganz am Anfang des Laufwerks und braucht keine Partitionstabelle. Eine neue würde es beschädigen."
		if o.writeKind != "" {
			return fmt.Errorf(msg)
		}
		ui.Info(msg)
		return nil
	}
	if o.writeKind == "" {
		ui.Info("Zum Schreiben: fpt part scan %s --write gpt|mbr (vorher 'fpt part backup' empfohlen)", o.dev)
		return nil
	}
	wd, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer wd.Close()
	bk, err := saveTableBefore(wd)
	if err != nil {
		return err
	}
	nt, err := part.BuildFromCandidates(wd, strings.ToLower(o.writeKind), chosen)
	if err != nil {
		return err
	}
	if !ui.ConfirmRisky("JA", "Neue Partitionstabelle auf %s schreiben", describe(inf)) {
		return fmt.Errorf("abgebrochen")
	}
	if err := part.Write(wd, nt); err != nil {
		return err
	}
	ui.OK("Partitionstabelle rekonstruiert (Partitionen: %d). Rückgängig: fpt part restore %s %s --force", len(chosen), o.dev, bk)
	return nil
}

// saveTableBefore sichert die bisherige Tabelle, bevor sie ersetzt wird. Ohne Sicherung geht es nicht weiter,
// und eine frühere wird nie überschrieben: Sie ist der einzige Weg zurück.
func saveTableBefore(d disk.Device) (string, error) {
	base := "fpt-tabelle-vorher-" + time.Now().Format("20060102-150405")
	name := base + ".json"
	for i := 2; ; i++ {
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("%s-%d.json", base, i)
	}
	if _, err := part.SaveBackup(d, name); err != nil {
		return "", fmt.Errorf("Sicherung der bisherigen Tabelle: %v", err)
	}
	ui.Info("Bisherige Tabellensektoren gesichert: %s", name)
	return name, nil
}

func candSize(c part.Candidate) string {
	if c.Estimated {
		return "≤ " + ui.SI(c.Size)
	}
	return ui.SI(c.Size)
}

// convert wandelt MBR und GPT ineinander um, ohne die Daten zu ändern.
func (o *partOpts) convert() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	to := strings.ToLower(o.pos[2])
	var d disk.Device
	var inf *disk.Info
	var err error
	if o.dryRun {
		if d, err = openRead(o.dev, false); err != nil {
			return err
		}
	} else if d, inf, err = o.openWrite(); err != nil {
		return err
	}
	defer d.Close()
	nt, notes, err := part.Convert(d, to)
	if err != nil {
		return err
	}
	ui.Header(fmt.Sprintf("Umwandlung in %s", strings.ToUpper(to)))
	for _, p := range nt.Partitions {
		typ := part.MBRTypeName(p.Type)
		if to == "gpt" {
			typ = part.GPTTypeName(p.TypeGUID)
		}
		ui.Printf("  %d: LBA %d–%d  %10s  %s\n", p.Index, p.StartLBA, p.EndLBA, ui.SI(int64(p.Sectors())*int64(nt.SectorSize)), typ)
	}
	for _, n := range notes {
		ui.Warn("%s", n)
	}
	if o.dryRun {
		ui.OK("Umwandlung möglich – Daten bleiben unverändert (ohne --dry-run ausführen)")
		return nil
	}
	bk, err := saveTableBefore(d)
	if err != nil {
		return err
	}
	if !ui.ConfirmRisky("JA", "Partitionstabelle von %s in %s umwandeln (Partitionen und Daten bleiben erhalten)", describe(inf), strings.ToUpper(to)) {
		return fmt.Errorf("abgebrochen")
	}
	if err := part.Write(d, nt); err != nil {
		return err
	}
	if to == "mbr" {
		_ = part.ClearBackupGPT(d)
	}
	if err := d.Sync(); err != nil {
		return fmt.Errorf("Umwandlung nicht sicher geschrieben (Sync: %v) – Rückgängig: fpt part restore %s %s --force", err, o.dev, bk)
	}
	ui.OK("In %s umgewandelt (Partitionen: %d). Rückgängig: fpt part restore %s %s --force", strings.ToUpper(to), len(nt.Partitions), o.dev, bk)
	return nil
}

// fix repariert eine beschädigte GPT.
func (o *partOpts) fix() error {
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	printTable(t)
	if t.Kind == "gpt" && t.PrimaryOK && t.BackupOK && (t.BackupLBA == 0 || t.BackupLBA == t.DiskSectors-1) {
		ui.OK("GPT ist intakt – nichts zu tun")
		return nil
	}
	if !ui.Confirm(ui.Tf("GPT auf %s reparieren?", inf.Path)) {
		return fmt.Errorf("abgebrochen")
	}
	nt, actions, err := part.Fix(d)
	for _, a := range actions {
		ui.Info("%s", a)
	}
	if err != nil {
		return err
	}
	printTable(nt)
	ui.OK("GPT repariert")
	return nil
}

// bootfix repariert den Bootsektor einer Partition.
func (o *partOpts) bootfix() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	n, _ := strconv.Atoi(o.pos[2])
	d, _, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return err
	}
	for _, p := range t.Partitions {
		if p.Index == n {
			ss := int64(t.SectorSize)
			msg, err := part.RepairBoot(d, int64(p.StartLBA)*ss, int64(p.Sectors())*ss, false)
			if err != nil {
				return err
			}
			if strings.Contains(msg, "intakt") {
				ui.OK("%s", msg)
				return nil
			}
			ui.Info("Möglich: %s", msg)
			if !ui.Confirm("Reparatur durchführen?") {
				return fmt.Errorf("abgebrochen")
			}
			msg, err = part.RepairBoot(d, int64(p.StartLBA)*ss, int64(p.Sectors())*ss, true)
			if err != nil {
				return err
			}
			ui.OK("%s", msg)
			return nil
		}
	}
	return fmt.Errorf("Partition %d nicht gefunden", n)
}

// backup sichert die Tabellensektoren in eine Datei.
func (o *partOpts) backup() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	d, err := openRead(o.dev, false)
	if err != nil {
		return err
	}
	defer d.Close()
	bk, err := part.SaveBackup(d, o.pos[2])
	if err != nil {
		return err
	}
	ui.OK("Tabelle (%s, Bereiche: %d) gesichert: %s", bk.Kind, len(bk.Chunks), o.pos[2])
	return nil
}

// restore spielt gesicherte Tabellensektoren zurück.
func (o *partOpts) restore() error {
	if err := need(o.pos, 3, o.c); err != nil {
		return err
	}
	d, inf, err := o.openWrite()
	if err != nil {
		return err
	}
	defer d.Close()
	if !ui.ConfirmRisky("JA", "Partitionstabelle von %s aus %s wiederherstellen", inf.Path, o.pos[2]) {
		return fmt.Errorf("abgebrochen")
	}
	bk, err := part.RestoreBackup(d, o.pos[2], o.force)
	if err != nil {
		return err
	}
	ui.OK("Tabelle vom %s wiederhergestellt", bk.Created.Format("02.01.2006 15:04"))
	return nil
}

func fsDisplay(s string) string {
	switch strings.ToLower(s) {
	case "ntfs":
		return "NTFS"
	case "fat32", "vfat":
		return "FAT32"
	case "exfat":
		return "exFAT"
	case "swap":
		return "Linux-Swap"
	case "hfs+", "hfs":
		return "HFS+"
	case "apfs":
		return "APFS"
	}
	return "ext4"
}

// partitionNode liefert den Gerätepfad einer Partition.
func partitionNode(diskPath string, n int) string {
	switch runtime.GOOS {
	case "darwin":
		return fmt.Sprintf("%ss%d", diskPath, n)
	case "linux":
		last := diskPath[len(diskPath)-1]
		if last >= '0' && last <= '9' {
			return fmt.Sprintf("%sp%d", diskPath, n)
		}
		return fmt.Sprintf("%s%d", diskPath, n)
	}
	return ""
}

// labelMax ist die größte Zeichenzahl, die ein Dateisystem für den Namen zulässt. Ein zu langer Name
// lässt sonst den Systemformatierer abbrechen (mkfs.exfat: „input string is too long“, Issue #18).
var labelMax = map[string]int{"fat32": 11, "vfat": 11, "exfat": 11, "xfs": 12, "ext2": 16, "ext3": 16, "ext4": 16, "ntfs": 32, "f2fs": 512, "btrfs": 255}

// capLabel kürzt den Datenträgernamen auf das für das Dateisystem erlaubte Maß und weist darauf hin.
func capLabel(fsName, label string) string {
	max, ok := labelMax[fsName]
	if !ok || label == "" {
		return label
	}
	r := []rune(label)
	if len(r) <= max {
		return label
	}
	short := strings.TrimSpace(string(r[:max]))
	ui.Warn("Name für %s gekürzt, höchste Zeichenzahl %d: %q → %q", strings.ToUpper(fsName), max, label, short)
	return short
}

func formatPartition(d disk.Device, inf *disk.Info, t *part.Table, p *part.Partition, fsName, label string) error {
	ss := int64(t.SectorSize)
	off := int64(p.StartLBA) * ss
	size := int64(p.Sectors()) * ss
	fsName = strings.ToLower(fsName)
	label = capLabel(fsName, label)
	if fsName == "fat32" || fsName == "vfat" {
		ui.Info("Formatiere FAT32 (fpt-eigener Formatierer) ...")
		if err := fsx.FormatFAT32(d, off, size, int(ss), label, uint32(p.StartLBA)); err != nil {
			return err
		}
		if err := d.Sync(); err != nil {
			return fmt.Errorf("FAT32 nicht sicher geschrieben (Sync: %v)", err)
		}
		_ = disk.RereadPartitions(d)
		ui.OK("FAT32 angelegt")
		return nil
	}
	if d.IsFile() {
		return fmt.Errorf("%s in Image-Dateien: nur FAT32 wird direkt unterstützt", fsName)
	}
	// Signaturen alter Dateisysteme entfernen
	z := disk.AlignedBuf(1 << 20)
	_, _ = d.WriteAt(z, off)
	_ = d.Sync()
	d.Close()
	time.Sleep(2 * time.Second)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		node := partitionNode(inf.Path, p.Index)
		m := map[string][]string{
			"ext4": {"mkfs.ext4", "-F"}, "ext3": {"mkfs.ext3", "-F"}, "ext2": {"mkfs.ext2", "-F"}, "ntfs": {"mkfs.ntfs", "-Q", "-F"},
			"exfat": {"mkfs.exfat"}, "xfs": {"mkfs.xfs", "-f"}, "btrfs": {"mkfs.btrfs", "-f"}, "swap": {"mkswap"}, "f2fs": {"mkfs.f2fs", "-f"},
		}
		a, ok := m[fsName]
		if !ok {
			return fmt.Errorf("Dateisystem %q unter Linux nicht unterstützt", fsName)
		}
		if label != "" {
			switch fsName {
			case "ntfs", "xfs", "btrfs", "swap", "f2fs":
				a = append(a, "-L", label)
			case "exfat":
				a = append(a, "-n", label)
			default:
				a = append(a, "-L", label)
			}
		}
		cmd = exec.Command(a[0], append(a[1:], node)...)
	case "darwin":
		m := map[string]string{"exfat": "ExFAT", "hfs+": "JHFS+", "hfs": "JHFS+", "apfs": "APFS", "fat32": "MS-DOS FAT32"}
		f, ok := m[fsName]
		if !ok {
			return fmt.Errorf("Dateisystem %q unter macOS nicht unterstützt", fsName)
		}
		if label == "" {
			label = "UNBENANNT"
		}
		cmd = exec.Command("diskutil", "eraseVolume", f, label, partitionNode(inf.Path, p.Index))
	case "windows":
		num := strings.TrimPrefix(strings.ToLower(inf.Name), "physicaldrive")
		script := fmt.Sprintf("select disk %s\nrescan\nselect partition %d\nformat fs=%s quick", num, p.Index, fsName)
		if label != "" {
			script += fmt.Sprintf(" label=\"%s\"", label)
		}
		script += "\nassign\n"
		tmp, err := writeTemp("", "fpt-diskpart-*.txt", []byte(script))
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		cmd = exec.Command("diskpart", "/s", tmp)
	default:
		return fmt.Errorf("Formatieren auf %s nicht unterstützt", runtime.GOOS)
	}
	if err := stillSame(inf); err != nil {
		return err
	}
	ui.Info("Formatiere mit dem Systemformatierer: %s", strings.Join(cmd.Args, " "))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Formatieren fehlgeschlagen: %v", err)
	}
	ui.OK("%s angelegt", fsName)
	return nil
}
