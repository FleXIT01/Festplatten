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
	rd := func() (disk.Device, *part.Table, error) {
		d, err := openRead(dev, false)
		if err != nil {
			return nil, nil, err
		}
		t, err := part.Read(d)
		return d, t, err
	}
	wr := func() (disk.Device, *disk.Info, error) { return openForWrite(dev, *forceSys, false) }
	switch sub {
	case "show", "anzeigen":
		d, t, err := rd()
		if err != nil {
			return err
		}
		defer d.Close()
		if *asJSON {
			printJSON(t)
			return nil
		}
		ui.Println("  " + describe(disk.InfoFor(dev)))
		printTable(t)
	case "create-table", "mklabel":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		kind := strings.ToLower(pos[2])
		if kind != "gpt" && kind != "mbr" {
			return fmt.Errorf("Tabellentyp gpt oder mbr")
		}
		d, inf, err := wr()
		if err != nil {
			return err
		}
		defer d.Close()
		if !ui.ConfirmDestructive("Neue leere "+strings.ToUpper(kind)+"-Tabelle auf "+describe(inf), "JA") {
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
	case "add", "neu":
		d, inf, err := wr()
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
		if *sizeS != "" {
			if size, err = ui.ParseSize(*sizeS); err != nil {
				return err
			}
		}
		if *startS != "" {
			if start, err = ui.ParseSize(*startS); err != nil {
				return err
			}
		}
		ty := *typ
		if ty == "" && *format != "" {
			g, m := part.TypeForFS(fsDisplay(*format))
			if t.Kind == "gpt" {
				ty = g
			} else {
				ty = fmt.Sprintf("0x%02x", m)
			}
		}
		p, err := t.Add(start, size, ty, *name)
		if err != nil {
			return err
		}
		ss := int64(t.SectorSize)
		ui.Printf("  Neue Partition %d: LBA %d–%d (%s), %s\n", p.Index, p.StartLBA, p.EndLBA, ui.SI(int64(p.Sectors())*ss), p.TypeName)
		if !ui.Confirm("Partitionstabelle von " + inf.Path + " schreiben?") {
			return fmt.Errorf("abgebrochen")
		}
		pc := *p
		if err := part.Write(d, t); err != nil {
			return err
		}
		ui.OK("Partition %d angelegt", pc.Index)
		if *format != "" {
			return formatPartition(d, inf, t, &pc, *format, *label)
		}
	case "delete", "del", "loeschen":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		n, _ := strconv.Atoi(pos[2])
		d, inf, err := wr()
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
		if !ui.ConfirmDestructive(fmt.Sprintf("Partition %d auf %s entfernen (Daten bleiben bis zum Überschreiben erhalten)", n, inf.Path), "JA") {
			return fmt.Errorf("abgebrochen")
		}
		if err := part.Write(d, t); err != nil {
			return err
		}
		ui.OK("Partition %d entfernt. Rückgängig: 'fpt part scan %s --write %s'", n, inf.Path, t.Kind)
	case "shrink", "verkleinern", "grow", "vergroessern", "resize", "groesse", "move", "verschieben", "umbau", "layout",
		"ausdehnen", "extend", "c-vergroessern", "platz", "make-space":
		return cmdPartUmbau(c, sub, pos, umbauOpts{journal: *journal, probe: *probe, probeDir: *probeDir, resume: *resume,
			noVerify: *noVerify, dryRun: *dryRun, noJournal: *noJournal, asJSON: *asJSON, forceSys: *forceSys})
	case "format":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		n, _ := strconv.Atoi(pos[2])
		if *fsType == "" {
			return fmt.Errorf("--fs fehlt")
		}
		d, inf, err := wr()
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
				if !ui.ConfirmDestructive(fmt.Sprintf("Partition %d auf %s mit %s formatieren", n, inf.Path, *fsType), "JA") {
					return fmt.Errorf("abgebrochen")
				}
				return formatPartition(d, inf, t, &t.Partitions[i], *fsType, *label)
			}
		}
		return fmt.Errorf("Partition %d nicht gefunden", n)
	case "scan", "suchen":
		d, err := openRead(dev, false)
		if err != nil {
			return err
		}
		if old, err := part.Read(d); err == nil && len(old.Partitions) > 0 {
			ui.Info("Aktuelle Tabelle (%s) mit %d Partitionen – Suche läuft trotzdem über das ganze Laufwerk", old.Kind, len(old.Partitions))
		}
		p := ui.NewProgress("Suche", d.Size())
		cands, err := part.Scan(d, part.ScanOptions{Deep: *deep, Progress: p, Stop: &Stop})
		d.Close()
		if err != nil {
			return err
		}
		if *asJSON {
			printJSON(cands)
			return nil
		}
		ui.Header("Gefundene Dateisysteme")
		var rows [][]string
		for _, c := range cands {
			src := c.Source
			rows = append(rows, []string{fmt.Sprint(c.Start / 512), ui.SI(c.Size), c.FS.String(), src, fmt.Sprint(c.Score)})
		}
		ui.Table(os.Stdout, []string{"Start (LBA512)", "Größe", "Dateisystem", "gefunden über", "Punkte"}, rows)
		chosen := part.SelectNonOverlapping(cands)
		ui.Header("Vorschlag für neue Partitionstabelle")
		for i, c := range chosen {
			ui.Printf("  %d: Start %s, %s, %s\n", i+1, ui.SI(c.Start), ui.SI(c.Size), c.FS.String())
		}
		if *writeKind == "" {
			ui.Info("Zum Schreiben: fpt part scan %s --write gpt|mbr (vorher 'fpt part backup' empfohlen)", dev)
			return nil
		}
		if len(chosen) == 0 {
			return fmt.Errorf("nichts zum Schreiben gefunden")
		}
		wd, inf, err := wr()
		if err != nil {
			return err
		}
		defer wd.Close()
		bk := fmt.Sprintf("fpt-tabelle-vorher-%s.json", time.Now().Format("20060102-150405"))
		if _, err := part.SaveBackup(wd, bk); err == nil {
			ui.Info("Bisherige Tabellensektoren gesichert: %s", bk)
		}
		nt, err := part.BuildFromCandidates(wd, strings.ToLower(*writeKind), chosen)
		if err != nil {
			return err
		}
		if !ui.ConfirmDestructive("Neue Partitionstabelle auf "+describe(inf)+" schreiben", "JA") {
			return fmt.Errorf("abgebrochen")
		}
		if err := part.Write(wd, nt); err != nil {
			return err
		}
		ui.OK("Partitionstabelle rekonstruiert (%d Partitionen). Rückgängig: fpt part restore %s %s --force", len(chosen), dev, bk)
	case "convert", "umwandeln":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		to := strings.ToLower(pos[2])
		var d disk.Device
		var inf *disk.Info
		if *dryRun {
			if d, err = openRead(dev, false); err != nil {
				return err
			}
		} else if d, inf, err = wr(); err != nil {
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
		if *dryRun {
			ui.OK("Umwandlung möglich – Daten bleiben unverändert (ohne --dry-run ausführen)")
			return nil
		}
		bk := fmt.Sprintf("fpt-tabelle-vorher-%s.json", time.Now().Format("20060102-150405"))
		if _, err := part.SaveBackup(d, bk); err != nil {
			return fmt.Errorf("Sicherung der bisherigen Tabelle: %v", err)
		}
		ui.Info("Bisherige Tabellensektoren gesichert: %s", bk)
		if !ui.ConfirmDestructive(fmt.Sprintf("Partitionstabelle von %s in %s umwandeln (Partitionen und Daten bleiben erhalten)", describe(inf), strings.ToUpper(to)), "JA") {
			return fmt.Errorf("abgebrochen")
		}
		if err := part.Write(d, nt); err != nil {
			return err
		}
		if to == "mbr" {
			_ = part.ClearBackupGPT(d)
		}
		if err := d.Sync(); err != nil {
			return fmt.Errorf("Umwandlung nicht sicher geschrieben (Sync: %v) – Rückgängig: fpt part restore %s %s --force", err, dev, bk)
		}
		ui.OK("In %s umgewandelt (%d Partitionen). Rückgängig: fpt part restore %s %s --force", strings.ToUpper(to), len(nt.Partitions), dev, bk)
	case "fix", "reparieren":
		d, inf, err := wr()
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
		if !ui.Confirm("GPT auf " + inf.Path + " reparieren?") {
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
	case "bootfix":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		n, _ := strconv.Atoi(pos[2])
		d, _, err := wr()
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
	case "backup", "sichern":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		d, err := openRead(dev, false)
		if err != nil {
			return err
		}
		defer d.Close()
		bk, err := part.SaveBackup(d, pos[2])
		if err != nil {
			return err
		}
		ui.OK("Tabelle (%s, %d Bereiche) gesichert: %s", bk.Kind, len(bk.Chunks), pos[2])
	case "restore":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		d, inf, err := wr()
		if err != nil {
			return err
		}
		defer d.Close()
		if !ui.ConfirmDestructive("Partitionstabelle von "+inf.Path+" aus "+pos[2]+" wiederherstellen", "JA") {
			return fmt.Errorf("abgebrochen")
		}
		bk, err := part.RestoreBackup(d, pos[2], *force)
		if err != nil {
			return err
		}
		ui.OK("Tabelle vom %s wiederhergestellt", bk.Created.Format("02.01.2006 15:04"))
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q", sub)
	}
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

func formatPartition(d disk.Device, inf *disk.Info, t *part.Table, p *part.Partition, fsName, label string) error {
	ss := int64(t.SectorSize)
	off := int64(p.StartLBA) * ss
	size := int64(p.Sectors()) * ss
	fsName = strings.ToLower(fsName)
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
		tmp, err := os.CreateTemp("", "fpt-diskpart-*.txt")
		if err != nil {
			return err
		}
		tmp.WriteString(script)
		tmp.Close()
		defer os.Remove(tmp.Name())
		cmd = exec.Command("diskpart", "/s", tmp.Name())
	default:
		return fmt.Errorf("Formatieren auf %s nicht unterstützt", runtime.GOOS)
	}
	ui.Info("Formatiere mit dem Systemformatierer: %s", strings.Join(cmd.Args, " "))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Formatieren fehlgeschlagen: %v", err)
	}
	ui.OK("%s angelegt", fsName)
	return nil
}
