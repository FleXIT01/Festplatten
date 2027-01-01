package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/diag"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/usb"
)

func init() {
	register(&command{name: "surface", aliases: []string{"scan-surface", "oberflaechentest"}, group: "Diagnose",
		short: "Oberflächentest mit Latenz-Histogramm, Bad-Block-Liste, Remap/Refresh",
		usage: "surface GERÄT [--mode read|verify|refresh|remap|write] [--block 1M] [--json]", run: cmdSurface})
	register(&command{name: "bench", aliases: []string{"benchmark"}, group: "Diagnose",
		short: "Geschwindigkeit messen (sequentiell, 4K zufällig, IOPS, Zugriffszeit)",
		usage: "bench GERÄT|ORDNER [--write] [--duration 5s] [--json]", run: cmdBench})
	register(&command{name: "fakecheck", aliases: []string{"echtheit", "h2testw", "f3"}, group: "Diagnose",
		short: "Gefälschte USB-Sticks/SD-Karten erkennen (schnelle Rohprobe oder volle Prüfung)",
		usage: "fakecheck GERÄT (schnell, schreibt kurz) | fakecheck ORDNER (voller Schreib-/Lesetest) [--cert-dir ORDNER]", run: cmdFake})
	register(&command{name: "usb", group: "USB & Hersteller",
		short: "Bootfähige Sticks: Linux (PC + ARM/Raspberry Pi, geladen und geprüft), ISO/IMG, Windows, Multiboot, fpt-Werkzeugstick",
		usage: "usb live GERÄT [--arch arm64] [--iso fpt-live.iso]   (fpt-Live-Stick; fehlt die ISO, wird sie geladen und geprüft)\n" +
			"       usb update [GERÄT] [--iso fpt-live.iso]   (vorhandenen fpt-Live-Stick auf die neueste Version bringen – nur Änderungen, mit Verifikation; geht auch im Live-System selbst)\n" +
			"       usb linux liste [--arch arm64]   (Linux-Distributionen für PC und ARM: Ubuntu, Debian, Mint, Fedora, openSUSE, Arch, Alpine, Kali, Raspberry Pi OS …)\n" +
			"       usb linux NAME GERÄT [--arch arm64] [--direkt] [--behalten]   (aktuelle Version laden, SHA-256 prüfen, schreiben, verifizieren)\n" +
			"       usb linux DATEI|URL GERÄT [--sha256 PRÜFSUMME]   (.iso, .img, .img.xz/.gz/.zst/.bz2, .tar.gz) | usb linux laden NAME\n" +
			"       usb linux NAME GERÄT --persistence GRÖSSE|max   (Datenspeicher: Ubuntu, Mint, Debian Live, Kali Live behalten Dateien und Einstellungen)\n" +
			"       usb linux raspios GERÄT [--local-user NAME] [--ssh] [--ssh-key KEY] [--wifi NAME] [--region de-AT] [--computer-name NAME]   (Raspberry Pi einrichten: Benutzer, WLAN, SSH, Region)\n" +
			"       usb reset GERÄT [--label NAME] [--fs fat32|exfat|ext4] [--scheme mbr|gpt]   (wieder normaler Datenstick: alte Reste weg, FAT32 über den ganzen Stick)\n" +
			"       usb write IMAGE.iso GERÄT [--no-verify] [--raw] | usb kit GERÄT|ORDNER [--label FPT]\n" +
			"       usb windows WINDOWS.iso GERÄT [--assets ORDNER]   (Windows-Installationsstick: UEFI + BIOS, install.wim > 4 GiB wird geteilt)\n" +
			"           [--skip-requirements] [--local-user NAME] [--skip-privacy] [--no-bitlocker] [--region de-AT] [--computer-name NAME] [--scheme mbr|gpt]   (Voreinstellungen: Windows 11 ohne TPM, lokales Konto, keine Datenschutzfragen)\n" +
			"       usb macos GERÄT [--installer APP]   (macOS-Installationsstick, nur auf einem Mac)\n" +
			"       usb multiboot GERÄT [--iso a.iso,b.iso] [--assets ORDNER]   (Multiboot-Stick: ISOs in Ordner 'iso' kopieren, Menü automatisch)\n" +
			"       usb fetch   (fpt-live.iso und Bootbausteine vorab herunterladen und prüfen)", run: cmdUSB})
}

func cmdSurface(args []string) error {
	c := find("surface")
	fs := flags(c)
	mode := fs.String("mode", "read", "read (zerstörungsfrei), verify, refresh, remap, write (ZERSTÖRT DATEN)")
	bsS := fs.String("block", "1M", "Blockgröße")
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	direct := fs.Bool("direct", false, "direkte Laufwerksbefehle mit kurzem Timeout (zeigt echte Sektorlatenz ohne Treiber-Wiederholungen)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	bs, err := ui.ParseSize(*bsS)
	if err != nil {
		return err
	}
	adminHint()
	var d disk.Device
	switch *mode {
	case "read", "verify":
		d, err = disk.Open(pos[0], disk.OpenOptions{Direct: true})
	case "refresh", "remap", "write":
		var inf *disk.Info
		d, inf, err = openForWrite(pos[0], false, true)
		if err == nil {
			msg := map[string]string{"write": ui.N("Schreibtest ZERSTÖRT ALLE DATEN auf %s"),
				"refresh": ui.N("Refresh liest und schreibt jeden Block zurück (Daten bleiben erhalten; Stromausfall riskant) auf %s"),
				"remap":   ui.N("Remap überschreibt UNLESBARE Sektoren mit Nullen auf %s")}[*mode]
			ask := ui.ConfirmRisky
			if *mode == "write" {
				ask = ui.ConfirmDestructive
			}
			if !ask(strings.ToUpper(*mode), msg, describe(inf)) {
				d.Close()
				return fmt.Errorf("abgebrochen")
			}
		}
	default:
		return fmt.Errorf("unbekannter Modus %q", *mode)
	}
	if err != nil {
		return err
	}
	defer d.Close()
	if *direct && (*mode == "read" || *mode == "verify") {
		dd, err := ata.NewDirect(d, 2*time.Second)
		if err != nil {
			return fmt.Errorf("--direct: %v", err)
		}
		ui.Info("Direktmodus: %s-Lesebefehle", strings.ToUpper(dd.Mode()))
		d = dd
	}
	p := ui.NewProgress("Oberflächentest", d.Size())
	r, err := diag.Surface(d, diag.SurfaceOptions{BlockSize: int(bs), Mode: *mode, Progress: p, Stop: &Stop})
	if err != nil {
		return err
	}
	stopErr := surfaceError(r)
	if *asJSON {
		printJSON(r)
		return stopErr
	}
	printSurface(r, d)
	return stopErr
}

// surfaceError: Ein abgebrochener Test und ein defektes Laufwerk sind kein Erfolg (sonst zeigt die Oberfläche
// einen grünen Haken).
func surfaceError(r *diag.SurfaceResult) error {
	switch {
	case r.Stopped:
		return fmt.Errorf("abgebrochen – nicht das ganze Laufwerk ist geprüft")
	case strings.HasPrefix(r.Verdict, "DEFEKT"):
		return fmt.Errorf("Oberflächentest nicht bestanden – das Laufwerk ist defekt")
	}
	return nil
}

func printSurface(r *diag.SurfaceResult, d disk.Device) {
	ui.Header(ui.Tf("Oberflächentest: %s", d.Path()))
	var total int64
	for _, v := range r.Histogram {
		total += v
	}
	for i, name := range diag.BucketNames {
		v := r.Histogram[i]
		bar := ""
		if total > 0 {
			w := int(float64(v) / float64(total) * 40)
			if v > 0 && w == 0 {
				w = 1
			}
			bar = strings.Repeat("■", w)
		}
		col := ui.Green
		switch {
		case i >= 6:
			col = ui.Red
		case i >= 4:
			col = ui.Yellow
		}
		ui.Printf("  %-9s %10d  %s\n", name, v, col(bar))
	}
	ui.Printf("\n  Durchsatz: min %.0f / Ø %.0f / max %.0f MB/s, Dauer %s\n", r.MinRate, r.AvgRate, r.MaxRate, ui.Duration(r.Elapsed))
	if len(r.RatePoints) > 4 {
		ui.Println("  Geschwindigkeitsverlauf (Anfang → Ende):")
		ui.Println("  " + sparkline(r.RatePoints, 70))
	}
	for i, b := range r.BadBlocks {
		if i >= 20 {
			ui.Printf("  ... und %d weitere\n", len(r.BadBlocks)-20)
			break
		}
		ui.Printf("  %s defekt bei Byte %d (LBA %d)\n", ui.Red("✖"), b, b/int64(d.SectorSize()))
	}
	verdictColor := ui.Green
	if strings.HasPrefix(r.Verdict, "DEFEKT") {
		verdictColor = ui.Red
	} else if !strings.HasPrefix(r.Verdict, "GUT") {
		verdictColor = ui.Yellow
	}
	ui.Println("\n  " + verdictColor(ui.TE(r.Verdict)))
}

func sparkline(v []float64, width int) string {
	if len(v) == 0 {
		return ""
	}
	marks := []rune("▁▂▃▄▅▆▇█")
	max := 0.0
	for _, x := range v {
		if x > max {
			max = x
		}
	}
	step := float64(len(v)) / float64(width)
	if step < 1 {
		step = 1
	}
	var b strings.Builder
	for f := 0.0; int(f) < len(v); f += step {
		x := v[int(f)]
		i := 0
		if max > 0 {
			i = int(x / max * float64(len(marks)-1))
		}
		b.WriteRune(marks[i])
	}
	return b.String()
}

func cmdBench(args []string) error {
	c := find("bench")
	fs := flags(c)
	write := fs.Bool("write", false, "Schreibtests auf einem GERÄT (ZERSTÖRT DATEN); bei ORDNER immer aktiv")
	dur := fs.Duration("duration", 5*time.Second, "Dauer je Test")
	sizeS := fs.String("filesize", "1G", "Testdateigröße bei ORDNER")
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	var r *diag.BenchResult
	slow := false
	if st, err := os.Stat(pos[0]); err == nil && st.IsDir() {
		sz, err := ui.ParseSize(*sizeS)
		if err != nil {
			return err
		}
		r, err = diag.BenchDir(pos[0], diag.BenchOptions{Duration: *dur, FileSize: sz})
		if err != nil {
			return err
		}
	} else {
		var d disk.Device
		if *write {
			var inf *disk.Info
			d, inf, err = openForWrite(pos[0], false, true)
			if err == nil && !ui.ConfirmDestructive("JA", "Schreib-Benchmark zerstört Daten auf %s", describe(inf)) {
				d.Close()
				return fmt.Errorf("abgebrochen")
			}
		} else {
			d, err = openRead(pos[0], true)
		}
		if err != nil {
			return err
		}
		defer d.Close()
		r, err = diag.Bench(d, diag.BenchOptions{Duration: *dur, Write: *write})
		if err != nil {
			return err
		}
		slow = assessBench(d, benchInfo(pos[0], d), r)
	}
	if *asJSON {
		printJSON(r)
		return nil
	}
	ui.Header(ui.Tf("Benchmark: %s", r.Target))
	ui.Printf("  %-26s %10.1f MB/s\n", "Sequentiell lesen (1 MiB)", r.SeqReadMB)
	if r.SeqWriteMB > 0 {
		ui.Printf("  %-26s %10.1f MB/s\n", "Sequentiell schreiben", r.SeqWriteMB)
	}
	ui.Printf("  %-26s %10.1f MB/s  (%0.f IOPS)\n", "4K zufällig lesen (QD1)", r.Rnd4kRMB, r.Rnd4kRIOPS)
	if r.Rnd4kWIOPS > 0 {
		ui.Printf("  %-26s %10.1f MB/s  (%0.f IOPS)\n", "4K zufällig schreiben", r.Rnd4kWMB, r.Rnd4kWIOPS)
	}
	ui.Printf("  %-26s %10.2f ms\n", "Mittlere Zugriffszeit", r.AccessMs)
	if r.Cached {
		ui.Warn("Messung ohne Cache-Umgehung möglich – Werte können zu hoch sein")
	}
	printAssessment(r, slow)
	return nil
}

func cmdFake(args []string) error {
	c := find("fakecheck")
	fs := flags(c)
	keep := fs.Bool("keep", false, "Testdateien behalten")
	certDirDef := config.Load().CertDir
	if certDirDef == "" {
		certDirDef = "zertifikate"
	}
	certDir := fs.String("cert-dir", certDirDef, "Ordner für den Bericht bei Fälschung oder Defekt (leer = keiner)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	r, inf, kind, err := runFake(pos[0], *keep)
	if err != nil {
		return err
	}
	ui.Header("Echtheitsprüfung")
	real := ui.SI(r.Real)
	if r.Silent {
		real = ui.T("unbekannt")
	}
	ui.Printf("  Angegeben: %s\n  Echt:      %s\n", ui.SI(r.Claimed), real)
	if r.WriteMBs > 0 {
		ui.Printf("  Schreiben: %.1f MB/s   Lesen: %.1f MB/s\n", r.WriteMBs, r.ReadMBs)
	}
	if r.Fake || r.Defect {
		ui.Println("  " + ui.Red(ui.Tf("FÄLSCHUNG/DEFEKT: %s", r.Detail)))
	} else if r.Unsure {
		ui.Println("  " + ui.Yellow(ui.Tf("UNKLAR: %s", r.Detail)))
	} else {
		ui.Println("  " + ui.Green(ui.Tf("ECHT: %s", r.Detail)))
	}
	if r.Fake || r.Defect {
		saveCapacityReport(*certDir, capacityData(r, inf, kind))
	}
	if r.Lost > 0 {
		return fmt.Errorf("Nicht wiederherstellbare Prüfblöcke: %d – dort sind Daten verloren", r.Lost)
	}
	if r.Fake || r.Defect {
		// Ein Fund ist kein Erfolg: Die Oberfläche darf hier keinen grünen Haken zeigen.
		return fmt.Errorf("Prüfung nicht bestanden – diesem Laufwerk keine Daten anvertrauen")
	}
	if r.Unsure {
		return fmt.Errorf("Prüfung ohne Ergebnis")
	}
	return nil
}

// probeRaw: in Tests ersetzbar.
var probeRaw = diag.ProbeRaw

// runFake prüft einen Ordner (voll) oder ein Laufwerk (schnelle Probe). inf und kind gibt es nur beim Laufwerk.
func runFake(path string, keep bool) (r *diag.FakeResult, inf *disk.Info, kind string, err error) {
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		ui.Info("Voller Test: füllt den freien Platz von %s und liest alles zurück", path)
		r, err = diag.FillVerify(path, keep, &Stop)
		return r, nil, "", err
	}
	d, inf, err := openForWrite(path, false, true)
	if err != nil {
		return nil, nil, "", err
	}
	defer d.Close()
	cl, _ := classifyDrive(d, inf) // dieselbe Art wie im Laufwerks-Check
	kind = ui.T(cl.Name)
	ui.Info("Schnelle Rohprobe auf %s: ca. 150 Prüfblöcke werden gesichert, beschrieben, geprüft und wiederhergestellt.", describeAs(inf, kind))
	ui.Warn("Bei echten Fälschungen können Daten im 'Phantom'-Bereich bereits verloren sein – vorher sichern!")
	if !ui.Confirm("Fortfahren?") {
		return nil, nil, "", fmt.Errorf("abgebrochen")
	}
	r, err = probeRaw(d)
	return r, inf, kind, err
}

func cmdUSB(args []string) error {
	c := find("usb")
	fs := flags(c)
	noVerify := fs.Bool("no-verify", false, "Verifikation überspringen")
	label := fs.String("label", "FPT-BOOT", "Datenträgername")
	bin := fs.String("bin-dir", "", "Ordner mit fpt-Binaries für alle Plattformen (Standard: Programmordner)")
	assets := fs.String("assets", "", "Bootbausteine für multiboot/windows (Standard: boot-assets neben fpt, /fpt-assets im Live-System, sonst automatisch geladen)")
	isos := fs.String("iso", "", "multiboot: ISO-Dateien gleich mitkopieren (Komma-getrennt); live: zu schreibende fpt-live.iso")
	splitMB := fs.Int("split-size", 3800, "windows: Teilgröße für install.swm in MiB")
	raw := fs.Bool("raw", false, "write: auch Windows-ISOs 1:1 schreiben (statt Installationsstick)")
	arch := fs.String("arch", "", "linux, live: Zielrechner – amd64 (PC, Standard), arm64 (Raspberry Pi 3/4/5, ARM-Rechner), armhf (ältere Raspberry Pi)")
	sha := fs.String("sha256", "", "linux: offizielle SHA-256 bei eigener Download-Adresse")
	direct := fs.Bool("direkt", false, "linux: ohne Zwischendatei direkt auf den Stick laden (Prüfsumme wird trotzdem geprüft)")
	keep := fs.Bool("behalten", false, "linux: geladenes Abbild im Zwischenspeicher behalten (für weitere Sticks)")
	asJSON := fs.Bool("json", false, "linux liste: als JSON ausgeben")
	app := fs.String("installer", "", "macos: Installationsprogramm (Standard: „Install macOS …“ aus dem Ordner Programme)")
	fsName := fs.String("fs", "fat32", "reset: Dateisystem – fat32 (überall lesbar), exfat (Dateien über 4 GB) oder ext4 (nur Linux)")
	win := winFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) >= 1 && (pos[0] == "linux" || pos[0] == "distro") {
		pi, err := win.piSetup()
		if err != nil {
			return err
		}
		return cmdUSBLinux(pos[1:], linuxOpts{arch: *arch, sha: *sha, direct: *direct, keep: *keep, noVerify: *noVerify, label: *label, json: *asJSON, pi: pi, persist: win.persist})
	}
	if len(pos) >= 1 && (pos[0] == "update" || pos[0] == "aktualisieren") {
		return cmdUSBUpdate(pos[1:], strings.TrimSpace(*isos), *noVerify)
	}
	if len(pos) == 1 && (pos[0] == "fetch" || pos[0] == "laden") {
		return usbFetch(*assets)
	}
	if err := need(pos, 2, c); err != nil {
		return err
	}
	switch pos[0] {
	case "live":
		return usbLive(pos[1], *arch, strings.TrimSpace(*isos), *assets, *splitMB, *noVerify, *raw)
	case "write", "schreiben":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		return usbWrite(pos[1], pos[2], *assets, *splitMB, *noVerify, *raw)
	case "kit":
		return usbKit(pos[1], *bin, *label)
	case "windows", "win":
		if err := need(pos, 3, c); err != nil {
			return err
		}
		win.label, win.splitMB, win.assets = *label, *splitMB, biosAssets(*assets)
		if win.label == "FPT-BOOT" {
			win.label = "WIN-SETUP"
		}
		return usbWindows(pos[1], pos[2], *win)
	case "reset", "normal", "format":
		return cmdUSBReset(pos[1], usb.ResetOptions{Label: *label, FS: *fsName, Scheme: win.scheme})
	case "macos", "mac":
		return usbMacOS(pos[1], *app)
	case "multiboot", "ventoy":
		return usbMultiboot(pos[1], *isos, *assets, *bin, *label)
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (live, linux, write, windows, macos, kit, multiboot, reset, fetch)", pos[0])
}

// usbFetch lädt Live-ISO und Bootbausteine vorab.
func usbFetch(assets string) error {
	iso, err := ensureLiveISO("amd64")
	if err != nil {
		return err
	}
	a, err := ensureAssets(assets)
	if err != nil {
		return err
	}
	ui.OK("Bereit: %s und Bootbausteine in %s", iso, a)
	return nil
}

func usbLive(target, arch, iso, assets string, splitMB int, noVerify, raw bool) error {
	switch arch {
	case "":
		arch = "amd64"
	case "amd64", "arm64":
	default:
		return fmt.Errorf("--arch %s: Das Live-System gibt es für amd64 (PC) und arm64 (ARM-PC, Raspberry Pi 3 bis 5)", arch)
	}
	if iso == "" {
		var err error
		if iso, err = ensureLiveISO(arch); err != nil {
			return err
		}
	}
	if err := usbWrite(iso, target, assets, splitMB, noVerify, raw); err != nil {
		return err
	}
	addDataArea(iso, target)
	if arch == "arm64" || fileArch(iso) == "arm64" {
		ui.Info("Fertig. Raspberry Pi: Stick oder SD-Karte mit dem Live-System einstecken, das kaputte Laufwerk oder die kaputte SD-Karte per USB anschließen und einschalten. ARM-PC: im Startmenü den USB-Stick wählen.")
		return nil
	}
	ui.Info("Fertig. So startest du davon: Stick am Ziel-PC anstecken, einschalten und das Startmenü öffnen (meist F12, F11, F8 oder Esc; Mac: Alt-Taste halten) und den USB-Stick wählen. Secure Boot darf eingeschaltet bleiben.")
	return nil
}

// fileArch sagt, für welchen Prozessor die Datei eines Live-Systems ist.
func fileArch(iso string) string {
	f, err := os.Open(iso)
	if err != nil {
		return ""
	}
	defer f.Close()
	return liveMediumArch(f)
}

// usbKit formatiert einen Stick bzw. kopiert fpt für alle Systeme in den Ordner target.
func usbKit(target, bin, label string) error {
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		files, err := usb.CopyKit(target, bin)
		if err != nil {
			return err
		}
		ui.OK("Werkzeugstick vorbereitet in %s: %s", target, strings.Join(files, ", "))
		return nil
	}
	d, inf, err := openForWrite(target, false, false)
	if err != nil {
		return err
	}
	if !ui.ConfirmDestructive("JA", "%s wird neu partitioniert und mit FAT32 formatiert", describe(inf)) {
		d.Close()
		return fmt.Errorf("abgebrochen")
	}
	if _, err := usb.MakeKit(d, label); err != nil {
		d.Close()
		return err
	}
	d.Close()
	ui.OK("Stick partitioniert und formatiert (FAT32 „%s“).", label)
	ui.Info("Stick neu einstecken und dann: fpt usb kit <Laufwerksbuchstabe bzw. Einhängepunkt>  – kopiert fpt für Windows, Linux und macOS")
	return nil
}

func usbMultiboot(target, isos, assets, bin, label string) error {
	a, err := ensureAssets(assets)
	if err != nil {
		return err
	}
	d, inf, err := openForWrite(target, false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	if !ui.ConfirmDestructive("JA", "%s wird zum Multiboot-Stick (alle Daten gehen verloren)", describe(inf)) {
		return fmt.Errorf("abgebrochen")
	}
	var list []string
	for _, x := range strings.Split(isos, ",") {
		if x = strings.TrimSpace(x); x != "" {
			list = append(list, x)
		}
	}
	if err := usb.MakeMultiboot(d, usb.MultibootOptions{Assets: a, ISOs: list, BinDir: bin, Label: label}); err != nil {
		return err
	}
	ui.OK("Multiboot-Stick fertig (BIOS + UEFI). Weitere ISOs einfach in den Ordner 'iso' kopieren – das Menü erkennt sie automatisch.")
	return nil
}

// usbWrite schreibt ein ISO/Image verifiziert auf den Stick (Windows-ISOs als Installationsstick).
func usbWrite(iso, dev, assets string, splitMB int, noVerify, raw bool) error {
	hybrid, _, note, err := usb.InspectISO(iso)
	if err != nil {
		return err
	}
	if !hybrid && !raw {
		if _, werr := usb.InspectWindowsISO(iso); werr == nil {
			ui.Info("Windows-Installationsmedium erkannt – erstelle bootfähigen Installationsstick (statt 1:1-Kopie; --raw erzwingt die Kopie).")
			return usbWindows(iso, dev, winOpts{assets: biosAssets(assets), label: "WIN-SETUP", splitMB: splitMB, scheme: "mbr"})
		}
	}
	ui.Info("%s", note)
	d, inf, err := openForWrite(dev, false, true)
	if err != nil {
		return err
	}
	defer d.Close()
	if !ui.ConfirmDestructive("JA", "%s wird mit %s überschrieben", describe(inf), iso) {
		return fmt.Errorf("abgebrochen")
	}
	r, err := usb.WriteImage(iso, d, !noVerify, &Stop)
	_ = disk.RereadPartitions(d)
	if err != nil {
		return err
	}
	ui.OK("Stick geschrieben: %s in %s, SHA-256 %s", ui.SI(r.Bytes), ui.Duration(r.Elapsed), r.SHA256)
	if r.Verified {
		ui.OK("Verifikation erfolgreich")
	}
	return nil
}

// biosAssets: Bootbausteine für den BIOS-Start eines Windows-Sticks – vorhanden oder geladen;
// klappt das nicht, startet der Stick eben nur per UEFI (Warnung folgt in usbWindows).
func biosAssets(a string) string {
	p, err := ensureAssets(a)
	if err != nil {
		ui.Warn("%v", err)
		return ""
	}
	return p
}

// findLiveISO sucht ein vorhandenes Live-System für arch an üblichen Orten (neben dem Programm, im
// Bootbaustein-Ordner, im Benutzer-Download/-Home). Leer, wenn keine gefunden wird – dann hilft
// der Assistent beim Beziehen bzw. Bauen.
func findLiveISO(arch string) string {
	exe, _ := os.Executable()
	home, _ := os.UserHomeDir()
	dirs := []string{
		filepath.Dir(exe),
		filepath.Join(filepath.Dir(exe), "boot-assets"),
		"/fpt-assets", "/run/fpt-assets", "dist", "dist/boot-assets",
	}
	if home != "" {
		dirs = append(dirs, home, filepath.Join(home, "Downloads"), filepath.Join(home, "Desktop"))
	}
	names := []string{liveISOName(arch)}
	if arch != "arm64" {
		names = append(names, "fpt-live-"+fpt.Version+".iso")
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for _, name := range names {
			p := filepath.Join(d, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
				return p
			}
		}
	}
	return ""
}

// findAssets sucht die GRUB-Bootbausteine (boot.img, core.img, Module).
func findAssets(a string) string {
	if a != "" {
		return a
	}
	exe, _ := os.Executable()
	// zuletzt: früher automatisch geladene (fpt usb fetch bzw. Live-/Multiboot-Stick)
	for _, cand := range []string{filepath.Join(filepath.Dir(exe), "boot-assets"), "/fpt-assets", "/run/fpt-assets", "dist/boot-assets", filepath.Join(fptCacheDir(), "boot-assets")} {
		if _, err := os.Stat(filepath.Join(cand, "core.img")); err == nil {
			return cand
		}
	}
	return ""
}
