package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/vdisk"
	"github.com/flexit01/festplatten/internal/vendor"
)

func init() {
	register(&command{name: "list", aliases: []string{"ls", "laufwerke"}, group: "Laufwerke", short: "Alle Laufwerke anzeigen",
		usage: "list [--json] [--smart] [--all]", run: cmdList})
	register(&command{name: "info", group: "Laufwerke", short: "Details: Partitionen, Identify, HPA/DCO, Löschfähigkeiten",
		usage: "info GERÄT [--json]", run: cmdInfo})
	register(&command{name: "smart", aliases: []string{"health"}, group: "Diagnose", short: "SMART/Health auslesen, Selbsttests (wie CrystalDiskInfo)",
		usage: "smart GERÄT [--json] [--test short|long|abort] [--log]", run: cmdSmart})
	register(&command{name: "vendor", aliases: []string{"hersteller"}, group: "USB & Hersteller", short: "Hersteller, Firmware-Slots, passende Hersteller-Tools",
		usage: "vendor GERÄT [--json]", run: cmdVendor})
	register(&command{name: "firmware", group: "USB & Hersteller", short: "Firmware-Update einspielen (NVMe/ATA, Hersteller-Image)",
		usage: "firmware GERÄT --file IMAGE [--slot N] [--activate]", run: cmdFirmware})
	register(&command{name: "hex", aliases: []string{"hexdump"}, group: "Werkzeuge", short: "Hex-Ansicht und -Bearbeitung von Sektoren (Low-Level-Editor)",
		usage: "hex GERÄT|DATEI [--offset N|--lba N] [--length N] [--write HEX --at OFFSET]", run: cmdHex})
}

func cmdList(args []string) error {
	c := find("list")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	withSmart := fs.Bool("smart", false, "Gesundheitszustand mit anzeigen (langsamer)")
	showAll := fs.Bool("all", false, "auch virtuelle Laufwerke zeigen (Loop-/Snap-Geräte, eingehängte Abbilder)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	list, hidden, err := listDrives(*showAll)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(list)
		return nil
	}
	adminHint()
	var rows [][]string
	for _, d := range list {
		sys := ""
		if d.System {
			sys = ui.Red("SYSTEM")
		}
		health := ""
		if *withSmart {
			if dev, err := openRead(d.Path, false); err == nil {
				if r, err := smart.Read(dev); err == nil {
					health = colorHealth(r.Health)
				}
				dev.Close()
			}
		}
		if d.Serial == "" && isAdmin() {
			// ohne udev (z. B. Live-System) Seriennummer direkt vom Laufwerk lesen
			if dev, err := openRead(d.Path, false); err == nil {
				if id, err := ata.IdentifyATA(dev); err == nil {
					d.Serial = id.Serial
				} else if c, err := ata.NVMeIdentifyController(dev); err == nil {
					d.Serial = c.Serial
				}
				dev.Close()
			}
		}
		mounts := strings.Join(d.Mounts, ",")
		if len(mounts) > 28 {
			mounts = mounts[:25] + "..."
		}
		rows = append(rows, []string{d.Path, ui.SI(d.Size), d.MediaType(), strings.ToUpper(d.Transport), trunc(d.Model, 32), trunc(d.Serial, 20), health, mounts, sys})
	}
	ui.Table(os.Stdout, []string{"Gerät", "Größe", "Typ", "Bus", "Modell", "Seriennr.", "Zustand", "Eingehängt", ""}, rows)
	if hidden > 0 {
		ui.Info("Ausgeblendete virtuelle Laufwerke (Loop/Snap, eingehängte Abbilder): %d – anzeigen mit „fpt list --all“", hidden)
	}
	return nil
}

func trunc(s string, n int) string {
	if len([]rune(s)) > n {
		return string([]rune(s)[:n-1]) + "…"
	}
	return s
}

func colorHealth(h string) string {
	switch h {
	case "GUT":
		return ui.Green(h)
	case "VORSICHT":
		return ui.Yellow(h)
	case "SCHLECHT":
		return ui.Red(h)
	}
	return h
}

func cmdInfo(args []string) error {
	c := find("info")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	inf := disk.InfoFor(pos[0])
	if simEnabled(pos[0]) {
		_, inf = openSim(pos[0])
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	out := map[string]interface{}{"device": inf}
	t, terr := part.Read(d)
	if terr == nil {
		out["partition_table"] = t
	}
	var caps *sanitize.Caps
	if !d.IsFile() {
		caps, _ = sanitize.Detect(d)
		out["sanitize"] = caps
	}
	if *asJSON {
		printJSON(out)
		return nil
	}
	ui.Header(ui.Tf("Laufwerk %s", inf.Path))
	kv := [][]string{
		{"Modell", inf.Model}, {"Seriennummer", inf.Serial}, {"Firmware", inf.Firmware},
		{"Kapazität", fmt.Sprintf("%s (%s, %d Bytes)", ui.SI(inf.Size), ui.IEC(inf.Size), inf.Size)},
		{"Sektoren", ui.Tf("logisch %d B / physisch %d B", d.SectorSize(), d.PhysicalSectorSize())},
		{"Typ / Bus", ui.T(inf.MediaType()) + " / " + strings.ToUpper(inf.Transport)},
		{"Wechselmedium", jaNein(inf.Removable)},
	}
	if inf.System {
		kv = append(kv, []string{"Schutz", ui.Red(ui.Tf("SYSTEMLAUFWERK: %s", inf.SystemReason))})
	}
	if len(inf.Holders) > 0 {
		kv = append(kv, []string{"In Benutzung durch", strings.Join(inf.Holders, ", ")})
	}
	if rc := disk.DetectRAIDController(inf); rc != nil {
		if rc.Logical {
			kv = append(kv, []string{"RAID-Controller", ui.Yellow(ui.Tf("%s – logisches Laufwerk, die einzelnen Platten sind verdeckt", ui.T(rc.Family)))})
		} else {
			kv = append(kv, []string{"RAID-Controller", ui.Tf("%s – Platte direkt durchgereicht (JBOD/HBA)", ui.T(rc.Family))})
		}
	}
	if vd, ok := d.(interface {
		Kind() string
	}); ok {
		info := ""
		if x, ok := d.(*vdisk.Device); ok {
			info = x.Info
		}
		kv = append(kv, []string{"Containerformat", vd.Kind() + " – " + info})
		kv[3][1] = ui.Tf("%s virtuell (%d Bytes)", ui.SI(d.Size()), d.Size())
	}
	for _, r := range kv {
		ui.Printf("  %-18s %s\n", ui.T(r[0])+":", r[1])
	}
	if t != nil {
		printTable(t)
	}
	if caps != nil {
		printCaps(caps)
	}
	if !d.IsFile() {
		if oi, err := ata.OpalDiscovery(d); err == nil {
			st := "nicht gesperrt"
			if oi.Locked {
				st = ui.Red("GESPERRT")
			}
			ui.Printf("  Selbstverschlüsselung: %s, Sperre %s, %s (Details: fpt opal %s)\n", strings.Join(oi.SSC, "/"), jaNein(oi.LockingEnabled), st, inf.Path)
		}
	}
	return nil
}

func jaNein(b bool) string {
	if b {
		return "ja"
	}
	return "nein"
}

func printTable(t *part.Table) {
	ui.Header(fmt.Sprintf("Partitionstabelle: %s", strings.ToUpper(t.Kind)))
	if t.DiskGUIDStr != "" {
		ui.Printf("  Laufwerks-GUID: %s\n", t.DiskGUIDStr)
	}
	if t.WholeFS != nil {
		ui.Printf("  Kein Partitionsschema – das ganze Laufwerk enthält %s (%s)\n", ui.Bold(t.WholeFS.String()), ui.SI(t.WholeFS.Size))
	}
	ss := int64(t.SectorSize)
	var rows [][]string
	for _, p := range t.Partitions {
		fsn := "-"
		if p.FS != nil {
			fsn = p.FS.String()
			if p.FS.Encrypted {
				fsn += " 🔒"
			}
		}
		flags := ""
		if p.Bootable {
			flags = "boot"
		}
		if p.Logical {
			flags += " " + ui.T("logisch")
		}
		rows = append(rows, []string{fmt.Sprint(p.Index), fmt.Sprint(p.StartLBA), ui.SI(int64(p.Sectors()) * ss), trunc(p.TypeName, 34), fsn, ui.Raw(p.Name), strings.TrimSpace(flags)})
	}
	if len(rows) > 0 {
		ui.Table(os.Stdout, []string{"Nr", "Start-LBA", "Größe", "Typ", "Dateisystem", "Name", "Flags"}, rows)
	} else {
		ui.Println("  (keine Partitionen)")
	}
	for _, f := range freeIf(t) {
		if sz := int64(f[1]-f[0]+1) * ss; sz >= 16<<20 {
			ui.Printf("  %s LBA %d–%d: %s\n", ui.Dim("frei"), f[0], f[1], ui.SI(sz))
		}
	}
	for _, p := range t.Problems {
		ui.Warn("%s", p)
	}
}

func printCaps(c *sanitize.Caps) {
	ui.Header(ui.Tf("Hardware-Löschverfahren (%s)", c.Protocol))
	var rows [][]string
	for _, o := range c.Options {
		st := ui.Green("verfügbar")
		if !o.Available {
			st = ui.Dim("nicht unterstützt")
		} else if o.Blocked != "" {
			st = ui.Yellow("blockiert")
		}
		rows = append(rows, []string{o.ID, o.Name, o.NIST, st})
	}
	ui.Table(os.Stdout, []string{"ID", "Verfahren", "NIST 800-88", "Status"}, rows)
	for _, o := range c.Options {
		if o.Available && o.Blocked != "" {
			ui.Warn("%s: %s", o.Name, o.Blocked)
			break
		}
	}
	if c.Recommend != "" {
		ui.Info("Empfohlen: %s", c.Recommend)
	}
	if c.HPA != nil {
		hpa, dco := c.HPA.Describe()
		if hpa != "" {
			ui.Printf("  HPA: %s\n", hpa)
		}
		if dco != "" {
			ui.Printf("  DCO: %s\n", dco)
		}
	}
	if c.Identify != nil {
		s := c.Identify.Security
		ui.Printf("  ATA-Security: unterstützt=%s aktiv=%s gesperrt=%s frozen=%s\n", jaNein(s.Supported), jaNein(s.Enabled), jaNein(s.Locked), jaNein(s.Frozen))
	}
}

func cmdSmart(args []string) error {
	c := find("smart")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	test := fs.String("test", "", "Selbsttest starten: short, long, conveyance, abort")
	showLog := fs.Bool("log", false, "Selbsttest-Protokoll anzeigen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	adminHint()
	d, err := disk.Open(pos[0], disk.OpenOptions{Write: *test != ""})
	if err != nil {
		d, err = openRead(pos[0], false)
		if err != nil {
			return err
		}
	}
	defer d.Close()
	if *test != "" {
		return smartTest(d, *test)
	}
	r, err := smart.Read(d)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(r)
		return nil
	}
	printSmart(r)
	if *showLog {
		printSelfTestLog(d, r)
	}
	return nil
}

func printSmart(r *smart.Report) {
	ui.Header(fmt.Sprintf("Gesundheit: %s  (%s)", r.Model, r.Protocol))
	pct := ""
	if r.HealthPct >= 0 {
		pct = fmt.Sprintf(" (%d %%)", r.HealthPct)
	}
	ui.Printf("  Zustand:           %s%s\n", colorHealth(r.Health), pct)
	ui.Printf("  Seriennummer:      %s\n  Firmware:          %s\n", r.Serial, r.Firmware)
	if r.Family != "" {
		ui.Printf("  Modellfamilie:     %s\n", r.Family)
	}
	if r.Bridge != "" {
		ui.Printf("  USB-Gehäuse:       %s\n", r.Bridge)
	}
	if r.TemperatureC >= 0 {
		ui.Printf("  Temperatur:        %d °C\n", r.TemperatureC)
	}
	if r.PowerOnHours > 0 {
		ui.Printf("  Betriebsstunden:   %d h (%.1f Jahre)\n", r.PowerOnHours, float64(r.PowerOnHours)/8766)
	}
	if r.PowerCycles > 0 {
		ui.Printf("  Einschaltvorgänge: %d\n", r.PowerCycles)
	}
	if r.BytesWritten > 0 {
		ui.Printf("  Geschrieben:       %s\n", ui.SI(r.BytesWritten))
	}
	if r.BytesRead > 0 {
		ui.Printf("  Gelesen:           %s\n", ui.SI(r.BytesRead))
	}
	for _, why := range r.Reasons {
		ui.Warn("%s", why)
	}
	if r.Note != "" {
		ui.Info("%s", r.Note)
	}
	if n := r.NVMe; n != nil {
		ui.Printf("  Kritische Warnung: 0x%02X\n  Reserve:           %d %% (Schwelle %d %%)\n  Abnutzung:         %d %%\n  Medienfehler:      %s\n  Unsichere Abschaltungen: %s\n",
			n.CriticalWarning, n.AvailableSpare, n.SpareThreshold, n.PercentageUsed, n.MediaErrors, n.UnsafeShutdowns)
	}
	if len(r.NVMeErrors) > 0 {
		var rows [][]string
		for i, e := range r.NVMeErrors {
			if i == 16 {
				break
			}
			art := ui.T("Verwaltung")
			if e.Queue != 0 {
				art = ui.T("Lesen/Schreiben")
			}
			lba := "–"
			if e.Media && e.LBA != 0 && e.LBA != ^uint64(0) {
				lba = fmt.Sprint(e.LBA)
			}
			rows = append(rows, []string{fmt.Sprint(e.Count), art, ui.T(e.Text), lba})
		}
		ui.Println()
		ui.Printf("  %s\n", ui.Tf("Fehlerprotokoll (Einträge: %d, neueste zuerst):", len(r.NVMeErrors)))
		ui.Table(os.Stdout, []string{"Nr.", "Befehl", "Fehler", "Block"}, rows)
		ui.Info("Einträge zu Verwaltungsbefehlen („ungültiges Feld“) entstehen oft durch Abfragen des Systems und sind harmlos.")
	}
	if len(r.Attrs) > 0 {
		var rows [][]string
		for _, a := range r.Attrs {
			st := a.Status
			switch st {
			case "FEHLER":
				st = ui.Red(st)
			case "WARNUNG":
				st = ui.Yellow(st)
			default:
				st = ui.Green(st)
			}
			rows = append(rows, []string{fmt.Sprintf("%3d", a.ID), trunc(a.Name, 38), fmt.Sprint(a.Current), fmt.Sprint(a.Worst), fmt.Sprint(a.Threshold), a.RawText, st})
		}
		ui.Println()
		ui.Table(os.Stdout, []string{"ID", "Attribut", "Akt.", "Schl.", "Schw.", "Rohwert", "Status"}, rows)
	}
}

func smartTest(d disk.Device, t string) error {
	if c, err := ata.NVMeIdentifyController(d); err == nil {
		if !c.SelfTest {
			return fmt.Errorf("Controller unterstützt keine Selbsttests")
		}
		code := map[string]int{"short": 1, "kurz": 1, "long": 2, "lang": 2, "abort": 0xF}[t]
		if code == 0 {
			return fmt.Errorf("unbekannter Test %q", t)
		}
		if err := ata.NVMeSelfTest(d, code); err != nil {
			return err
		}
		ui.OK("NVMe-Selbsttest gestartet. Ergebnis später mit: fpt smart %s --log", d.Path())
		return nil
	}
	sub := map[string]byte{"short": 1, "kurz": 1, "long": 2, "lang": 2, "conveyance": 3, "abort": 127}[t]
	if sub == 0 {
		return fmt.Errorf("unbekannter Test %q", t)
	}
	if err := ata.SMARTSelfTest(d, sub); err != nil {
		return err
	}
	ui.OK("SMART-Selbsttest gestartet (Laufwerk bleibt nutzbar). Ergebnis später mit: fpt smart %s --log", d.Path())
	return nil
}

func printSelfTestLog(d disk.Device, r *smart.Report) {
	ui.Header("Selbsttest-Protokoll")
	if r.Protocol == "NVMe" && r.Bridge != "" {
		ui.Info("Selbsttests lassen sich über das USB-Gehäuse (%s) nicht starten oder auslesen – dafür die SSD direkt einbauen.", r.Bridge)
		return
	}
	if r.Protocol == "NVMe" {
		cur, compl, res, err := ata.NVMeSelfTestLog(d)
		if err != nil {
			ui.Warn("%v", err)
			return
		}
		if cur != 0 {
			ui.Printf("  Laufender Test: %d, %d %% abgeschlossen\n", cur, compl)
		}
		for _, e := range res {
			kind := map[int]string{1: "kurz", 2: "erweitert", 0xE: "herstellerspez."}[e.Code]
			ui.Printf("  %-10s %-28s bei %d h\n", kind, e.Result, e.PowerOnHrs)
		}
		return
	}
	b, err := ata.SMARTReadLog(d, 0x06, 1)
	if err != nil {
		ui.Warn("%v", err)
		return
	}
	names := map[byte]string{0: "ohne Fehler", 1: "abgebrochen (Host)", 2: "unterbrochen (Reset)", 3: "fataler Fehler", 4: "Fehler (unbekannt)",
		5: "Fehler (elektrisch)", 6: "Fehler (Servo/Suche)", 7: "Fehler (Lesen)", 8: "Fehler (Handhabung)", 15: "läuft"}
	for i := 0; i < 21; i++ {
		e := b[2+24*i:]
		if e[0] == 0 && e[1] == 0 {
			continue
		}
		kind := map[byte]string{1: "kurz", 2: "erweitert", 3: "Transport", 129: "kurz (captive)", 130: "erweitert (captive)"}[e[0]]
		st := e[1] >> 4
		hours := uint16(e[2]) | uint16(e[3])<<8
		lba := uint32(e[5]) | uint32(e[6])<<8 | uint32(e[7])<<16 | uint32(e[8])<<24
		extra := ""
		if st >= 3 && st <= 8 {
			extra = fmt.Sprintf(" (erster Fehler bei LBA %d)", lba)
		}
		ui.Printf("  %-12s %-24s bei %d h%s\n", kind, names[st], hours, extra)
	}
}

func cmdVendor(args []string) error {
	c := find("vendor")
	fs := flags(c)
	asJSON := fs.Bool("json", false, "JSON-Ausgabe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	r := vendor.Inspect(d, disk.InfoFor(pos[0]))
	if *asJSON {
		printJSON(r)
		return nil
	}
	ui.Header("Hersteller & Firmware")
	ui.Printf("  Modell:       %s\n  Seriennummer: %s\n  Firmware:     %s\n  Protokoll:    %s\n", r.Model, r.Serial, r.Firmware, r.Protocol)
	if len(r.FwSlots) > 0 {
		for i, s := range r.FwSlots {
			act := ""
			if i+1 == r.ActiveSlot {
				act = ui.Green(" (aktiv)")
			}
			if s == "" {
				s = "-"
			}
			ui.Printf("  Slot %d:       %s%s\n", i+1, s, act)
		}
	}
	ui.Printf("  Firmware-Update: %s\n", r.FwUpdate)
	if v := r.Vendor; v != nil {
		ui.Printf("  Hersteller:   %s\n  Hersteller-Tool: %s\n", ui.Bold(v.Name), v.Tool)
		if v.URL != "" {
			ui.Printf("  Download:     %s\n", v.URL)
		}
		if v.Notes != "" {
			ui.Printf("  Hinweis:      %s\n", v.Notes)
		}
	} else {
		ui.Println("  Hersteller:   nicht erkannt")
	}
	ui.Printf("  fpt kann selbst: %s\n", strings.Join(r.Capabilities, ", "))
	return nil
}

func cmdFirmware(args []string) error {
	c := find("firmware")
	fs := flags(c)
	file := fs.String("file", "", "Firmware-Image des Herstellers")
	slot := fs.Int("slot", 0, "NVMe-Firmware-Slot (0 = automatisch)")
	activate := fs.Bool("activate", false, "NVMe: sofort aktivieren (sonst beim nächsten Neustart)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("--file fehlt")
	}
	img, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	d, inf, err := openForWrite(pos[0], true, false)
	if err != nil {
		return err
	}
	defer d.Close()
	ui.Warn("Firmware-Updates können ein Laufwerk unbrauchbar machen, wenn Image oder Modell nicht passen.")
	ui.Warn("Nur offizielle Images des Herstellers für genau dieses Modell verwenden. Daten vorher sichern!")
	ui.Printf("  Ziel: %s\n", describe(inf))
	if !ui.ConfirmRisky("UPDATE", "Firmware-Update auf %s", inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	t0 := time.Now()
	if err := vendor.UpdateFirmware(d, img, *slot, *activate); err != nil {
		return err
	}
	ui.OK("Firmware übertragen (%s, %s). Laufwerk bzw. Rechner neu starten, um sie zu aktivieren.", ui.SI(int64(len(img))), ui.Duration(time.Since(t0)))
	return nil
}

func cmdHex(args []string) error {
	c := find("hex")
	fs := flags(c)
	offS := fs.String("offset", "0", "Byte-Offset (z. B. 0, 0x200, 1M)")
	lba := fs.Int64("lba", -1, "Sektor statt Byte-Offset")
	lenS := fs.String("length", "512", "Länge")
	writeHex := fs.String("write", "", "Bytes schreiben (Hex, z. B. 55AA) – Low-Level-Editor")
	at := fs.String("at", "", "Offset für --write")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	off, err := ui.ParseSize(*offS)
	if err != nil {
		return err
	}
	n, err := ui.ParseSize(*lenS)
	if err != nil {
		return err
	}
	if *writeHex != "" {
		return hexWrite(pos[0], *writeHex, *at)
	}
	d, err := openRead(pos[0], false)
	if err != nil {
		return err
	}
	defer d.Close()
	if *lba >= 0 {
		off = *lba * int64(d.SectorSize())
	}
	b, err := disk.ReadSectors(d, off, int(n))
	if err != nil {
		return err
	}
	hexDump(b, off)
	if inf := fsx.ParseBoot(b); inf != nil && len(b) >= 512 {
		ui.Info("Erkannt: %s-Bootsektor", inf.Type)
	}
	return nil
}

func hexDump(b []byte, base int64) {
	for i := 0; i < len(b); i += 16 {
		end := i + 16
		if end > len(b) {
			end = len(b)
		}
		var hx, asc strings.Builder
		for j := i; j < i+16; j++ {
			if j < end {
				hx.WriteString(fmt.Sprintf("%02X ", b[j]))
				c := b[j]
				if c < 32 || c > 126 {
					c = '.'
				}
				asc.WriteByte(c)
			} else {
				hx.WriteString("   ")
			}
			if j == i+7 {
				hx.WriteString(" ")
			}
		}
		ui.Printf("%s  %s %s\n", ui.Cyan(fmt.Sprintf("%010X", base+int64(i))), hx.String(), ui.Dim("|"+asc.String()+"|"))
	}
}

func hexWrite(path, hx, at string) error {
	hx = strings.ReplaceAll(strings.ReplaceAll(hx, " ", ""), ":", "")
	if len(hx)%2 != 0 || at == "" {
		return fmt.Errorf("--write braucht gerade Anzahl Hex-Ziffern und --at")
	}
	data := make([]byte, len(hx)/2)
	for i := range data {
		if _, err := fmt.Sscanf(hx[2*i:2*i+2], "%02X", &data[i]); err != nil {
			return fmt.Errorf("ungültige Hex-Ziffern")
		}
	}
	off, err := ui.ParseSize(at)
	if err != nil {
		return err
	}
	d, inf, err := openForWrite(path, false, false)
	if err != nil {
		return err
	}
	defer d.Close()
	old, err := disk.ReadSectors(d, off, len(data))
	if err != nil {
		return err
	}
	ui.Println("Vorher:")
	hexDump(old, off)
	ui.Println("Nachher:")
	hexDump(data, off)
	if !ui.ConfirmRisky("SCHREIBEN", "Bytes ändern: %d, ab Offset %d auf %s", len(data), off, inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	if err := disk.WriteSectors(d, off, data); err != nil {
		return err
	}
	ui.OK("geschrieben")
	return d.Sync()
}

func freeIf(t *part.Table) [][2]uint64 {
	if t.Kind != "gpt" && t.Kind != "mbr" {
		return nil
	}
	return t.FreeRegions()
}
