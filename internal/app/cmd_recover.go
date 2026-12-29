package app

import (
	"flag"
	"fmt"
	"github.com/flexit01/festplatten/internal/power"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/rescue"
	"github.com/flexit01/festplatten/internal/ui"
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
		return printRescuePlan(pos[0], dstPath, config)
	}
	if err := checkRescuePaths(pos[0], dstPath, config.mapf); err != nil {
		return err
	}
	adminHint()
	src, err := openRescueSource(pos[0])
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
			ui.Info("Direktmodus: Fehler: %d, Timeouts: %d, Geräte-Resets: %d", dd.Errors.Load(), dd.Timeouts.Load(), dd.Resets.Load())
		}()
		src = dd
	}
	revive, err := rescueRevive(pos[0], src.Size(), config)
	if err != nil {
		return err
	}
	dst, targetNew, err := openRescueTarget(dstPath, targetDevice, !config.resumeOnly)
	if err != nil {
		return err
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
		printRescueResult(st, src.Size(), pos[0], dstPath, config.mapf, err == nil)
		if err == nil && st.Bad > 0 {
			reportRescueDamage(dst, src.Size(), src.SectorSize(), config.mapf)
		}
	}
	return err
}

func openRescueSource(path string) (disk.Device, error) {
	if simEnabled(path) {
		d, _ := openSim(path)
		return d, nil
	}
	// Bei Images kann Direct-I/O eine größere Ausrichtung als die Größe einzelner Sektoren verlangen.
	return disk.Open(path, disk.OpenOptions{Direct: disk.IsDeviceTarget(path)})
}

func printRescuePlan(src, dst string, config *rescueCLIOptions) error {
	plan, err := makeRescuePlan(src, dst, config.mapf, config.acceptMap, config.resumeOnly)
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

// rescueRevive liefert die Funktion, die ein hängendes Laufwerk aus- und wieder einschaltet (--power-cycle), sonst nil.
func rescueRevive(path string, size int64, config *rescueCLIOptions) (func() (disk.Device, error), error) {
	if config.powerSpec == "" {
		return nil, nil
	}
	cyc, err := power.New(config.powerSpec, path, time.Duration(config.powerOff)*time.Second)
	if err != nil {
		return nil, fmt.Errorf("--power-cycle: %v", err)
	}
	inf := disk.InfoFor(path)
	ui.Info("Wiederbelebung hängender Laufwerke: %s (Seriennummer %s)", cyc.Describe(), inf.Serial)
	return func() (disk.Device, error) {
		if err := cyc.Cycle(); err != nil {
			return nil, err
		}
		p, err := waitForDevice(path, inf.Serial, size, 90*time.Second)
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
	}, nil
}

// openRescueTarget öffnet das Ziel. isNew: Die Zieldatei gab es vorher nicht.
func openRescueTarget(path string, device, create bool) (dst disk.Device, isNew bool, err error) {
	if !device {
		_, statErr := os.Stat(path)
		dst, err = disk.Open(path, disk.OpenOptions{Write: true, Create: create})
		return dst, os.IsNotExist(statErr), err
	}
	dst, inf, err := openForWrite(path, false, false)
	if err != nil {
		return nil, false, err
	}
	if !ui.ConfirmDestructive("JA", "Zielgerät %s wird überschrieben", describe(inf)) {
		dst.Close()
		return nil, false, fmt.Errorf("abgebrochen")
	}
	return dst, false, nil
}

func printRescueResult(st *rescue.Stats, size int64, src, dst, mapFile string, ok bool) {
	ui.Header("Rettungsergebnis")
	pct := float64(st.Rescued) * 100 / float64(size)
	ui.Printf("  Gerettet:      %s (%.4f %%)\n  Defekt:        %s\n  Offen:         %s\n  Fehlerbereiche: %d\n  Lesefehler:    %d\n  Dauer:         %s\n",
		ui.SI(st.Rescued), pct, ui.SI(st.Bad), ui.SI(st.Pending), st.ErrAreas, st.ReadErrs, ui.Duration(st.Elapsed))
	if st.Completed && st.Bad == 0 {
		ui.OK("Vollständig gerettet.")
	} else if st.Completed {
		ui.Warn("Abgeschlossen mit unlesbaren Bereichen. Weitere Versuche: gleicher Befehl mit --retries erhöhen.")
	}
	if !ok {
		ui.Warn("Nicht fertig – der Stand ist gesichert. Weitermachen: denselben Befehl noch einmal starten.")
		return
	}
	ui.Info("Nächste Schritte: 'fpt undelete %s' / 'fpt carve %s ORDNER' / 'fpt part scan %s'", dst, dst, dst)
	if st.ErrAreas > 0 {
		ui.Info("Vorgehen bei den Fehlerbereichen: fpt advise %s --map %s", src, mapFile)
	}
}

// reportRescueDamage nennt nach der Rettung die Dateien, in denen unlesbare Stellen liegen.
func reportRescueDamage(dst disk.Device, size int64, sector int, mapFile string) {
	m, err := rescue.LoadMap(mapFile, size)
	if err != nil {
		return // ohne Karte (ausgeschaltet) nicht festzustellen
	}
	var bad [][2]int64
	for _, r := range m.Find(rescue.BadSector) {
		bad = append(bad, [2]int64{r.Pos, r.Size})
	}
	reportDamage(imageSectorSize{Device: dst, sector: sector}, bad, true)
}

func isDev(p string) bool {
	return strings.HasPrefix(p, "/dev/") || strings.HasPrefix(p, `\\.\`)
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
