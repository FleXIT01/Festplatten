package app

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/fall"
	"github.com/flexit01/festplatten/internal/hashset"
	"github.com/flexit01/festplatten/internal/power"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/imaging"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vdisk"
)

func init() {
	register(&command{name: "rescue", aliases: []string{"retten", "ddrescue"}, group: "Datenrettung",
		short: "Defekte Laufwerke sichern: mehrphasig, Fehler umgehen, fortsetzbar (ddrescue-kompatibel)",
		usage: "rescue QUELLE ZIEL.img|ZIELGERÄT [--plan] [--map DATEI] [--resume-only] [--retries 3] [--block 64K] [--reverse] [--no-scrape] [--slow-ms 0] [--fill-bad] [--direct] [--fs-first] [--write-block]\n" +
			"       [--power-cycle auto|usb-port:HUB:PORT|scsi-reattach|cmd:BEFEHL] [--power-off-secs 5] [--hang-secs 30] [--max-cycles 20]\n" +
			"       --power-cycle: hängt oder verschwindet das Laufwerk, wird es aus-/eingeschaltet, wiedererkannt und die Rettung fortgesetzt", run: cmdRescue})
	register(&command{name: "carve", aliases: []string{"photorec"}, group: "Datenrettung",
		short: "Dateien anhand Signaturen finden (auch ohne Dateisystem, exakte Längen)",
		usage: "carve QUELLE AUSGABEORDNER [--types jpg,pdf,office,...] [--unaligned] [--no-skip] [--bifragment] [--no-fragments] [--list-types] [--dry-run] [--resume|--restart]\n" +
			"       Abgebrochen (angehalten, Stick abgezogen, Absturz)? Derselbe Befehl mit --resume macht dort weiter, wo er war.", run: cmdCarve})
	register(&command{name: "undelete", aliases: []string{"wiederherstellen"}, group: "Datenrettung",
		short: "Gelöschte Dateien MIT Namen retten (NTFS, FAT, exFAT, ext2/3/4, XFS, btrfs, ZFS, HFS+, APFS)",
		usage: "undelete QUELLE [--part N|--offset BYTES] [--out ORDNER] [--filter *.docx] [--all] [--only-good] [--deep] [--member b.img,c.img]\n" +
			"       APFS: --snapshots listet Volumes und Snapshots (lokale Time-Machine-Sicherungen, Stand vor macOS-Updates),\n" +
			"       --snapshot NAME zeigt und rettet, was seit dem Snapshot gelöscht oder geändert wurde; --apfs-volume N|NAME", run: cmdUndelete})
	register(&command{name: "clone", aliases: []string{"klonen"}, group: "Klonen & Images",
		short: "Laufwerk 1:1 klonen mit SHA-256-Verifikation",
		usage: "clone QUELLE ZIEL [--verify] [--skip-errors] [--size N] [--used-only] [--extend] [--force-system]", run: cmdClone})
	register(&command{name: "image", aliases: []string{"abbild"}, group: "Klonen & Images",
		short: "Images erstellen (parallel gzip), wiederherstellen, prüfen",
		usage: "image create QUELLE DATEI.img|.img.gz|.luks|.vhd|.E01 [--verify] [--skip-errors] [--fixed] [--used-only] [--write-block] [--encrypt] | image restore DATEI ZIEL [--verify] | image verify DATEI\n" +
			"       E01 (forensisch, EnCase-kompatibel, MD5+SHA-1 im Abbild): --case --evidence --examiner --description --notes --segment-size 1.4G\n       Quellen dürfen auch VHD, VHDX, VMDK, QCOW2, VDI, E01, Ex01 oder Apple-DMG sein (Konvertierung).\n       --encrypt bzw. Endung .luks: verschlüsseltes Image (LUKS2, mit cryptsetup und als crypt:DATEI lesbar).", run: cmdImage})
}

type rescueCLIOptions struct {
	planOnly   bool
	mapf       string
	acceptMap  bool
	resumeOnly bool
	retries    int
	bsS        string
	reverse    bool
	noScrape   bool
	noTrim     bool
	fsFirst    bool
	wblock     bool
	slow       int
	fillBad    bool
	direct     bool
	timeoutMs  int
	powerSpec  string
	powerOff   int
	hangSecs   int
	maxCycles  int
}

func rescueFlags(c *command) (*flag.FlagSet, *rescueCLIOptions) {
	fs := flags(c)
	options := &rescueCLIOptions{}
	fs.BoolVar(&options.planOnly, "plan", false, "Quelle, Zielkapazität und vorhandene Mapdatei prüfen, ohne zu schreiben")
	fs.StringVar(&options.mapf, "map", "", "Mapdatei (Standard: ZIEL.map) – ermöglicht Fortsetzen")
	fs.BoolVar(&options.acceptMap, "accept-map", false, "fremde Mapdatei ohne Zuordnung (GNU ddrescue, ältere fpt-Version) ausdrücklich übernehmen")
	fs.BoolVar(&options.resumeOnly, "resume-only", false, "vorhandenes Ziel und vorhandene Mapdatei zum Fortsetzen verlangen")
	fs.IntVar(&options.retries, "retries", 3, "Wiederholungen für defekte Sektoren")
	fs.StringVar(&options.bsS, "block", "64K", "Lesegröße in Phase 1")
	fs.BoolVar(&options.reverse, "reverse", false, "Phase 1 rückwärts lesen")
	fs.BoolVar(&options.noScrape, "no-scrape", false, "Scrape-Phase auslassen (schneller)")
	fs.BoolVar(&options.noTrim, "no-trim", false, "Trim-Phase auslassen")
	fs.BoolVar(&options.fsFirst, "fs-first", false, "zuerst Dateisystem-Metadaten, dann belegte Daten, freien Platz zuletzt (NTFS, ext, FAT, exFAT)")
	fs.BoolVar(&options.wblock, "write-block", false, "Quelle vorher per Software schreibschützen (forensisch)")
	fs.IntVar(&options.slow, "slow-ms", 0, "Blöcke langsamer als N ms zunächst überspringen (schont sterbende Platten)")
	fs.BoolVar(&options.fillBad, "fill-bad", false, "unlesbare Sektoren im Ziel mit 'FPT-BADSECTOR' markieren")
	fs.BoolVar(&options.direct, "direct", false, "direkter Laufwerksbefehl (ATA/NVMe/SCSI) mit kurzem Timeout statt Betriebssystem-Lesen – schont sterbende Platten")
	fs.IntVar(&options.timeoutMs, "timeout-ms", 3000, "Timeout je Lesebefehl im --direct-Modus")
	fs.StringVar(&options.powerSpec, "power-cycle", "", "hängendes Laufwerk aus- und einschalten: auto | usb-port:HUB:PORT | scsi-reattach | cmd:BEFEHL ({state} = off/on)")
	fs.IntVar(&options.powerOff, "power-off-secs", 5, "so lange bleibt das Laufwerk beim Stromzyklus aus")
	fs.IntVar(&options.hangSecs, "hang-secs", 30, "mit --power-cycle: Lesevorgang länger als N Sekunden gilt als Hänger")
	fs.IntVar(&options.maxCycles, "max-cycles", 20, "mit --power-cycle: höchstens N Wiederbelebungen")
	return fs, options
}

func cmdRescue(args []string) error {
	c := find("rescue")
	fs, config := rescueFlags(c)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	bs, err := ui.ParseSize(config.bsS)
	if err != nil {
		return err
	}
	dstPath := disk.ResolvePath(pos[1])
	targetDevice := disk.IsDeviceTarget(dstPath)
	if config.mapf == "" {
		config.mapf = rescueMapPath(dstPath, targetDevice)
	}
	if config.planOnly {
		plan, err := makeRescuePlan(pos[0], dstPath, config.mapf, config.acceptMap, config.resumeOnly)
		if err != nil {
			return err
		}
		ui.Header("Rettungsvorschau")
		ui.Info("Quelle: %s (%s)", plan.Source, ui.SI(plan.RequiredBytes))
		ui.Info("Ziel: %s", plan.Target)
		ui.Info("Benötigte Zielkapazität: %s", ui.SI(plan.RequiredBytes))
		ui.Info("Mapdatei: %s", plan.MapFile)
		if plan.Resume {
			ui.Info("Fortsetzung möglich: %s bereits gerettet", ui.SI(plan.RescuedBytes))
		} else {
			ui.Info("Neuer Rettungsvorgang")
		}
		return nil
	}
	if err := checkRescuePaths(pos[0], dstPath, config.mapf); err != nil {
		return err
	}
	adminHint()
	// Bei Images kann Direct-I/O eine größere Ausrichtung als die Größe einzelner Sektoren verlangen.
	src, err := disk.Open(pos[0], disk.OpenOptions{Direct: disk.IsDeviceTarget(pos[0])})
	if err != nil {
		return err
	}
	defer func() { src.Close() }()
	if config.direct {
		dd, err := ata.NewDirect(src, time.Duration(config.timeoutMs)*time.Millisecond)
		if err != nil {
			return fmt.Errorf("--direct: %v", err)
		}
		ui.Info("Direktmodus: %s-Lesebefehle, Timeout %d ms, ohne Wiederholungen des Betriebssystems", strings.ToUpper(dd.Mode()), config.timeoutMs)
		defer func() {
			ui.Info("Direktmodus: %d Fehler, %d Timeouts, %d Geräte-Resets", dd.Errors.Load(), dd.Timeouts.Load(), dd.Resets.Load())
		}()
		src = dd
	}
	var revive func() (disk.Device, error)
	if config.powerSpec != "" {
		cyc, err := power.New(config.powerSpec, pos[0], time.Duration(config.powerOff)*time.Second)
		if err != nil {
			return fmt.Errorf("--power-cycle: %v", err)
		}
		inf := disk.InfoFor(pos[0])
		size := src.Size()
		ui.Info("Wiederbelebung hängender Laufwerke: %s (Seriennummer %s)", cyc.Describe(), inf.Serial)
		revive = func() (disk.Device, error) {
			if err := cyc.Cycle(); err != nil {
				return nil, err
			}
			p, err := waitForDevice(pos[0], inf.Serial, size, 90*time.Second)
			if err != nil {
				return nil, err
			}
			d, err := disk.Open(p, disk.OpenOptions{Direct: true})
			if err != nil {
				return nil, err
			}
			if config.direct {
				if dd, err := ata.NewDirect(d, time.Duration(config.timeoutMs)*time.Millisecond); err == nil {
					return dd, nil
				}
			}
			caseLog("notiz", "Rettung: Laufwerk hing und wurde wiederbelebt ("+cyc.Describe()+")", map[string]string{"neuer_pfad": p})
			return d, nil
		}
	}
	_, statErr := os.Stat(dstPath)
	targetNew := !targetDevice && os.IsNotExist(statErr)
	var dst disk.Device
	if !targetDevice {
		dst, err = disk.Open(dstPath, disk.OpenOptions{Write: true, Create: !config.resumeOnly})
		if err != nil {
			return err
		}
	} else {
		d, inf, err := openForWrite(dstPath, false, false)
		if err != nil {
			return err
		}
		if !ui.ConfirmDestructive("Zielgerät "+describe(inf)+" wird überschrieben", "JA") {
			d.Close()
			return fmt.Errorf("abgebrochen")
		}
		dst = d
	}
	defer dst.Close()
	ui.Info("Quelle: %s (%s)  →  Ziel: %s", src.Path(), ui.SI(src.Size()), dstPath)
	ui.Info("Mapdatei: %s (Abbruch mit Strg+C, später mit gleichem Befehl fortsetzen)", config.mapf)
	if config.wblock {
		if err := writeBlock(pos[0], true); err != nil {
			return err
		}
	}
	var prio []rescue.PriorityArea
	if config.fsFirst {
		prio = fsPriority(src)
	}
	p := ui.NewProgress("Rettung", src.Size())
	options := rescue.Options{Priority: prio, MapFile: config.mapf,
		TargetNew: targetNew, AcceptMap: config.acceptMap, ResumeOnly: config.resumeOnly,
		Cmdline:   "fpt " + strings.Join(append([]string{"rescue"}, args...), " "),
		BlockSize: int(bs), Retries: config.retries, Reverse: config.reverse, NoScrape: config.noScrape, NoTrim: config.noTrim,
		SlowRead: time.Duration(config.slow) * time.Millisecond, FillBad: config.fillBad, Stop: &Stop, Progress: p,
		Recover: revive, HangTimeout: time.Duration(config.hangSecs) * time.Second, MaxCycles: config.maxCycles,
		Log: func(f string, a ...interface{}) { ui.Println(); ui.Info(f, a...) }}
	setRescueBinding(&options, pos[0], src, dstPath)
	st, err := rescue.Run(src, dst, options)
	if st != nil {
		if ui.JSONProgress && st.Saved != nil {
			emitRescueReport(pos[0], dstPath, config.mapf, *st.Saved, src.Size(), src.SectorSize())
		}
		ui.Header("Rettungsergebnis")
		pct := float64(st.Rescued) * 100 / float64(src.Size())
		ui.Printf("  Gerettet:      %s (%.4f %%)\n  Defekt:        %s\n  Offen:         %s\n  Fehlerbereiche: %d\n  Lesefehler:    %d\n  Dauer:         %s\n",
			ui.SI(st.Rescued), pct, ui.SI(st.Bad), ui.SI(st.Pending), st.ErrAreas, st.ReadErrs, ui.Duration(st.Elapsed))
		if st.Completed && st.Bad == 0 {
			ui.OK("Vollständig gerettet.")
		} else if st.Completed {
			ui.Warn("Abgeschlossen mit unlesbaren Bereichen. Weitere Versuche: gleicher Befehl mit --retries erhöhen.")
		}
		ui.Info("Nächste Schritte: 'fpt undelete %s' / 'fpt carve %s ORDNER' / 'fpt part scan %s'", dstPath, dstPath, dstPath)
		if st.ErrAreas > 0 {
			ui.Info("Vorgehen bei den Fehlerbereichen: fpt advise %s --map %s", pos[0], config.mapf)
		}
	}
	return err
}

func isDev(p string) bool {
	return strings.HasPrefix(p, "/dev/") || strings.HasPrefix(p, `\\.\`)
}

func cmdCarve(args []string) error {
	c := find("carve")
	fs := flags(c)
	types := fs.String("types", "", "Typen/Gruppen, z. B. jpg,png,pdf,office,video,audio,bilder")
	unaligned := fs.Bool("unaligned", false, "an jeder Byte-Position suchen (findet eingebettete Dateien, langsamer)")
	noSkip := fs.Bool("no-skip", false, "eingebettete Dateien (z. B. Vorschaubilder) zusätzlich extrahieren")
	list := fs.Bool("list-types", false, "unterstützte Typen anzeigen")
	dry := fs.Bool("dry-run", false, "nur zählen, nichts schreiben")
	minS := fs.String("min-size", "0", "Mindestgröße")
	sigFile := fs.String("signatures", "", "eigene Signaturen aus einer Datei laden (endung:name:hex[:offset[:maxMB[:endsignatur]]])")
	knownS := fs.String("known", "", "bekannte Dateien entfernen: Hashliste(n), z. B. NSRL (NSRLFile.txt), hashdeep, sha256sum – Komma-getrennt")
	bifrag := fs.Bool("bifragment", false, "zweiteilig (zerstückelt) gespeicherte JPEGs zusätzlich zusammensetzen – gründlicher, aber langsamer")
	noFrag := fs.Bool("no-fragments", false, "zerstückelte Videos (MP4/MOV), ZIP/Office-Dateien und JPEGs NICHT aus Bruchstücken zusammensetzen")
	resume := fs.Bool("resume", false, "abgebrochenen Lauf im selben Ausgabeordner fortsetzen (gleiche Quelle und Einstellungen)")
	restart := fs.Bool("restart", false, "abgebrochenen Lauf im Ausgabeordner verwerfen und neu beginnen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *list {
		for _, l := range carve.FormatList() {
			ui.Println("  " + l)
		}
		ui.Println("\n  Gruppen: bilder, video, audio, dokumente, office, raw, heic, mov")
		return nil
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	out := "fpt-carve"
	if len(pos) > 1 {
		out = pos[1]
	}
	minSize, err := ui.ParseSize(*minS)
	if err != nil {
		return err
	}
	src, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer src.Close()
	ssd := warnTrim(pos[0])
	fm := carve.FormatByExt(listFlag(*types))
	if *sigFile != "" {
		sf, err := os.Open(*sigFile)
		if err != nil {
			return err
		}
		custom, err := carve.ParseCustom(sf)
		sf.Close()
		if err != nil {
			return err
		}
		fm = append(fm, custom...)
		ui.Info("%d eigene Signatur(en) geladen", len(custom))
	}
	if len(fm) == 0 {
		return fmt.Errorf("keine passenden Typen für %q", *types)
	}
	ui.Warn("Ausgabeordner darf NICHT auf dem Quelllaufwerk liegen (sonst werden gesuchte Daten überschrieben).")
	ui.Info("Suche %d Dateitypen auf %s (%s) → %s", len(fm), src.Path(), ui.SI(src.Size()), out)
	align := int64(0)
	if *unaligned {
		align = 1
	}
	p := ui.NewProgress("Carving", src.Size())
	var known *hashset.Set
	if *knownS != "" {
		if known, err = hashset.Load(*knownS); err != nil {
			return err
		}
		ui.Info("Hashliste: %d bekannte Werte – bekannte Dateien werden entfernt", known.Len())
	}
	if !*dry {
		ui.Info("Der Stand wird laufend im Zielordner gesichert – nach einem Abbruch geht es mit --resume dort weiter.")
	}
	if *resume {
		if next, size, ok := carve.Unfinished(out); ok {
			ui.Info("Setze fort bei %s von %s", ui.SI(next), ui.SI(size))
		}
	}
	st, err := carve.Run(src, carve.Options{OutDir: out, Formats: fm, Align: align, NoSkip: *noSkip, MinSize: minSize, DryRun: *dry, Bifragment: *bifrag, Fragments: !*noFrag, Progress: p, Stop: &Stop, Resume: *resume, Restart: *restart})
	if st != nil && known != nil && !*dry {
		kept := st.Files[:0]
		removed := 0
		for _, f := range st.Files {
			if _, serr := os.Stat(f.Path); os.IsNotExist(serr) { // schon im früheren Teil entfernt
				st.PerType[f.Ext]--
				st.Bytes -= f.Size
				continue
			}
			if ok, _ := known.MatchFile(f.Path); ok {
				if os.Remove(f.Path) == nil {
					removed++
					st.PerType[f.Ext]--
					st.Bytes -= f.Size
					continue
				}
			}
			kept = append(kept, f)
		}
		st.Files = kept
		ui.Info("%d bekannte Dateien (Hashliste) entfernt", removed)
	}
	if st != nil {
		ui.Header("Gefundene Dateien")
		var keys []string
		for k := range st.PerType {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ui.Printf("  %-8s %d\n", k, st.PerType[k])
		}
		ui.Printf("  Gesamt: %d Dateien, %s, Dauer %s (verworfene Fehlalarme: %d)\n", len(st.Files), ui.SI(st.Bytes), ui.Duration(st.Elapsed), st.Rejected)
		printClasses(st.Files)
		if ssd {
			zeroShareHint(st.ZeroBytes, st.Scanned)
		}
		if st.ReportError != "" {
			ui.Warn("Bericht nicht vollständig geschrieben: %s – die Funde sind gesichert. Ursache beheben (z. B. Platz schaffen) und denselben Befehl mit --resume starten.", st.ReportError)
		} else if !*dry && (err == nil || st.Unfinished) {
			ui.OK("Bericht: %s", filepath.Join(out, "fpt-carve-bericht.csv"))
		}
		if st.Unfinished || errors.Is(err, carve.ErrDeviceGone) {
			ui.Warn("Nicht fertig – der Stand ist gesichert. Weitermachen: derselbe Befehl mit --resume (in der Oberfläche: „Fortsetzen“).")
			if err == nil {
				err = errors.New("Carving angehalten")
			}
		}
	}
	return err
}

// printClasses zeigt, wie viele Funde unverändert gelesen, belegt rekonstruiert oder nur
// Hypothese sind – damit niemand eine zusammengesetzte Datei für das Original hält.
func printClasses(fs []carve.Found) {
	n := map[string]int{}
	for _, f := range fs {
		n[f.Class]++
	}
	if len(fs) == 0 {
		return
	}
	ui.Printf("  Herkunft: %d Originaldaten · %d rekonstruiert (belegt) · %d Hypothese (unbelegt)\n",
		n[carve.ClassOriginal]+n[""], n[carve.ClassReconstructed], n[carve.ClassHypothesis])
	if n[carve.ClassHypothesis] > 0 {
		ui.Warn("Hypothesen sind plausibel zusammengesetzt, aber nicht bewiesen – Spalte „nachweis“ im Bericht nennt die unsicheren Stellen.")
	}
}

func cmdUndelete(args []string) error {
	c := find("undelete")
	fs := flags(c)
	partN := fs.Int("part", 0, "Partitionsnummer (0 = alle unterstützten)")
	sector := fs.Int("sector-size", 0, "logische Sektorgröße eines rohen Images (0 = automatisch)")
	offS := fs.String("offset", "", "Dateisystem-Offset in Bytes (statt --part)")
	out := fs.String("out", "", "Zielordner für wiederhergestellte Dateien (ohne: nur auflisten)")
	filter := fs.String("filter", "", "Dateinamenmuster, z. B. *.docx oder *urlaub*")
	all := fs.Bool("all", false, "auch nicht gelöschte Dateien (Kopie ganzer Laufwerke)")
	existing := fs.Bool("existing", false, "nur vorhandene Dateien, keine gelöschten")
	members := fs.String("member", "", "weitere Mitglieder mehrteiliger Dateisysteme (btrfs-RAID, ZFS-Spiegel/-Stripe), Komma-getrennt")
	good := fs.Bool("only-good", false, "nur Dateien mit guter Wiederherstellungschance")
	asJSON := fs.Bool("json", false, "Ergebnisliste als JSON (für Skripte und die GUI)")
	selFile := fs.String("select", "", "nur diese Dateien retten: Textdatei mit je einem Pfad (oder Pfad#ID) pro Zeile")
	limitS := fs.String("limit", "", "höchstens so viele Bytes je Datei wiederherstellen (Vorschau), z. B. 20M")
	deep := fs.Bool("deep", false, "Tiefensuche: ganzes Laufwerk nach verlorenen/formatierten Dateisystemen durchsuchen (langsam)")
	knownS := fs.String("known", "", "bekannte Dateien ausblenden: Hashliste(n), z. B. NSRL (NSRLFile.txt), hashdeep, sha256sum – Komma-getrennt")
	bodyOut := fs.String("bodyfile", "", "Zeitstempel aller Einträge als Bodyfile (The Sleuth Kit: mactime, Autopsy, Plaso) – mit --all vollständig")
	timeOut := fs.String("timeline", "", "Zeitachse als CSV (Excel/LibreOffice): jede Änderung, jeder Zugriff, jede Erstellung")
	htmlOut := fs.String("timeline-html", "", "Zeitachse als durchsuchbare HTML-Seite (im Browser öffnen)")
	apfsVol := fs.String("apfs-volume", "", "APFS: Volume nach Nummer oder Name (Standard: Datenvolume)")
	snapSpec := fs.String("snapshot", "", "APFS: Inhalt dieses Snapshots (Name oder Transaktion) – zeigt, was seitdem gelöscht oder geändert wurde")
	listSnaps := fs.Bool("snapshots", false, "APFS: Volumes und Snapshots (lokale Time-Machine-Sicherungen) auflisten")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *existing {
		*all = true
	}
	var known *hashset.Set
	if *knownS != "" {
		if known, err = hashset.Load(*knownS); err != nil {
			return err
		}
		ui.Info("Hashliste: %d bekannte Werte – bekannte Dateien werden ausgeblendet (liest jede Datei einmal)", known.Len())
	}
	knownHidden := 0
	var limitBytes int64
	if *limitS != "" {
		if limitBytes, err = ui.ParseSize(*limitS); err != nil {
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
	var sel map[string]bool
	if *selFile != "" {
		b, err := os.ReadFile(*selFile)
		if err != nil {
			return err
		}
		sel = map[string]bool{}
		for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				sel[l] = true
			}
		}
	}
	type jsonEntry struct {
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
	var jsonOut []jsonEntry
	if *asJSON {
		ui.Quiet = true
	}
	src, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer src.Close()
	if !*asJSON {
		warnTrim(pos[0])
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
	var total, recovered, failed int
	var tl []tlEntry        // für --bodyfile / --timeline
	var usn []usnEntry      // NTFS-Änderungsjournal für die Zeitachse
	var rescued [][2]string // bei aktiver Fallakte: gerettete Datei, Originalpfad
	var lastErr error
	opened, listed, apfsSeen := 0, 0, 0
	for _, tg := range targets {
		off := tg.key
		fsys, err := fsx.OpenAny(tg.r, tg.off)
		if err != nil {
			if tg.label != "" {
				ui.Warn("%s (Offset %d): %v", tg.label, off, err)
			} else {
				ui.Warn("Offset %d: %v", off, err)
			}
			lastErr = err
			continue
		}
		opened++
		progress := func(done, tot int64) {
			ui.EmitProgress("Metadaten lesen", done, tot)
			if !ui.Quiet && !ui.JSONProgress {
				ui.Printf("\r  Metadaten lesen: %d / %d", done, tot)
			}
		}
		var files []*fsx.FileEntry
		fromSnapshot := false
		if a, ok := fsys.(*fsx.APFS); ok && (*apfsVol != "" || *snapSpec != "" || *listSnaps) {
			apfsSeen++
			if *apfsVol != "" {
				if err := a.FindVolume(*apfsVol); err != nil {
					ui.Err("%v", err)
					lastErr = err
					continue
				}
			}
			if *listSnaps {
				listed++
				printAPFSSnapshots(a, off)
				continue
			}
			if *snapSpec != "" {
				var snap *fsx.APFSSnapshot
				files, snap, err = a.ListSnapshot(*snapSpec, !*all, progress)
				if snap != nil && !*asJSON {
					ui.Header(fmt.Sprintf("%s bei Offset %d", fsys.Kind(), off))
					ui.Info("Snapshot vom %s – gezeigt wird, was seitdem gelöscht oder geändert wurde (--all: alles)", snap.Created.Local().Format("02.01.2006 15:04"))
				}
				fromSnapshot = true
			}
		} else if *snapSpec != "" || *listSnaps {
			continue // Snapshots gibt es nur bei APFS
		}
		if !fromSnapshot {
			if !*asJSON {
				ui.Header(fmt.Sprintf("%s bei Offset %d", fsys.Kind(), off))
			}
			files, err = fsys.List(!*all, progress)
		}
		if !ui.Quiet {
			ui.Println()
		}
		if z, ok := fsys.(*fsx.ZFS); ok {
			for _, w := range z.Warnings {
				ui.Warn("%s", ui.TE(w))
			}
		}
		if err != nil {
			ui.Err("%v", err)
			lastErr = err
			continue
		}
		listed++
		if nt, ok := fsys.(*fsx.NTFS); ok && (*timeOut != "" || *htmlOut != "") {
			if recs, err := nt.USNJournal(0); err != nil {
				ui.Warn("Änderungsjournal: %v", err)
			} else if len(recs) > 0 {
				ui.Info("Änderungsjournal ($UsnJrnl): %d Einträge – kommen in die Zeitachse", len(recs))
				for _, r := range recs {
					usn = append(usn, usnEntry{r: r, off: off})
				}
			}
		}
		var rows [][]string
		for _, f := range files {
			if f.Dir || *existing && f.Deleted {
				continue
			}
			if *filter != "" {
				ok, _ := path.Match(strings.ToLower(*filter), strings.ToLower(f.Name))
				if !ok {
					continue
				}
			}
			if known != nil {
				hr, hw := io.Pipe()
				go func(f *fsx.FileEntry) { hw.CloseWithError(f.WriteContent(hw)) }(f)
				isKnown, _ := known.Match(hr)
				hr.Close()
				if isKnown {
					knownHidden++
					continue
				}
			}
			fsx.CheckContent(f) // gelöschte Datei: passt der Anfang noch zum Typ?
			if *good && !strings.HasPrefix(f.Chance, "gut") {
				continue
			}
			key := fmt.Sprintf("%s#%d#%d", f.Path, off, f.ID)
			if f.Deleted {
				key += "#d" + f.Modified.Format("20060102150405") + fmt.Sprint(f.Size)
			}
			if sel != nil && !sel[key] && !sel[f.Path] {
				continue
			}
			total++
			if *bodyOut != "" || *timeOut != "" || *htmlOut != "" {
				tl = append(tl, tlEntry{f: f, off: off, fs: fsys.Kind()})
			}
			if *asJSON {
				jsonOut = append(jsonOut, jsonEntry{Key: key, Path: f.Path, Size: f.Size, Modified: f.Modified, Deleted: f.Deleted, Chance: f.Chance, Note: f.Note, FS: fsys.Kind(), Offset: off})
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
			rows = append(rows, []string{trunc(f.Path, 70), ui.SI(f.Size), mt, ch})
			if *out != "" {
				// Pfad stammt aus dem (womöglich manipulierten) Dateisystem: nie aus *out hinaus
				dst, err := safeJoin(*out, f.Path)
				if err == nil {
					dst = uniquePath(dst)
					err = f.RecoverLimited(dst, limitBytes)
				}
				if err != nil {
					failed++
					ui.Err("%s: %v", f.Path, err)
				} else {
					recovered++
					if activeCase != "" {
						rescued = append(rescued, [2]string{dst, f.Path})
					}
				}
				ui.EmitProgress("Wiederherstellen", int64(recovered+failed), -1)
			}
		}
		if len(rows) > 2000 && *out == "" {
			rows = rows[:2000]
			ui.Info("(Anzeige auf 2000 Einträge begrenzt – mit --filter eingrenzen)")
		}
		if !*asJSON {
			ui.Table(os.Stdout, []string{"Pfad", "Größe", "Geändert", "Chance"}, rows)
		}
	}
	if err := writeTimeline(tl, usn, *bodyOut, *timeOut, *htmlOut); err != nil {
		return err
	}
	if *asJSON {
		if jsonOut == nil {
			jsonOut = []jsonEntry{}
		}
		b, _ := json.Marshal(jsonOut)
		os.Stdout.Write(append(b, '\n'))
		if listed == 0 && lastErr != nil {
			return lastErr
		}
		return nil
	}
	if (*snapSpec != "" || *listSnaps || *apfsVol != "") && apfsSeen == 0 && opened > 0 {
		return fmt.Errorf("kein APFS-Dateisystem gefunden – Volumes und Snapshots gibt es nur bei APFS")
	}
	if *listSnaps {
		if listed == 0 && lastErr != nil {
			return lastErr
		}
		return nil
	}
	ui.Printf("\n%d Dateien gefunden", total)
	if knownHidden > 0 {
		ui.Printf(" (%d bekannte Dateien laut Hashliste ausgeblendet)", knownHidden)
	}
	if *out != "" {
		ui.Printf(", %d wiederhergestellt nach %s, %d Fehler", recovered, *out, failed)
		if len(rescued) > 0 { // Fallakte: Hashliste aller geretteten Dateien
			var hl strings.Builder
			hl.WriteString("# SHA-256  gerettete Datei  (Originalpfad)\n")
			for _, r := range rescued {
				h, _, err := fall.FileHash(r[0])
				if err != nil {
					h = "FEHLER:" + err.Error()
				}
				rel, _ := filepath.Rel(*out, r[0])
				fmt.Fprintf(&hl, "%s  %s  (%s)\n", h, filepath.ToSlash(rel), r[1])
			}
			lp := filepath.Join(*out, "fpt-hashliste-"+time.Now().Format("20060102-150405")+".txt")
			if err := writeOutput(lp, []byte(hl.String()), 0o644); err == nil {
				caseFile(fmt.Sprintf("Hashliste der %d geretteten Dateien", len(rescued)), lp, map[string]string{"quelle": pos[0], "ziel": *out})
			}
		}
	} else {
		ui.Printf(" – zum Wiederherstellen --out ORDNER angeben (nicht auf dem Quelllaufwerk!)")
	}
	ui.Println()
	if listed == 0 && lastErr != nil {
		if opened > 0 {
			return fmt.Errorf("Dateisystem nicht lesbar")
		}
		if h := lvmHint(src, pos[0]); h != "" {
			return errors.New(h)
		}
		if h := spacesHint(src, pos[0]); h != "" {
			return errors.New(h)
		}
		return fmt.Errorf("kein unterstütztes Dateisystem gefunden")
	}
	return nil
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
		rows = append(rows, []string{fmt.Sprint(v.Index) + mark, v.Name, ui.T(v.Role), fmt.Sprint(v.Snapshots), enc})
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
		rows = append(rows, []string{s.Created.Local().Format("02.01.2006 15:04:05"), fmt.Sprint(s.XID), s.Name})
	}
	ui.Table(os.Stdout, []string{"Erstellt", "Transaktion", "Name"}, rows)
	ui.Info("Inhalt eines Snapshots: fpt undelete QUELLE --snapshot NAME [--out ORDNER]")
}

func cleanPath(p string) string {
	r := strings.NewReplacer(":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_", "\x00", "")
	return r.Replace(p)
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		q := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(q); err != nil {
			return q
		}
	}
}

func cmdClone(args []string) error {
	c := find("clone")
	fs := flags(c)
	verify := fs.Bool("verify", true, "Ziel nach dem Klonen per SHA-256 prüfen")
	skip := fs.Bool("skip-errors", false, "Lesefehler mit Nullen füllen (für defekte Quellen besser: fpt rescue)")
	sizeS := fs.String("size", "", "nur die ersten N Bytes klonen (z. B. auf kleineres Ziel)")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk als Ziel erlauben")
	usedOnlyF := fs.Bool("used-only", false, "nur belegte Bereiche der Dateisysteme kopieren (NTFS, ext, FAT, exFAT) – viel schneller; freier Platz im Ziel bleibt unverändert")
	extend := fs.Bool("extend", false, "größeres Ziel: danach GPT-Sicherung ans Ende und die größte Partition (C:) samt Dateisystem auf den neuen Platz ausdehnen")
	resume := fs.Bool("resume", true, "nach einem Abbruch beim nächsten gleichen Aufruf dort weitermachen, wo es aufgehört hat")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	var size int64
	if *sizeS != "" {
		if size, err = ui.ParseSize(*sizeS); err != nil {
			return err
		}
	}
	adminHint()
	src, err := disk.Open(pos[0], disk.OpenOptions{Direct: true})
	if err != nil {
		return err
	}
	defer src.Close()
	dstPath := disk.ResolvePath(pos[1])
	if same, _ := sameTarget(pos[0], dstPath); same || dstPath == src.Path() {
		return fmt.Errorf("Quelle und Ziel sind identisch") // auch über Aliase wie /dev/disk/by-id/… oder Verknüpfungen
	}
	var dst disk.Device
	var inf *disk.Info
	devTarget := isDev(dstPath) || simEnabled(dstPath)
	if devTarget {
		// ohne Write-Through (Windows): Gesichert wird mit Sync an den Fortsetzungspunkten und am Ende
		dst, inf, err = openForWriteOpt(dstPath, *forceSys, disk.OpenOptions{Direct: true, NoWriteThrough: true})
	} else {
		dst, err = disk.Open(dstPath, disk.OpenOptions{Write: true, Create: true})
		inf = disk.InfoFor(dstPath)
	}
	if err != nil {
		return err
	}
	dstOpen := true
	defer func() {
		if dstOpen {
			dst.Close()
		}
	}()
	srcInf := disk.InfoFor(pos[0])
	ui.Printf("  Quelle: %s\n  Ziel:   %s\n", describe(srcInf), describe(inf))
	// etwas kleineres Ziel (z. B. 500 GB statt 512 GB): passt alles Belegte darauf, wird bis zum Ende des Ziels geklont
	fixGPT := false
	if devTarget && size == 0 && dst.Size() < src.Size() {
		fit, gpt, err := fitSmallerTarget(src, dst.Size())
		if err != nil {
			return err
		}
		size, fixGPT = fit, gpt
		ui.Info("Das Ziel ist kleiner als die Quelle (%s statt %s), aber alle Partitionen passen darauf – geklont werden die ersten %s.",
			ui.SI(dst.Size()), ui.SI(src.Size()), ui.SI(size))
	}
	if devTarget && !ui.ConfirmDestructive("Ziel "+dstPath+" wird vollständig überschrieben", "KLONEN") {
		return fmt.Errorf("abgebrochen")
	}
	total := src.Size()
	if size > 0 {
		total = size
	}
	var unused [][2]int64
	if *usedOnlyF {
		unused = usedOnly(src)
	} else if u, ok := src.(interface{ UnusedRanges() [][2]int64 }); ok {
		unused = u.UnusedRanges() // Sicherungsstand: nicht gesicherte (freie) Bereiche nicht schreiben
	}
	o := imaging.Options{Verify: *verify, SkipErrors: *skip, Size: size, Stop: &Stop, Unused: unused, TableLast: devTarget,
		Log: func(m string) { ui.Info("%s", m) }}
	if srcInf != nil && srcInf.Rotational || inf != nil && inf.Rotational {
		o.Rotational = true // Festplatten: weniger gleichzeitige Aufträge, sonst springt der Kopf hin und her
	}
	if *resume {
		o.StateFile, o.StateKey, o.SrcID, o.DstID = cloneStateFor(pos[0], dstPath, srcInf, inf, src.Size())
	}
	o.Progress = ui.NewProgress("Klonen", total)
	res, err := imaging.Clone(src, dst, o)
	_ = disk.RereadPartitions(dst)
	if err != nil {
		if o.StateFile != "" && fileExists(o.StateFile) && !errors.Is(err, imaging.ErrStopped) {
			ui.Info("Der bisher kopierte Teil ist gesichert: Denselben Klonauftrag einfach noch einmal starten – es geht an dieser Stelle weiter.")
		}
		if errors.Is(err, imaging.ErrStopped) && o.StateFile != "" && fileExists(o.StateFile) {
			ui.Info("Abgebrochen. Derselbe Klonauftrag macht später an dieser Stelle weiter.")
		}
		return err
	}
	if fixGPT {
		// Sicherungskopie der GPT an das (kleinere) Ende des Ziels
		_, notes, ferr := part.Fix(dst)
		if ferr != nil {
			return fmt.Errorf("Partitionstabelle des Ziels: %v", ferr)
		}
		for _, n := range notes {
			ui.Info("%s", n)
		}
		_ = dst.Sync()
		_ = disk.RereadPartitions(dst)
	}
	ui.OK("Geklont: %s in %s (%.0f MB/s)", ui.SI(res.Bytes), ui.Duration(res.Elapsed), float64(res.Bytes)/res.Elapsed.Seconds()/1e6)
	if res.Skipped > 0 {
		ui.Info("%s freier Platz übersprungen (nicht gelesen, nicht geschrieben)", ui.SI(res.Skipped))
	}
	ui.Printf("  SHA-256: %s\n", res.SHA256)
	if res.Verified {
		ui.OK("Verifikation erfolgreich")
	}
	if res.ReadErrors > 0 {
		ui.Warn("%d unlesbare Sektoren wurden mit Nullen gefüllt", res.ReadErrors)
	}
	if dst.Size() > src.Size() {
		if !*extend {
			ui.Info("Ziel ist größer: 'fpt part ausdehnen %s' nimmt den neuen Platz dazu (bzw. gleich beim Klonen --extend).", dstPath)
			return nil
		}
		dst.Close()
		dstOpen = false
		return extendAfterClone(dstPath, *forceSys)
	}
	if *extend {
		ui.Info("Ziel ist nicht größer als die Quelle – nichts auszudehnen.")
	}
	return nil
}

// fitSmallerTarget prüft, ob alle Partitionen der Quelle auf ein kleineres Ziel passen, und liefert die
// zu klonende Länge (= Größe des Ziels) sowie ob danach die GPT-Sicherungskopie ans Ende muss.
func fitSmallerTarget(src disk.Device, dstSize int64) (int64, bool, error) {
	t, err := part.Read(src)
	if err != nil || t.Kind == "none" || len(t.Partitions) == 0 {
		return 0, false, fmt.Errorf("Ziel (%s) ist kleiner als die Quelle (%s), und die Quelle hat keine lesbare Partitionstabelle – mit --size begrenzen oder größeres Ziel wählen",
			ui.SI(dstSize), ui.SI(src.Size()))
	}
	ss := int64(t.SectorSize)
	var end int64
	for _, p := range t.Partitions {
		if e := (int64(p.EndLBA) + 1) * ss; e > end {
			end = e
		}
	}
	need := end
	if t.Kind == "gpt" {
		need += 33 * ss // Sicherungskopie der GPT am Ende
	}
	if need > dstSize {
		return 0, false, fmt.Errorf("Die letzte Partition der Quelle endet bei %s, das Ziel hat nur %s. Zuerst die letzte Partition der Quelle um mindestens %s verkleinern („Partition verkleinern“ bzw. fpt part verkleinern) und dann klonen.",
			ui.SI(end), ui.SI(dstSize), ui.SI(need-dstSize))
	}
	return dstSize / ss * ss, t.Kind == "gpt", nil
}

// cloneStateFor: Statusdatei und Schlüssel für das Fortsetzen – je Quelle/Ziel (Seriennummer + Pfad + Größe).
func cloneStateFor(srcPath, dstPath string, si, di *disk.Info, srcSize int64) (file string, key []byte, sid, did string) {
	id := func(p string, i *disk.Info) string {
		if i != nil && i.Serial != "" {
			return i.Serial + "|" + p
		}
		return p
	}
	sid, did = id(srcPath, si)+"|"+strconv.FormatInt(srcSize, 10), id(dstPath, di)
	dir := cert.KeyDir()
	if os.MkdirAll(dir, 0o700) != nil {
		return "", nil, "", ""
	}
	h := sha256.Sum256([]byte(sid + "\x00" + did))
	file = filepath.Join(dir, ".fpt-klon-"+hex.EncodeToString(h[:8])+".state")
	if k, err := cert.LoadOrCreateKey(); err == nil {
		kh := sha256.Sum256(append([]byte("fpt-clone-state-v1\x00"), k.Seed()...))
		key = kh[:]
	}
	return file, key, sid, did
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// extendAfterClone: nach dem Klonen auf ein größeres Laufwerk die GPT-Sicherung ans Ende legen und die
// größte Partition samt Dateisystem auf den neuen Platz vergrößern (Partitionen dahinter ans Ende).
// Ohne Journal: die Quelle ist ja unverändert – bricht es ab, wird einfach neu geklont.
func extendAfterClone(dstPath string, forceSys bool) error {
	d, _, err := openForWrite(dstPath, forceSys, false)
	if err != nil {
		return err
	}
	t, err := part.Read(d)
	if err == nil && t.Kind == "gpt" {
		if _, notes, ferr := part.Fix(d); ferr != nil {
			err = ferr
		} else {
			for _, n := range notes {
				ui.Info("%s", n)
			}
		}
	}
	d.Close()
	if err != nil {
		return fmt.Errorf("Partitionstabelle des Ziels: %v", err)
	}
	ui.Header("Neuen Platz dazunehmen")
	return cmdPartUmbau(find("part"), "ausdehnen", []string{"ausdehnen", dstPath},
		umbauOpts{probe: "auto", noJournal: true, forceSys: forceSys})
}

func cmdImage(args []string) error {
	c := find("image")
	fs := flags(c)
	verify := fs.Bool("verify", true, "nach dem Schreiben prüfen")
	skip := fs.Bool("skip-errors", false, "Lesefehler mit Nullen füllen")
	level := fs.Int("level", 6, "gzip-Kompression 1 (schnell) – 9 (klein)")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk als Ziel erlauben")
	fixed := fs.Bool("fixed", false, "VHD mit fester Größe statt dynamisch")
	usedOnlyI := fs.Bool("used-only", false, "nur belegte Bereiche sichern (NTFS, ext, FAT, exFAT); freier Platz wird als Nullen gespeichert")
	wblockI := fs.Bool("write-block", false, "Quelle vorher per Software schreibschützen (forensisch)")
	encrypt := fs.Bool("encrypt", false, "Image verschlüsseln (LUKS2, AES-256-XTS, Argon2id; Kennwort per Eingabe oder FPT_KEY)")
	// forensisches E01-Abbild: Fallangaben
	caseNo := fs.String("case", "", "E01: Aktenzeichen / Fallnummer")
	evidence := fs.String("evidence", "", "E01: Beweismittelnummer")
	examiner := fs.String("examiner", os.Getenv("FPT_OPERATOR"), "E01: Bearbeiter")
	descr := fs.String("description", "", "E01: Beschreibung")
	notes := fs.String("notes", "", "E01: Notizen")
	segSize := fs.String("segment-size", "1.4G", "E01: Größe je Segmentdatei (.E01, .E02 …)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	switch pos[0] {
	case "create", "erstellen":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		if err := checkImageTarget(pos[1], pos[2]); err != nil {
			return err
		}
		if *wblockI {
			if err := writeBlock(pos[1], true); err != nil {
				return err
			}
		}
		// Direktmodus (ohne Seitencache) nur für Laufwerke – bei Dateien beliebiger Größe
		// würde er am nicht sektorausgerichteten Ende scheitern
		srcSt, _ := os.Stat(pos[1])
		src, err := disk.Open(pos[1], disk.OpenOptions{Direct: srcSt == nil || !srcSt.Mode().IsRegular()})
		if err != nil {
			return err
		}
		defer src.Close()
		inf := disk.InfoFor(pos[1])
		if lower := strings.ToLower(pos[2]); strings.HasSuffix(lower, ".e01") {
			ss, err := ui.ParseSize(*segSize)
			if err != nil {
				return err
			}
			p := ui.NewProgress("E01-Abbild", src.Size())
			res, err := vdisk.CreateE01(src, pos[2], vdisk.E01Options{SegmentSize: ss, Level: *level, SkipErrors: *skip, Progress: p, Stop: &Stop,
				Meta: vdisk.E01Meta{Case: *caseNo, Evidence: *evidence, Description: *descr, Examiner: *examiner, Notes: *notes,
					Model: inf.Model, Serial: inf.Serial, Physical: !src.IsFile(), Removable: inf.Removable, Tool: fpt.AppName + " " + fpt.Version}})
			p.Finish()
			if err != nil {
				return err
			}
			ui.OK("E01-Abbild erstellt: %d Segment(e), %s in %s", len(res.Segments), ui.SI(res.Bytes), ui.Duration(res.Elapsed))
			caseLog("ergebnis", "E01-Abbild erstellt: "+pos[2], map[string]string{"quelle": pos[1], "modell": inf.Model, "seriennr": inf.Serial,
				"md5": res.MD5, "sha1": res.SHA1, "sha256": res.SHA256, "segmente": strings.Join(res.Segments, ", "),
				"lesefehler": fmt.Sprint(len(res.ReadErrors))})
			ui.Printf("  MD5:     %s\n  SHA-1:   %s\n  SHA-256: %s\n", res.MD5, res.SHA1, res.SHA256)
			if len(res.ReadErrors) > 0 {
				ui.Warn("%d unlesbare Bereiche (im Abbild vermerkt, mit Nullen gefüllt)", len(res.ReadErrors))
			}
			if *verify {
				return verifyE01(pos[2])
			}
			return nil
		}
		if lower := strings.ToLower(pos[2]); strings.HasSuffix(lower, ".vhd") {
			p := ui.NewProgress("VHD-Image", src.Size())
			h, err := vdisk.CreateVHD(src, pos[2], !*fixed, p)
			p.Finish()
			if err != nil {
				return err
			}
			ui.OK("VHD erstellt: %s (in Windows per Datenträgerverwaltung einbindbar, Hyper-V/VirtualBox-kompatibel)", pos[2])
			ui.Printf("  SHA-256 des Inhalts: %s\n", h)
			return nil
		}
		if *encrypt || strings.HasSuffix(strings.ToLower(pos[2]), ".luks") {
			if strings.HasSuffix(strings.ToLower(pos[2]), ".gz") {
				return fmt.Errorf("verschlüsselte Images werden nicht komprimiert – Endung .luks verwenden")
			}
			var unused [][2]int64
			if *usedOnlyI {
				unused = usedOnly(src)
			}
			return createEncryptedImage(src, pos[1], pos[2], inf, unused, *verify, *skip)
		}
		compress := strings.HasSuffix(strings.ToLower(pos[2]), ".gz")
		meta := &imaging.Meta{Tool: "fpt", Created: time.Now(), Source: src.Path(), Model: inf.Model, Serial: inf.Serial, SectorSize: src.SectorSize()}
		p := ui.NewProgress("Image", src.Size())
		var unused [][2]int64
		if *usedOnlyI {
			unused = usedOnly(src)
		}
		res, err := imaging.CreateImage(src, pos[2], imaging.Options{Compress: compress, Level: *level, Verify: *verify, SkipErrors: *skip, Progress: p, Stop: &Stop, Unused: unused}, meta)
		if err != nil {
			return err
		}
		st, _ := os.Stat(pos[2])
		var isz int64
		if st != nil {
			isz = st.Size()
		}
		ui.OK("Image erstellt: %s (%s → %s) in %s", pos[2], ui.SI(res.Bytes), ui.SI(isz), ui.Duration(res.Elapsed))
		ui.Printf("  SHA-256: %s\n  Metadaten: %s.json\n", res.SHA256, pos[2])
		caseLog("ergebnis", "Image erstellt: "+pos[2], map[string]string{"quelle": pos[1], "modell": inf.Model, "seriennr": inf.Serial,
			"sha256_inhalt": res.SHA256, "lesefehler": fmt.Sprint(res.ReadErrors)})
	case "restore", "zurueck", "zurück":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		dstPath := disk.ResolvePath(pos[2])
		if same, _ := sameTarget(pos[1], dstPath); same {
			return fmt.Errorf("Image und Ziel sind dieselbe Datei – das würde das Image zerstören")
		}
		var dst disk.Device
		if isDev(dstPath) {
			d, inf, err := openForWrite(dstPath, *forceSys, true)
			if err != nil {
				return err
			}
			if !ui.ConfirmDestructive(describe(inf)+" wird mit dem Image überschrieben", "JA") {
				d.Close()
				return fmt.Errorf("abgebrochen")
			}
			dst = d
		} else {
			d, err := disk.Open(dstPath, disk.OpenOptions{Write: true, Create: true})
			if err != nil {
				return err
			}
			dst = d
		}
		defer dst.Close()
		p := ui.NewProgress("Wiederherstellung", 0)
		var res *imaging.Result
		if enc, err := openEncryptedImage(pos[1]); err != nil {
			return err
		} else if enc != nil {
			defer enc.Close()
			p.Reset("Wiederherstellung", enc.Size())
			res, err = imaging.Clone(enc, dst, imaging.Options{Verify: *verify, Progress: p, Stop: &Stop})
			_ = disk.RereadPartitions(dst)
			if err != nil {
				return err
			}
			ui.OK("Wiederhergestellt: %s in %s, SHA-256 %s", ui.SI(res.Bytes), ui.Duration(res.Elapsed), res.SHA256)
			return nil
		}
		res, err := imaging.Restore(pos[1], dst, imaging.Options{Verify: *verify, Progress: p, Stop: &Stop})
		_ = disk.RereadPartitions(dst)
		if err != nil {
			return err
		}
		ui.OK("Wiederhergestellt: %s in %s, SHA-256 %s", ui.SI(res.Bytes), ui.Duration(res.Elapsed), res.SHA256)
	case "verify", "pruefen", "prüfen":
		if strings.HasSuffix(strings.ToLower(pos[1]), ".e01") {
			return verifyE01(pos[1])
		}
		m := imaging.ReadMeta(pos[1])
		p := ui.NewProgress("Prüfe Image", 0)
		if m != nil {
			p.Reset("Prüfe Image", m.Size)
		}
		var h string
		var n int64
		if enc, err := openEncryptedImage(pos[1]); err != nil {
			return err
		} else if enc != nil {
			n = enc.Size()
			if m != nil && m.Size > 0 && m.Size <= n {
				n = m.Size // Container ist auf ganze Sektoren aufgerundet
			}
			p.Reset("Prüfe Image", n)
			h, err = imaging.HashDevice(enc, n, 4<<20, p)
			enc.Close()
			p.Finish()
			if err != nil {
				return err
			}
		} else if h, n, err = imaging.HashImage(pos[1], p); err != nil {
			return err
		}
		ui.Printf("  Inhalt: %s, SHA-256 %s\n", ui.SI(n), h)
		if m == nil {
			ui.Info("keine Metadaten (.json) – keine Referenzprüfsumme")
			return nil
		}
		if strings.EqualFold(m.SHA256, h) && m.Size == n {
			ui.OK("Image unversehrt (entspricht Quelle %s, %s)", m.Source, m.Created.Format("02.01.2006"))
			return nil
		}
		return fmt.Errorf("Image BESCHÄDIGT: erwartet %s", m.SHA256)
	default:
		return fmt.Errorf("unbekannter Unterbefehl %q (create, restore, verify)", pos[0])
	}
	return nil
}

// verifyE01 liest das ganze Abbild und vergleicht mit den darin gespeicherten Hashwerten.
func verifyE01(path string) error {
	wantMD5, wantSHA1, errs, err := vdisk.E01StoredHashes(path)
	if err != nil {
		return err
	}
	d, _, err := vdisk.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	hm, hs := md5.New(), sha1.New()
	p := ui.NewProgress("Prüfe E01", d.Size())
	buf := make([]byte, 4<<20)
	for off := int64(0); off < d.Size(); {
		n := int64(len(buf))
		if d.Size()-off < n {
			n = d.Size() - off
		}
		if err := disk.ReadFull(d, buf[:n], off); err != nil {
			p.Finish()
			return fmt.Errorf("Abbild nicht lesbar bei %d: %v", off, err)
		}
		hm.Write(buf[:n])
		hs.Write(buf[:n])
		off += n
		p.Add(n)
	}
	p.Finish()
	gotMD5, gotSHA1 := hex.EncodeToString(hm.Sum(nil)), hex.EncodeToString(hs.Sum(nil))
	ui.Printf("  MD5   gespeichert %s, berechnet %s\n", wantMD5, gotMD5)
	if wantSHA1 != "" {
		ui.Printf("  SHA-1 gespeichert %s, berechnet %s\n", wantSHA1, gotSHA1)
	}
	if len(errs) > 0 {
		ui.Warn("bei der Sicherung vermerkte unlesbare Bereiche: %d", len(errs))
	}
	if gotMD5 != wantMD5 || (wantSHA1 != "" && gotSHA1 != wantSHA1) {
		return fmt.Errorf("E01-Abbild BESCHÄDIGT oder verändert – Hashwerte stimmen nicht")
	}
	ui.OK("E01-Abbild unversehrt – Hashwerte stimmen überein")
	return nil
}

type tlEntry struct {
	f   *fsx.FileEntry
	off int64
	fs  string
}

// usnEntry ist ein Eintrag des NTFS-Änderungsjournals für die Zeitachse.
type usnEntry struct {
	r   fsx.USNRecord
	off int64
}

func epoch(t time.Time) int64 {
	if t.IsZero() || t.Unix() < 0 {
		return 0
	}
	return t.Unix()
}

// writeTimeline schreibt Bodyfile (TSK 3.x) und/oder eine CSV-Zeitachse.
func writeTimeline(tl []tlEntry, usn []usnEntry, bodyfile, csvPath, htmlPath string) error {
	name := func(e tlEntry) string {
		n := strings.ReplaceAll(e.f.Path, "|", "?")
		if !strings.HasPrefix(n, "/") {
			n = "/" + n
		}
		if e.off > 0 {
			n = fmt.Sprintf("[@%d]%s", e.off, n)
		}
		if e.f.Deleted {
			n += " (deleted)"
		}
		return n
	}
	if bodyfile != "" {
		var b strings.Builder
		for _, e := range tl {
			mode := "r/r---------"
			if e.f.Dir {
				mode = "d/d---------"
			}
			// MD5|Name|Inode|Modus|UID|GID|Größe|atime|mtime|ctime|crtime
			fmt.Fprintf(&b, "0|%s|%d|%s|0|0|%d|%d|%d|%d|%d\n", name(e), e.f.ID, mode, e.f.Size,
				epoch(e.f.Accessed), epoch(e.f.Modified), epoch(e.f.Changed), epoch(e.f.Created))
		}
		if err := writeOutput(bodyfile, []byte(b.String()), 0o644); err != nil {
			return err
		}
		ui.OK("Bodyfile mit %d Einträgen: %s (z. B. mactime -b %s -d > zeitachse.csv)", len(tl), bodyfile, bodyfile)
		caseFile("Bodyfile (Zeitstempel) erstellt", bodyfile, nil)
	}
	if csvPath != "" || htmlPath != "" {
		type ev struct {
			t    time.Time
			macb []byte
			e    tlEntry
			what string // Ereignis aus dem Änderungsjournal
		}
		var evs []ev
		for _, e := range tl {
			m := map[int64]*ev{}
			var order []int64
			for i, t := range []time.Time{e.f.Modified, e.f.Accessed, e.f.Changed, e.f.Created} {
				if t.IsZero() || t.Unix() <= 0 {
					continue
				}
				k := t.UnixNano()
				if m[k] == nil {
					m[k] = &ev{t: t, macb: []byte("...."), e: e}
					order = append(order, k)
				}
				m[k].macb[i] = "macb"[i]
			}
			for _, k := range order {
				evs = append(evs, *m[k])
			}
		}
		for _, u := range usn {
			p := u.r.Path
			if p == "" {
				p = u.r.Name
			}
			evs = append(evs, ev{t: u.r.Time, macb: []byte("USN."), what: fsx.ReasonText(u.r.Reason),
				e: tlEntry{f: &fsx.FileEntry{ID: u.r.FileRef, Path: p, Name: u.r.Name}, off: u.off, fs: "NTFS-Journal"}})
		}
		sort.SliceStable(evs, func(i, j int) bool { return evs[i].t.Before(evs[j].t) })
		if csvPath != "" {
			var b strings.Builder
			b.WriteString("\ufeffZeit;MACB;Gr\u00f6\u00dfe;Gel\u00f6scht;Pfad;Dateisystem;Inode;Ereignis\n")
			q := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
			for _, x := range evs {
				del := "nein"
				if x.e.f.Deleted {
					del = "ja"
				}
				if x.what != "" {
					del = ""
				}
				fmt.Fprintf(&b, "%s;%s;%d;%s;%s;%s;%d;%s\n", x.t.Local().Format("2006-01-02 15:04:05"), string(x.macb), x.e.f.Size, del,
					q(x.e.f.Path), x.e.fs, x.e.f.ID, q(x.what))
			}
			if err := writeOutput(csvPath, []byte(b.String()), 0o644); err != nil {
				return err
			}
			ui.OK("Zeitachse mit %d Ereignissen: %s (m = ge\u00e4ndert, a = Zugriff, c = Metadaten, b = erstellt)", len(evs), csvPath)
			caseFile("Zeitachse (CSV) erstellt", csvPath, nil)
		}
		if htmlPath != "" {
			var rows strings.Builder
			esc := func(s string) string {
				s = strings.ReplaceAll(s, "&", "&amp;")
				s = strings.ReplaceAll(s, "<", "&lt;")
				return strings.ReplaceAll(s, ">", "&gt;")
			}
			for _, x := range evs {
				del := ""
				if x.e.f.Deleted {
					del = " class=\"del\""
				}
				fs := x.e.fs
				if x.what != "" {
					fs += ": " + x.what
				}
				fmt.Fprintf(&rows, "<tr%s><td>%s</td><td class=\"macb\">%s</td><td class=\"r\">%d</td><td>%s</td><td>%s</td></tr>\n",
					del, x.t.Local().Format("2006-01-02 15:04:05"), string(x.macb), x.e.f.Size, esc(x.e.f.Path), esc(fs))
			}
			html := timelineHTMLHead + rows.String() + timelineHTMLTail
			if err := writeOutput(htmlPath, []byte(html), 0o644); err != nil {
				return err
			}
			ui.OK("Durchsuchbare Zeitachse mit %d Ereignissen: %s (im Browser \u00f6ffnen)", len(evs), htmlPath)
			caseFile("Zeitachse (HTML) erstellt", htmlPath, nil)
		}
	}
	return nil
}

const timelineHTMLHead = `<!DOCTYPE html><html lang="de"><head><meta charset="utf-8"><title>Zeitachse \u2013 fpt</title>
<style>body{font-family:Segoe UI,Arial,sans-serif;margin:1em;color:#1f2328}h1{font-size:1.3em}
input{padding:.5em;width:min(420px,90%);font-size:1em;margin-bottom:.5em}
table{border-collapse:collapse;width:100%;font-size:.86em}th,td{padding:.3em .5em;border-bottom:1px solid #d0d7de;text-align:left}
th{position:sticky;top:0;background:#f6f8fa;cursor:pointer}.r{text-align:right}.macb{font-family:monospace}
tr.del{background:#fff5f5}.mut{color:#57606a}</style></head><body>
<h1>Zeitachse der Dateien</h1><p class="mut">m = ge\u00e4ndert \u00b7 a = Zugriff \u00b7 c = Metadaten \u00b7 b = erstellt \u00b7 rot = gel\u00f6scht. Spaltenkopf klicken sortiert; Suchfeld filtert.</p>
<input id="q" placeholder="Filtern nach Pfad, Datum, Dateisystem \u2026" oninput="flt()">
<table id="t"><thead><tr><th onclick="srt(0)">Zeit</th><th onclick="srt(1)">MACB</th><th onclick="srt(2)">Gr\u00f6\u00dfe</th><th onclick="srt(3)">Pfad</th><th onclick="srt(4)">Dateisystem</th></tr></thead><tbody>
`
const timelineHTMLTail = `</tbody></table>
<script>
function flt(){var q=document.getElementById('q').value.toLowerCase();for(var r of document.querySelectorAll('#t tbody tr'))r.style.display=r.textContent.toLowerCase().includes(q)?'':'none';}
function srt(n){var tb=document.querySelector('#t tbody'),rs=[...tb.rows],asc=tb.dataset.s!=n+'a';rs.sort(function(a,b){var x=a.cells[n].textContent,y=b.cells[n].textContent;if(n==2){x=+x;y=+y;}return (x>y?1:x<y?-1:0)*(asc?1:-1);});tb.dataset.s=asc?n+'a':n+'d';for(var r of rs)tb.appendChild(r);}
</script></body></html>`

// waitForDevice wartet nach einem Stromzyklus, bis das Laufwerk wieder auftaucht –
// erkannt an Seriennummer und Größe (der Gerätename kann sich ändern, z. B. sdb → sdc).
func waitForDevice(oldPath, serial string, size int64, max time.Duration) (string, error) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		if list, err := disk.List(); err == nil {
			for _, d := range list {
				if serial != "" && d.Serial == serial && d.Size == size {
					return d.Path, nil
				}
			}
		}
		if serial == "" {
			if d, err := disk.Open(oldPath, disk.OpenOptions{}); err == nil {
				ok := d.Size() == size
				d.Close()
				if ok {
					return oldPath, nil
				}
			}
		}
	}
	return "", fmt.Errorf("Laufwerk ist nach %s nicht wieder aufgetaucht", max)
}

// newImagePassword liefert das Kennwort für ein neues verschlüsseltes Image (FPT_KEY oder zweimalige Eingabe).
func newImagePassword() (string, error) { return askNewPassword("Kennwort für das Image: ") }

// askNewPassword fragt ein neues Kennwort ab (FPT_KEY oder zweimalige Eingabe) und lehnt ab, was später Ärger macht.
func askNewPassword(prompt string) (string, error) {
	pw := os.Getenv("FPT_KEY")
	if pw == "" {
		pw = ui.ReadPassword(prompt)
		if pw != "" && ui.ReadPassword("Kennwort wiederholen: ") != pw {
			return "", fmt.Errorf("die Kennwörter stimmen nicht überein")
		}
	}
	if len([]rune(pw)) < 8 {
		return "", fmt.Errorf("Kennwort zu kurz – mindestens 8 Zeichen")
	}
	if strings.TrimSpace(pw) != pw {
		return "", fmt.Errorf("das Kennwort beginnt oder endet mit einem Leerzeichen – das geht beim Eintippen später leicht verloren")
	}
	return pw, nil
}

// createEncryptedImage sichert src in einen LUKS2-Container (lesbar mit cryptsetup und als crypt:DATEI).
func createEncryptedImage(src disk.Device, srcName, path string, inf *disk.Info, unused [][2]int64, verify, skip bool) error {
	pw, err := newImagePassword()
	if err != nil {
		return err
	}
	ui.Info("Schlüssel wird abgeleitet (Argon2id, 256 MiB) …")
	v, err := fde.CreateLUKS2(path, []byte(pw), fde.CreateOptions{Label: "fpt-image", MinSize: src.Size()})
	if err != nil {
		return err
	}
	p := ui.NewProgress("Verschlüsseltes Image", src.Size())
	res, err := imaging.Clone(src, v, imaging.Options{Verify: verify, SkipErrors: skip, Progress: p, Stop: &Stop, Unused: unused, ZeroFill: true})
	v.Close()
	if err != nil {
		return err
	}
	imaging.WriteMeta(path, &imaging.Meta{Tool: "fpt", Created: time.Now(), Source: src.Path(), Model: inf.Model, Serial: inf.Serial, Size: res.Bytes,
		SectorSize: src.SectorSize(), SHA256: res.SHA256, ReadErrors: res.ReadErrors, Encrypted: true})
	ui.OK("Verschlüsseltes Image erstellt: %s (%s, LUKS2 AES-256-XTS) in %s", path, ui.SI(res.Bytes), ui.Duration(res.Elapsed))
	ui.Printf("  SHA-256 des Inhalts: %s\n  Metadaten: %s.json\n", res.SHA256, path)
	ui.Info("Öffnen: fpt … crypt:%s  ·  Linux: cryptsetup open %s sicherung", path, path)
	ui.Warn("Ohne Kennwort ist das Image nicht wiederherstellbar – Kennwort sicher aufbewahren.")
	caseLog("ergebnis", "Verschlüsseltes Image erstellt: "+path, map[string]string{"quelle": srcName, "modell": inf.Model, "seriennr": inf.Serial,
		"sha256_inhalt": res.SHA256, "lesefehler": fmt.Sprint(res.ReadErrors), "verschluesselung": "LUKS2 aes-xts-plain64"})
	return nil
}

// openEncryptedImage öffnet ein LUKS-Image (nil, nil wenn die Datei nicht verschlüsselt ist).
func openEncryptedImage(path string) (disk.Device, error) {
	d, err := disk.Open(path, disk.OpenOptions{})
	if err != nil {
		return nil, nil
	}
	if !fde.IsLUKS(d, 0) {
		d.Close()
		return nil, nil
	}
	d.Close()
	return disk.Open("crypt:"+path, disk.OpenOptions{})
}
