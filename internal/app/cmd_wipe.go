package app

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/config"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fleet"
	"github.com/flexit01/festplatten/internal/inventory"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/tsa"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

func init() {
	register(&command{name: "wipe", aliases: []string{"loeschen", "löschen", "erase"}, group: "Sicher löschen",
		short: "Laufwerke nach 25+ Standards überschreiben, verifizieren, Zertifikat",
		usage: "wipe GERÄT [GERÄT ...] [--method auto|dod-3|…] [--plan] [--verify last|all|sample:10|none] [--parallel] [--remove-hpa] [--sanitize-first] [--flash-passes] [--quick] [--cert-dir DIR] [--operator NAME] [--customer K] [--asset NR] [--list-methods]\n" +
			"       --method auto (Standard): passend zur Laufwerksart – Festplatte überschreiben; SSD/NVMe/Hybridplatte per Firmware\n" +
			"       löschen (inkl. Reservebereiche) mit Markerkontrolle, sonst einmal überschreiben + TRIM; USB-Stick/Karte einmal\n" +
			"       überschreiben, vollständig prüfen, TRIM. --plan zeigt das Vorgehen, ohne etwas zu ändern.",
		run: cmdWipe})
	register(&command{name: "sanitize", aliases: []string{"secure-erase"}, group: "Sicher löschen",
		short: "Firmware-Löschbefehle: ATA Secure Erase, NVMe/ATA/SCSI Sanitize, Crypto Erase",
		usage: "sanitize GERÄT [--method auto|ID] [--info] [--unfreeze] [--password PW] [--passes N] [--cert-dir DIR]", run: cmdSanitize})
	register(&command{name: "hpa", group: "Sicher löschen", short: "Versteckte Bereiche (HPA/DCO) prüfen und entfernen",
		usage: "hpa GERÄT [--remove] [--volatile] [--dco-restore]", run: cmdHPA})
	register(&command{name: "shred", aliases: []string{"datei-loeschen"}, group: "Sicher löschen", short: "Dateien/Ordner sicher löschen (inkl. Namen und Slack)",
		usage: "shred DATEI|ORDNER ... [--method zero] [--verify] [--cert-dir DIR]", run: cmdShred})
	register(&command{name: "wipe-free", aliases: []string{"freespace"}, group: "Sicher löschen", short: "Freien Speicher überschreiben (Reste gelöschter Dateien)",
		usage: "wipe-free ORDNER [--random] [--passes N] [--cert-dir DIR]", run: cmdWipeFree})
	register(&command{name: "cert", aliases: []string{"zertifikat"}, group: "Sicher löschen", short: "Zertifikate prüfen (verify), ganze Prüfkette prüfen (chain), auf USB-Stick sichern (save), Etiketten mit QR-Code drucken (label), Liste als CSV/JSON (export), Zeitstempel nach RFC 3161 (timestamp), Signaturschlüssel anzeigen (key)",
		usage: "cert verify DATEI.json [--pubkey HEX] [--tsa-ca STAMM.pem] | cert chain ORDNER [--pubkey HEX] | cert save ZIEL [--dir ZERTIFIKATSORDNER] | cert label DATEI.json … [--out etiketten.html] [--format a4|62x29] | cert timestamp DATEI.json … --tsa URL | cert key\n" +
			"       cert export ORDNER|DATEI.json … [--out zertifikate.csv|zertifikate.json|-]: Liste für Excel, Inventar- und Ticketsysteme\n" +
			"       (Inventarnr., Seriennr., Ergebnis, Stufe nach NIST 800-88, Signatur geprüft). cert report ORDNER: Sammelbericht (PDF).\n" +
			"       cert timestamp: Zeitstempel nach RFC 3161 von einem Zeitstempeldienst (nur der SHA-256 wird gesendet), abgelegt als DATEI.tsr.\n" +
			"       cert save ZIEL: ZIEL ist ein Ordner (z. B. E:\\ oder /Volumes/STICK) oder unter Linux/im Live-System ein USB-Stick\n" +
			"       (/dev/sdc), der kurz eingehängt wird. Jede Datei wird nach dem Kopieren geprüft, danach die Prüfkette.", run: cmdCert})
}

type certMeta struct {
	dir, operator, org, customer, asset, notes string
	report                                     string // Zentrale (fpts://…), an die Zertifikate gemeldet werden
	computer, label                            bool   // Rechner-Inventar ins Zertifikat, Etikett erzeugen
	logo                                       string // eingebettetes Firmenlogo (data-URI)
	tsa                                        string // Zeitstempeldienst (RFC 3161), "" = keiner
}

func certFlags(fs interface {
	String(string, string, string) *string
	Bool(string, bool, string) *bool
}) func() certMeta {
	cfg := config.Load()
	def := func(env, c string) string {
		if v := os.Getenv(env); v != "" {
			return v
		}
		return c
	}
	certDirDef := cfg.CertDir
	if certDirDef == "" {
		certDirDef = "zertifikate"
	}
	dir := fs.String("cert-dir", certDirDef, "Ordner für Zertifikate (leer = keine)")
	noCert := fs.Bool("no-cert", false, "kein Zertifikat erstellen (sonst entsteht bei jedem Auftrag eines)")
	op := fs.String("operator", def("FPT_OPERATOR", cfg.Operator), "Bearbeiter (Zertifikat)")
	org := fs.String("org", def("FPT_ORG", cfg.Organization), "Organisation (Zertifikat)")
	cust := fs.String("customer", "", "Kunde/Auftrag (Zertifikat)")
	asset := fs.String("asset", "", "Inventarnummer (Zertifikat)")
	notes := fs.String("notes", "", "Bemerkungen (Zertifikat)")
	report := fs.String("report", def("FPT_REPORT", cfg.Report), "Zertifikat an die Zentrale melden (fpts://HOST:PORT/TOKEN?fp=…, zeigt „fpt fleet server“ an)")
	comp := fs.Bool("computer", false, "Rechnerdaten (Hersteller, Modell, Seriennummer, CPU, RAM, Akku) ins Zertifikat – wenn das Laufwerk in diesem Rechner eingebaut ist")
	label := fs.Bool("label", false, "Etikett mit QR-Code zum Ausdrucken neben das Zertifikat legen")
	tsaURL := fs.String("tsa", def("FPT_TSA", cfg.TSA), "Zeitstempeldienst nach RFC 3161 (URL) – bestätigt den Zeitpunkt des Zertifikats; gesendet wird nur dessen SHA-256")
	return func() certMeta {
		d := *dir
		if *noCert {
			d = "" // ausdrücklich abgeschaltet
		}
		return certMeta{d, *op, *org, *cust, *asset, *notes, *report, *comp, *label, cfg.LogoDataURI, *tsaURL}
	}
}

func (m certMeta) fill(p *cert.Payload) {
	p.Operator, p.Organization, p.Customer, p.AssetTag, p.Notes = m.operator, m.org, m.customer, m.asset, m.notes
	p.Logo = m.logo
	if m.computer && p.Computer == nil {
		p.Computer = inventory.Collect()
	}
}

func deviceSection(d disk.Device, inf *disk.Info) *cert.DeviceSection {
	s := &cert.DeviceSection{Path: inf.Path, Model: inf.Model, Serial: inf.Serial, Firmware: inf.Firmware, Size: d.Size(),
		SectorSize: d.SectorSize(), Transport: inf.Transport, MediaType: inf.MediaType()}
	if !d.IsFile() {
		isATA := false
		if id, err := ata.IdentifyATA(d); err == nil {
			isATA = true
			s.Model, s.Serial, s.Firmware = id.Model, id.Serial, id.Firmware
			h := sanitize.CheckHPA(d, id)
			s.HPA, s.DCO = h.Describe()
			if h.NativeSectors > 0 {
				s.NativeCapacity = int64(h.NativeSectors) * int64(id.LogicalSector)
			}
		} else if c, err := ata.NVMeIdentifyController(d); err == nil {
			s.Model, s.Serial, s.Firmware = c.Model, c.Serial, c.Firmware
		}
		// HPA/DCO lückenlos ausweisen: auch wenn es keine gibt bzw. nicht zutrifft.
		if s.HPA == "" {
			if isATA {
				s.HPA = ui.N("nicht vorhanden")
			} else {
				s.HPA = ui.N("entfällt (kein ATA/SATA-Laufwerk)")
			}
		}
		if s.DCO == "" {
			if isATA {
				s.DCO = ui.N("nicht verändert")
			} else {
				s.DCO = ui.N("entfällt (kein ATA/SATA-Laufwerk)")
			}
		}
		if snap := smartSnapshot(d); snap != nil {
			s.SmartBefore = snap
			s.SmartHealth = snap.Health
			s.PowerOnHours = snap.PowerOnHours
		}
	}
	return s
}

// smartSnapshot liest die aktuellen SMART-Werte als Momentaufnahme (oder nil).
func smartSnapshot(d disk.Device) *cert.SmartSnapshot {
	r, err := smart.Read(d)
	if err != nil {
		return nil
	}
	return &cert.SmartSnapshot{Health: r.Health, HealthPct: r.HealthPct, PowerOnHours: r.PowerOnHours,
		Reallocated: r.Reallocated, Pending: r.Pending, TemperatureC: r.TemperatureC}
}

// smartAfter liest SMART nach der Löschung und ergänzt das Zertifikat um einen
// Vorher/Nachher-Vergleich. Neue defekte Sektoren während des Vorgangs werden
// so sichtbar; dasselbe Gerät (Betriebsstunden steigen monoton) wird belegt.
func smartAfter(p *cert.Payload, d disk.Device) []cert.KV {
	if p.Device == nil || p.Device.SmartBefore == nil {
		return nil
	}
	after := smartSnapshot(d)
	if after == nil {
		return []cert.KV{{K: ui.N("SMART nachher"), V: ui.N("nach der Löschung nicht lesbar (Gerät ggf. neu anzuschließen)")}}
	}
	p.Device.SmartAfter = after
	b := p.Device.SmartBefore
	var kv []cert.KV
	kv = append(kv, cert.KV{K: ui.N("SMART (vorher → nachher)"), V: fmt.Sprintf(ui.N("%s → %s"), b.Health, after.Health)})
	dRe := after.Reallocated - b.Reallocated
	dPe := after.Pending - b.Pending
	if dRe != 0 || dPe != 0 {
		kv = append(kv, cert.KV{K: ui.N("Neue defekte Sektoren während der Löschung"),
			V: fmt.Sprintf("neu zugewiesen: %+d, schwebend: %+d", dRe, dPe)})
	} else {
		kv = append(kv, cert.KV{K: ui.N("Defekte Sektoren"), V: ui.N("keine Veränderung während der Löschung")})
	}
	return kv
}

// confidenceKV beschreibt die statistische Konfidenz der Stichprobenkontrolle:
// Bei checked gleichverteilten Stichproben ohne Fund ist mit 99 % Sicherheit
// höchstens ein Anteil f des Datenträgers nicht gelöscht. Nur sinnvoll, wenn
// alle Stichproben verändert waren (unchanged == 0).
func confidenceKV(checked, unchanged int, size int64) *cert.KV {
	if checked <= 0 || unchanged != 0 {
		return nil
	}
	f := sanitize.CoverageConfidence(checked, 0.99)
	v := fmt.Sprintf("99 %% sicher, dass höchstens %.2f %% des Datenträgers nicht gelöscht wurden", f*100)
	if size > 0 {
		v += " (≈ " + ui.SI(int64(f*float64(size))) + ")"
	}
	v += fmt.Sprintf(" – %d Stichproben, 0 mit Restdaten", checked)
	return &cert.KV{K: ui.N("Statistische Konfidenz"), V: v}
}

func writeCert(m certMeta, p *cert.Payload) {
	if m.dir == "" {
		return
	}
	m.fill(p)
	if c := p.Compliance; c != nil && p.Result != "ERFOLGREICH" && p.Result != "TEILWEISE" && c.Level != "" {
		// Eine nicht gelungene Löschung erreicht keine Stufe – das Zertifikat behauptet keine. („TEILWEISE“ bei
		// clean: gelöscht und geprüft, nur die Neuanlage fehlte – die Stufe der Löschung gilt.)
		c.Level, c.Note = "", strings.TrimSuffix("Ergebnis „"+p.Result+"“ – keine Stufe erreicht; "+c.Note, "; ")
	}
	files, err := cert.WriteChained(m.dir, p)
	if err != nil {
		ui.Err("Zertifikat: %v", err)
		if len(files) == 0 {
			return
		}
	}
	ui.OK("Zertifikat: %s", strings.Join(files, ", "))
	if m.tsa != "" {
		for _, f := range files {
			if strings.HasSuffix(f, ".json") {
				if _, inf, err := timestampCert(f, m.tsa); err != nil {
					ui.Warn("Zeitstempel nicht erhalten (Zertifikat bleibt gültig, später: fpt cert timestamp %s --tsa URL): %v", f, err)
				} else {
					ui.OK("Zeitstempel (RFC 3161): %s UTC von %s", inf.Time.Format("02.01.2006 15:04:05"), inf.Signer)
				}
			}
		}
	}
	if runningLive() && m.report == "" {
		ui.Warn("Live-System: Das Zertifikat liegt nur im Arbeitsspeicher und ist nach dem Ausschalten weg – jetzt mit Menüpunkt 24 bzw. „fpt cert save GERÄT“ auf einen zweiten USB-Stick sichern.")
	}
	if m.label {
		lp := filepath.Join(m.dir, "fpt-etikett-"+p.CertificateID+".html")
		if err := writeOutput(lp, []byte(cert.RenderLabels([]*cert.Payload{p}, labelFormat())), 0o644); err == nil {
			ui.OK("Etikett: %s", lp)
		}
	}
	for _, f := range files {
		if strings.HasSuffix(f, ".json") {
			caseFile("Zertifikat ("+p.Result+"): "+filepath.Base(f), f, map[string]string{"art": p.Kind, "ergebnis": p.Result})
			if m.report != "" {
				b, _ := os.ReadFile(f)
				if err := fleet.Upload(m.report, b); err != nil {
					ui.Warn("Meldung an die Zentrale fehlgeschlagen (Zertifikat liegt lokal vor): %v", err)
				} else {
					ui.OK("Zertifikat an die Zentrale gemeldet")
				}
			}
		}
	}
}

func parseVerify(s string) (wipe.VerifyMode, float64, error) {
	switch {
	case s == "" || s == "last" || s == "letzter":
		return wipe.VerifyLast, 0, nil
	case s == "all" || s == "alle":
		return wipe.VerifyAll, 0, nil
	case s == "none" || s == "keine":
		return wipe.VerifyNone, 0, nil
	case strings.HasPrefix(s, "sample"):
		pct := 10.0
		if i := strings.Index(s, ":"); i >= 0 {
			if _, err := fmt.Sscanf(s[i+1:], "%f", &pct); err != nil {
				return "", 0, fmt.Errorf("ungültige Stichprobe %q", s)
			}
		}
		return wipe.VerifySample, pct, nil
	}
	return "", 0, fmt.Errorf("unbekannte Verifikation %q (last, all, sample:PROZENT, none)", s)
}

func printMethods() {
	var rows [][]string
	for _, id := range wipe.MethodIDs() {
		m := wipe.Methods[id]
		rows = append(rows, []string{id, m.Name, fmt.Sprint(len(m.Passes)), m.Description})
	}
	ui.Table(os.Stdout, []string{"ID", "Verfahren", "Durchg.", "Beschreibung"}, rows)
	ui.Println("\nEigene Folge: --method custom:00,FF,R,C  (Hex-Muster, R=Zufall, C=Komplement)")
	ui.Println("Hardware-Verfahren (SSD/NVMe, NIST 'Purge'): fpt sanitize GERÄT --info")
}

func cmdWipe(args []string) error {
	c := find("wipe")
	fs := flags(c)
	method := fs.String("method", "auto", "Löschverfahren: auto (passend zur Laufwerksart) oder eines aus --list-methods")
	planOnly := fs.Bool("plan", false, "nur anzeigen, wie jedes Laufwerk gelöscht würde (ändert nichts)")
	flashPasses := fs.Bool("flash-passes", false, "Mehrfachdurchgänge auf Flash-Speicher (SSD, Stick) ausdrücklich erlauben")
	verify := fs.String("verify", "last", "Verifikation: last, all, sample:PROZENT, none")
	parallel := fs.Bool("parallel", false, "mehrere Laufwerke gleichzeitig löschen")
	removeHPA := fs.Bool("remove-hpa", false, "versteckte HPA vor dem Löschen entfernen (empfohlen)")
	sanFirst := fs.Bool("sanitize-first", false, "zuerst Hardware-Sanitize (SSD), dann überschreiben + verifizieren")
	quick := fs.Bool("quick", false, "nur Partitionstabellen und Signaturen löschen (Sekunden, nicht sicher)")
	list := fs.Bool("list-methods", false, "verfügbare Verfahren anzeigen")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben (nur von Live-Medium sinnvoll)")
	resume := fs.Bool("resume", true, "unterbrochene Vorgänge fortsetzen (Statusdatei im Zertifikatsordner)")
	chunk := fs.String("block", "4M", "Blockgröße")
	rangeS := fs.String("range", "", "nur Bereich START:ENDE löschen (Bytes, z. B. 0:10G)")
	partWipe := fs.Int("part", 0, "nur diese Partition löschen (Teillöschung), Rest bleibt erhalten")
	proof := fs.Bool("proof", false, "nach dem Löschen eine Gegenprobe (Carving) durchführen und ins Zertifikat schreiben")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *list {
		printMethods()
		return nil
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	auto := *method == "auto" || *method == "automatisch"
	var m wipe.Method
	if !auto {
		if m, err = wipe.Get(*method); err != nil {
			return err
		}
	}
	vm, pct, err := parseVerify(*verify)
	if err != nil {
		return err
	}
	cs, err := ui.ParseSize(*chunk)
	if err != nil {
		return err
	}
	var rStart, rEnd int64
	if *rangeS != "" {
		parts := strings.SplitN(*rangeS, ":", 2)
		if len(parts) != 2 {
			return fmt.Errorf("--range erwartet START:ENDE")
		}
		if rStart, err = ui.ParseSize(parts[0]); err != nil {
			return err
		}
		if rEnd, err = ui.ParseSize(parts[1]); err != nil {
			return err
		}
		if rStart < 0 || rEnd <= rStart {
			return fmt.Errorf("--range %s: leerer oder umgekehrter Bereich – START muss kleiner als ENDE sein", *rangeS)
		}
	}
	// Wer einen Bereich verlangt, bekommt IMMER eine Teillöschung – auch wenn der Bereich zufällig das ganze
	// Laufwerk umfasst. Geräteweite Verfahren gibt es nur ohne --range/--part.
	explicitRange := *rangeS != "" || *partWipe > 0
	// --part N: nur diese Partition löschen (Teillöschung) – auf Byte-Bereich abbilden
	if *partWipe > 0 {
		if len(pos) != 1 {
			return fmt.Errorf("--part NR nur mit genau einem Laufwerk")
		}
		rs, re, err := partitionRange(pos[0], *partWipe)
		if err != nil {
			return err
		}
		rStart, rEnd = rs, re
		ui.Info("Teillöschung: nur Partition %d (Byte %d–%d, %s)", *partWipe, rStart, rEnd, ui.SI(rEnd-rStart))
	}
	if explicitRange && *quick {
		return fmt.Errorf("--quick löscht Signaturen aller Partitionen und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	}
	if explicitRange && *removeHPA {
		return fmt.Errorf("--remove-hpa ändert das ganze Laufwerk und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	}
	if explicitRange && *sanFirst {
		return fmt.Errorf("--sanitize-first löscht das ganze Laufwerk und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	}
	// buildPlan erstellt den Löschplan – IMMER an den verlangten Bereich gebunden, damit Vorschau und
	// Ausführung übereinstimmen und eine Teillöschung nie geräteweite Verfahren auslöst.
	buildPlan := func(d disk.Device, inf *disk.Info) *wipePlan {
		var pl *wipePlan
		if auto {
			pl = makeAutoPlan(d, inf, vm)
		} else {
			pl = manualPlan(d, inf, m, vm, *sanFirst, *removeHPA)
		}
		if explicitRange {
			pl = pl.restrictToRange(rStart, rEnd)
		}
		return pl
	}
	cm := getCert()
	adminHint()
	// Ziele prüfen
	type target struct {
		path string
		inf  *disk.Info
	}
	var targets []target
	var estLo, estHi time.Duration // geschätzte Gesamtdauer
	ui.Header("Zu löschende Ziele")
	for _, p := range pos {
		var inf *disk.Info
		var err error
		if simEnabled(p) { // simuliertes Laufwerk (Tests, Trockenlauf)
			_, inf = openSim(p)
		} else if inf, err = checkWritable(p, *forceSys); err != nil {
			return err
		}
		if explicitRange && rEnd > inf.Size {
			return fmt.Errorf("%s: Bereich endet bei Byte %d, das Laufwerk hat nur %d Byte – Bereich prüfen", inf.Path, rEnd, inf.Size)
		}
		targets = append(targets, target{inf.Path, inf})
		ui.Println("  " + describe(inf))
		if len(inf.Mounts) > 0 {
			ui.Warn("    eingehängt: %s (wird ausgehängt)", strings.Join(inf.Mounts, ", "))
		}
		if *quick {
			continue
		}
		if pd, err := openRead(inf.Path, false); err == nil {
			pl := buildPlan(pd, inf)
			es, ee := int64(0), inf.Size
			if explicitRange {
				es, ee = rStart, rEnd
			}
			rate := 0.0
			if dd, err := openRead(inf.Path, true); err == nil && !simEnabled(inf.Path) { // am Systemcache vorbei messen
				rate = measureReadRate(dd, es, ee)
				dd.Close()
			}
			if rate == 0 {
				rate = measureReadRate(pd, es, ee)
			}
			pd.Close()
			ui.Printf("    Laufwerksart: %s\n    Vorgehen:     %s\n", pl.Class.Name, pl.describe())
			if pl.Fallback != nil {
				ui.Printf("    falls nicht möglich: %s\n", pl.Fallback.describe())
			}
			if rate > 0 {
				est := estimateWipe(pl, ee-es, rate, pct)
				if t := est.text(rate); t != "" {
					ui.Printf("    %s %s\n", ui.T("Geschätzte Dauer:"), t)
					if *parallel { // gleichzeitig: das langsamste Laufwerk bestimmt die Dauer
						if est.Min > estLo {
							estLo = est.Min
						}
						if est.Max > estHi {
							estHi = est.Max
						}
					} else {
						estLo, estHi = estLo+est.Min, estHi+est.Max
					}
				}
			}
			for _, n := range pl.Notes {
				ui.Info("    %s", n)
			}
			if msg, warn := flashWear(pl, inf.Size); warn {
				ui.Warn("    %s", msg)
				if !*flashPasses && !*planOnly {
					if ui.AssumeYes || !ui.Confirm("Trotzdem alle Durchgänge schreiben?") {
						return fmt.Errorf("abgebrochen – für Flash-Speicher --method auto verwenden oder Mehrfachdurchgänge mit --flash-passes ausdrücklich erlauben")
					}
				}
			}
		}
	}
	if len(targets) > 1 && estHi > 0 {
		ui.Info("Geschätzte Gesamtdauer: %s", durationSpan(estLo, estHi))
	}
	if *planOnly {
		ui.Info("Nur Vorschau (--plan) – nichts wurde verändert.")
		return nil
	}
	if *quick {
		ui.Printf("\nModus: SCHNELL (nur Strukturen) – Daten bleiben mit Rettungswerkzeugen auffindbar!\n")
	} else if auto {
		ui.Printf("\nVerfahren: %s\n", ui.Bold("automatisch passend zur Laufwerksart"))
	} else {
		dg := "Durchgänge"
		if len(m.Passes) == 1 {
			dg = "Durchgang"
		}
		ui.Printf("\nVerfahren: %s – %d %s (%s), Verifikation: %s\n", ui.Bold(m.Name), len(m.Passes), dg, passList(m), *verify)
	}
	if !ui.ConfirmDestructive(fmt.Sprintf("%d Ziel(e) werden gelöscht", len(targets)), "LÖSCHEN") {
		return fmt.Errorf("abgebrochen")
	}
	type outcome struct {
		path string
		ok   bool
		msg  string
	}
	results := make([]outcome, len(targets))
	progs := make([]*ui.Progress, len(targets))
	names := make([]string, len(targets))
	for i, t := range targets {
		progs[i] = ui.NewProgress("Vorbereitung", 1)
		names[i] = trunc(t.inf.Name, 14)
	}
	var multi *ui.Multi
	if *parallel && len(targets) > 1 {
		multi = ui.NewMulti(names, progs)
	}
	work := func(i int) {
		t := targets[i]
		res := outcome{path: t.path}
		defer func() { results[i] = res }()
		var d disk.Device
		var err error
		if simEnabled(t.path) {
			d, _ = openSim(t.path)
		} else if d, err = disk.Open(t.path, disk.OpenOptions{Write: true, Direct: true, Exclusive: true, PrepareWrite: true}); err != nil {
			res.msg = err.Error()
			return
		}
		defer d.Close()
		// Zwischen Anzeige/Bestätigung und jetzt kann das Laufwerk getauscht worden sein (Wechselrahmen,
		// Dock, neu vergebene Gerätenamen): vor dem ersten Schreibzugriff Seriennummer und Größe vergleichen.
		if err := ensureSameDrive(t.path, d, t.inf); err != nil {
			res.msg = err.Error()
			return
		}
		dev := deviceSection(d, t.inf)
		if cm.report != "" { // Live-Ansicht der Zentrale: Fortschritt alle paar Sekunden melden
			lr := startLiveReport(cm.report, t.path, dev.Model, dev.Serial, cm.customer, progs[i])
			defer func() { lr.finish(res.ok, res.msg) }()
		}
		logf := func(f string, a ...interface{}) {
			if multi == nil {
				ui.Info("%s: %s", t.inf.Name, fmt.Sprintf(f, a...))
			}
		}
		var plan *wipePlan
		if !*quick {
			plan = buildPlan(d, t.inf)
		}
		if !d.IsFile() && (plan == nil || plan.Partial == [2]int64{}) {
			if id, err := ata.IdentifyATA(d); err == nil {
				h := sanitize.CheckHPA(d, id)
				if h.HPAActive {
					if *removeHPA || plan != nil && plan.RemoveHPA {
						if err := sanitize.RemoveHPA(d, id, h, true); err != nil {
							// Nicht still weiterlöschen: sonst bliebe der versteckte Bereich ungelöscht, obwohl
							// der Plan ihn einschließt. Abbruch vor dem ersten Schreibzugriff.
							res.msg = fmt.Sprintf("HPA (versteckter Bereich) ließ sich nicht entfernen: %v – Löschen abgebrochen, bevor etwas geschrieben wurde. Abhilfe: Laufwerk direkt per SATA anschließen (nicht über USB) und neu versuchen, oder bewusst ohne versteckten Bereich löschen mit --method zero (das Zertifikat weist die HPA dann als „AKTIV – versteckt“ aus)", err)
							logf("%s", res.msg)
							return
						} else {
							logf("HPA entfernt – volle native Kapazität wird gelöscht. Hinweis: Kernel erkennt neue Größe ggf. erst nach Neuanschluss.")
							dev.HPA = "entfernt vor dem Löschen"
						}
					} else {
						logf("WARNUNG: HPA aktiv – versteckter Bereich wird NICHT gelöscht (--remove-hpa)")
					}
				}
			}
		}
		if *quick {
			var starts []int64
			if tb, err := part.Read(d); err == nil {
				for _, p := range tb.Partitions {
					starts = append(starts, int64(p.StartLBA)*int64(tb.SectorSize))
				}
			}
			if err := wipe.QuickWipeSignatures(d, starts); err != nil {
				res.msg = err.Error()
				return
			}
			_ = disk.RereadPartitions(d)
			res.ok, res.msg = true, "Strukturen gelöscht"
			return
		}
		orig := plan
		var hw *sanitize.Result
		hwOK := false
		if plan.Hardware != "" {
			logf("Firmware-Löschung: %s (vorher Marker zur Kontrolle)", plan.HardwareN)
			hw = sanitize.RunVerified(d, plan.caps, plan.Hardware, "", 1)
			if hw.Success {
				hwOK = true
			} else {
				logf("Firmware-Löschung fehlgeschlagen: %s", hw.Error)
				if plan.Fallback != nil {
					plan = plan.Fallback
					logf("Ersatzweg: %s", plan.describe())
				}
			}
		} else if *sanFirst && !auto {
			logf("kein Hardware-Sanitize verfügbar – nur Überschreiben")
		}
		var r *wipe.Result
		if plan.Overwrite != nil && !stopped() {
			stateFile := ""
			if *resume && cm.dir != "" {
				_ = os.MkdirAll(cm.dir, 0o755)
				stateFile = fmt.Sprintf("%s/.fpt-wipe-%s.state", cm.dir, safeName(dev.Serial+"-"+t.inf.Name))
			}
			r = wipe.Run(d, wipe.Options{Method: *plan.Overwrite, Verify: plan.Verify, SamplePct: pct, ChunkSize: int(cs), Start: rStart, End: rEnd,
				StateFile: stateFile, StateKey: wipeStateKey(), Progress: progs[i], Log: logf, Stop: &Stop})
		}
		trimNote := ""
		if plan.Trim && r != nil && r.Success {
			trimNote = trimAll(d)
			logf("TRIM: %s", trimNote)
		}
		sample := ""
		if hwOK && plan.Overwrite == nil {
			if err := disk.FlushCache(d); err != nil {
				logf("Cache vor der Stichprobe nicht geleert: %v", err)
			}
			sample = sampleContent(d)
		}
		_ = disk.RereadPartitions(d)
		ok := (r != nil && r.Success) || (r == nil && hwOK)
		if r != nil && r.Error == wipe.ErrAborted.Error() || r == nil && !hwOK && stopped() {
			res.msg = wipe.ErrAborted.Error()
			return
		}
		kind := "disk-wipe"
		if r == nil {
			kind = "sanitize" // nur Firmware-Löschung
		}
		p := cert.NewPayload(kind, "Festplatten-Toolkit", fpt.Version)
		p.Device = dev
		level := orig.nist(hwOK)
		if auto {
			p.Standard = fmt.Sprintf(ui.N("fpt Automatik – %s (NIST SP 800-88 %s)"), orig.Class.Name, strings.SplitN(level, " ", 2)[0])
		} else {
			p.Standard = fmt.Sprintf(ui.N("%s (%s), NIST SP 800-88 %s"), m.Name, m.ID, strings.SplitN(level, " ", 2)[0])
		}
		// Ohne Rücklesen ist der Erfolg nicht nachgewiesen: NIST SP 800-88 verlangt eine Verifikation.
		// Das muss im Zertifikat sichtbar sein, nicht nur im Feld „Prüfmodus“.
		unverified := r != nil && plan.Verify == wipe.VerifyNone && !hwOK
		if unverified {
			p.Standard += " – OHNE Verifikation"
		}
		p.Result = "ERFOLGREICH"
		if !ok {
			p.Result = "FEHLGESCHLAGEN"
		}
		switch {
		case orig.Partial != [2]int64{}:
			p.Compliance = partialCompliance()
		case hwOK:
			p.Compliance = sanitizeCompliance(orig.Hardware, level)
		default:
			p.Compliance = sanitizeCompliance("", level)
		}
		if unverified && p.Compliance != nil {
			n := "ohne Verifikation (--verify none) – Stufe nicht belegt"
			if p.Compliance.Note != "" {
				n = p.Compliance.Note + "; " + n
			}
			p.Compliance.Note = n
		}
		p.Summary = append(planSummary(orig, plan, hw, hwOK, dev, level, trimNote, sample), summarizeWipe(r, hw)...)
		if unverified {
			p.Summary = append(p.Summary, cert.KV{K: ui.N("Verifikation"), V: ui.N("keine – mit --verify none abgeschaltet; der Löscherfolg ist nicht durch Rücklesen belegt (für NIST SP 800-88 nicht ausreichend)")})
		}
		if hw != nil && ok {
			if c := confidenceKV(hw.Checked, hw.Unchanged, dev.Size); c != nil {
				p.Summary = append(p.Summary, *c)
			}
		}
		if ok {
			p.Summary = append(p.Summary, smartAfter(p, d)...)
		}
		if *proof && ok {
			found, note := recoveryProof(d, rStart, rEnd)
			p.Summary = append(p.Summary, cert.KV{K: ui.N("Gegenprobe (Carving)"), V: note})
			if found == 0 {
				logf("Gegenprobe bestanden: keine Datei mehr auffindbar")
			} else {
				logf("Gegenprobe: %d Reste gefunden", found)
			}
		}
		details := map[string]interface{}{"plan": map[string]interface{}{"class": orig.Class.ID, "steps": plan.describeDE(), "nist": level}}
		if r != nil {
			details["wipe"] = r
		}
		if hw != nil {
			details["sanitize"] = hw
		}
		p.Details, _ = json.Marshal(details)
		writeCert(cm, p)
		res.ok = ok
		switch {
		case ok && r != nil:
			res.msg = fmt.Sprintf("%s in %s", ui.SI(r.End-r.Start), ui.Duration(r.Finished.Sub(r.Started)))
		case ok:
			res.msg = fmt.Sprintf("Firmware-Löschung (%s) in %s, Markerkontrolle bestanden", hw.Name, ui.Duration(hw.Finished.Sub(hw.Started)))
		case r != nil:
			res.msg = r.Error
		case hw != nil:
			res.msg = hw.Error
		default:
			res.msg = "nichts ausgeführt"
		}
	}
	if *parallel && len(targets) > 1 {
		var wg sync.WaitGroup
		for i := range targets {
			wg.Add(1)
			go func(i int) { defer wg.Done(); work(i) }(i)
		}
		wg.Wait()
		multi.Stop()
	} else {
		for i := range targets {
			if stopped() {
				break
			}
			work(i)
		}
	}
	ui.Header("Ergebnis")
	failed := 0
	for _, r := range results {
		if r.path == "" {
			continue
		}
		if r.ok {
			ui.OK("%s: %s", r.path, r.msg)
		} else {
			failed++
			ui.Err("%s: %s", r.path, r.msg)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d Ziel(e) nicht erfolgreich gelöscht", failed)
	}
	return nil
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func passList(m wipe.Method) string {
	var s []string
	for i, p := range m.Passes {
		if i >= 8 {
			s = append(s, "…")
			break
		}
		s = append(s, p.String())
	}
	return strings.Join(s, ", ")
}

func summarizeWipe(r *wipe.Result, hw *sanitize.Result) []cert.KV {
	var kv []cert.KV
	if r == nil {
		if hw != nil {
			kv = append(kv, cert.KV{K: ui.N("Beginn / Ende"), V: hw.Started.Format("02.01.2006 15:04:05") + " – " + hw.Finished.Format("02.01.2006 15:04:05")})
		}
		return kv
	}
	if hw != nil {
		st := fmt.Sprintf(ui.N("%s – erfolgreich"), hw.Name)
		if !hw.Success {
			st = fmt.Sprintf(ui.N("%s – fehlgeschlagen: %s"), hw.Name, hw.Error)
		}
		kv = append(kv, cert.KV{K: ui.N("Hardware-Sanitize"), V: st})
	}
	kv = append(kv, cert.KV{K: ui.N("Bereich"), V: fmt.Sprintf(ui.N("Byte %d bis %d (%s)"), r.Start, r.End, ui.SI(r.End-r.Start))})
	for _, p := range r.Passes {
		speed := fmt.Sprintf("%.0f MB/s", p.ThroughputMBs)
		v := fmt.Sprintf("%s, %s, %s", p.Pattern, ui.Duration(p.Finished.Sub(p.Started)), speed)
		if p.Verified {
			if p.VerifyFailures == 0 {
				v = fmt.Sprintf(ui.N("%s, %s, %s, verifiziert (%s) ✔"), p.Pattern, ui.Duration(p.Finished.Sub(p.Started)), speed, ui.SI(p.VerifiedBytes))
			} else {
				v = fmt.Sprintf(ui.N("%s, %s, %s, VERIFIKATION: %d Sektoren abweichend"), p.Pattern, ui.Duration(p.Finished.Sub(p.Started)), speed, p.VerifyFailures)
			}
		}
		kv = append(kv, cert.KV{K: fmt.Sprintf(ui.N("Durchgang %d"), p.Index), V: v})
	}
	kv = append(kv, cert.KV{K: ui.N("Beginn / Ende"), V: r.Started.Format("02.01.2006 15:04:05") + " – " + r.Finished.Format("02.01.2006 15:04:05")})
	kv = append(kv, cert.KV{K: ui.N("Dauer"), V: ui.Duration(r.Finished.Sub(r.Started))})
	kv = append(kv, cert.KV{K: ui.N("Nicht beschreibbare Sektoren"), V: fmt.Sprint(len(r.BadSectors))})
	if r.Resumed {
		kv = append(kv, cert.KV{K: ui.N("Hinweis"), V: ui.N("Vorgang wurde nach Unterbrechung fortgesetzt")})
	}
	for _, w := range r.Warnings {
		kv = append(kv, cert.KV{K: ui.N("Einschränkung"), V: w})
	}
	if r.Error != "" {
		kv = append(kv, cert.KV{K: ui.N("Fehler"), V: r.Error})
	}
	return kv
}

func cmdSanitize(args []string) error {
	c := find("sanitize")
	fs := flags(c)
	method := fs.String("method", "auto", "Verfahren-ID (siehe --info) oder auto")
	info := fs.Bool("info", false, "nur Fähigkeiten anzeigen")
	unfreeze := fs.Bool("unfreeze", false, "Linux: Frozen-Zustand per kurzem Standby aufheben")
	pw := fs.String("password", "", "vorhandenes ATA-Security-Passwort")
	passes := fs.Int("passes", 1, "Durchgänge bei Overwrite-Sanitize")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben")
	check := fs.Bool("check", true, "nach dem Löschen Stichproben lesen und auswerten")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	if *passes < 1 || *passes > 31 {
		return fmt.Errorf("--passes %d ist nicht möglich: erlaubt sind 1 bis 16 (ATA/NVMe) bzw. 1 bis 31 (SCSI)", *passes)
	}
	adminHint()
	if *unfreeze {
		if err := sanitize.Unfreeze(5); err != nil {
			return err
		}
	}
	if *info {
		d, err := openRead(pos[0], false)
		if err != nil {
			return err
		}
		defer d.Close()
		caps, err := sanitize.Detect(d)
		if err != nil {
			return err
		}
		printCaps(caps)
		return nil
	}
	d, inf, err := openForWrite(pos[0], *forceSys, false)
	if err != nil {
		return err
	}
	defer d.Close()
	caps, err := sanitize.Detect(d)
	if err != nil {
		return err
	}
	printCaps(caps)
	m := *method
	if m == "auto" {
		m = caps.Recommend
		if m == "" {
			return fmt.Errorf("kein Hardware-Löschverfahren nutzbar – Alternative: fpt wipe %s", inf.Path)
		}
	}
	if caps.HPA != nil && caps.HPA.HPAActive && strings.HasPrefix(m, "ata-secure") {
		ui.Warn("HPA aktiv: Security Erase löscht nur den sichtbaren Bereich. Vorher 'fpt hpa %s --remove'.", inf.Path)
	}
	dev := deviceSection(d, inf)
	ui.Println("\n  Ziel: " + describe(inf))
	ui.Printf("  Verfahren: %s\n", ui.Bold(m))
	if !ui.ConfirmDestructive("Hardware-Löschung von "+inf.Path, "LÖSCHEN") {
		return fmt.Errorf("abgebrochen")
	}
	var r *sanitize.Result
	if *check { // vorher Fingerabdrücke, nachher Vergleich: entlarvt Firmware, die nur Erfolg meldet
		r = sanitize.RunVerified(d, caps, m, *pw, *passes)
	} else {
		r = sanitize.Run(d, caps, m, *pw, *passes)
	}
	_ = disk.RereadPartitions(d)
	p := cert.NewPayload("sanitize", "Festplatten-Toolkit", fpt.Version)
	p.Device = dev
	// Die Klasse folgt dem tatsächlich ausgeführten Verfahren (laut Verfahrensliste) – nicht pauschal „Purge“.
	class := ""
	for _, o := range caps.Options {
		if o.ID == r.Method || o.ID == m {
			class = o.NIST
		}
	}
	noProof := class == "" || strings.HasPrefix(class, "–") || strings.Contains(class, "kein Nachweis")
	switch {
	case noProof:
		p.Standard = fmt.Sprintf(ui.N("kein NIST-SP-800-88-Verfahren – %s gibt Blöcke nur frei, ohne Nachweis der Löschung"), r.Name)
	default:
		p.Standard = fmt.Sprintf("NIST SP 800-88: %s – %s", class, r.Name)
	}
	p.Result = "ERFOLGREICH"
	p.Compliance = sanitizeCompliance(m, class)
	switch {
	case !r.Success:
		p.Result = "FEHLGESCHLAGEN"
	case noProof:
		p.Result = "OHNE LÖSCHNACHWEIS"
	}
	p.Summary = []cert.KV{{K: ui.N("Verfahren"), V: r.Name}, {K: ui.N("Dauer"), V: ui.Duration(r.Finished.Sub(r.Started))}}
	if r.Success && !noProof && r.Checked == 0 {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Kontrolle"), V: ui.N("Firmware meldet Erfolg – ohne Markerkontrolle nicht unabhängig bestätigt (--check)")})
	}
	if r.Error != "" {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Fehler"), V: r.Error})
	}
	if r.Checked > 0 {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Fingerabdruck-Kontrolle"), V: fmt.Sprintf(ui.N("%d Stichproben, %d unverändert"), r.Checked, r.Unchanged)})
		if c := confidenceKV(r.Checked, r.Unchanged, dev.Size); c != nil {
			p.Summary = append(p.Summary, *c)
		}
	}
	if r.Success {
		p.Summary = append(p.Summary, smartAfter(p, d)...)
	}
	if r.Success && *check {
		if err := disk.FlushCache(d); err != nil {
			ui.Warn("Cache vor der Nachkontrolle nicht geleert: %v", err)
		}
		if s := sampleContent(d); s != "" {
			p.Summary = append(p.Summary, cert.KV{K: ui.N("Nachkontrolle (Stichprobe)"), V: s})
			ui.Info("Nachkontrolle: %s", s)
		}
	}
	p.Details, _ = json.Marshal(r)
	writeCert(getCert(), p)
	if !r.Success {
		return fmt.Errorf("%s", r.Error)
	}
	if noProof {
		ui.Warn("%s ausgeführt – das gibt Blöcke nur frei und ist keine nachweisbare Löschung (Zertifikat: OHNE LÖSCHNACHWEIS).", r.Name)
		return nil
	}
	ui.OK("Hardware-Löschung abgeschlossen")
	return nil
}

// sampleContent liest Stichproben und beschreibt den Inhalt.
func sampleContent(d disk.Device) string {
	const n, bs = 512, 4096
	var zero, ff, other, read int64
	buf := disk.AlignedBuf(bs)
	for i := 0; i < n; i++ {
		off := wipe.RandIndex(d.Size()/bs) * bs // nicht vorhersagbare Prüfstellen
		if _, err := d.ReadAt(buf, off); err != nil {
			continue
		}
		read++
		z, f := true, true
		for _, c := range buf {
			if c != 0 {
				z = false
			}
			if c != 0xFF {
				f = false
			}
		}
		switch {
		case z:
			zero++
		case f:
			ff++
		default:
			other++
		}
	}
	if read == 0 {
		return "nicht lesbar"
	}
	return fmt.Sprintf("%d Blöcke geprüft: %.1f %% Nullen, %.1f %% 0xFF, %.1f %% sonstige (bei Crypto-Erase normal: zufällig)",
		read, float64(zero)*100/float64(read), float64(ff)*100/float64(read), float64(other)*100/float64(read))
}

func cmdHPA(args []string) error {
	c := find("hpa")
	fs := flags(c)
	remove := fs.Bool("remove", false, "HPA entfernen (native Kapazität herstellen)")
	volatile := fs.Bool("volatile", false, "nur bis zum nächsten Ausschalten")
	dcoRestore := fs.Bool("dco-restore", false, "DCO auf Werkseinstellung zurücksetzen")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	adminHint()
	write := *remove || *dcoRestore
	var d disk.Device
	if write {
		d, _, err = openForWrite(pos[0], false, false)
	} else {
		d, err = openRead(pos[0], false)
	}
	if err != nil {
		return err
	}
	defer d.Close()
	id, err := ata.IdentifyATA(d)
	if err != nil {
		return fmt.Errorf("HPA/DCO gibt es nur bei ATA/SATA-Laufwerken: %v", err)
	}
	h := sanitize.CheckHPA(d, id)
	hpa, dco := h.Describe()
	ui.Header("Versteckte Bereiche: " + id.Model)
	ui.Printf("  Sichtbar:  %d Sektoren (%s)\n", h.UserSectors, ui.SI(int64(h.UserSectors)*int64(id.LogicalSector)))
	if h.NativeSectors > 0 {
		ui.Printf("  Nativ:     %d Sektoren (%s)\n", h.NativeSectors, ui.SI(int64(h.NativeSectors)*int64(id.LogicalSector)))
	}
	if h.DCOSectors > 0 {
		ui.Printf("  DCO-Max:   %d Sektoren (%s)\n", h.DCOSectors, ui.SI(int64(h.DCOSectors)*int64(id.LogicalSector)))
	}
	ui.Printf("  HPA:       %s\n", hpa)
	if dco != "" {
		ui.Printf("  DCO:       %s\n", dco)
	}
	if *remove && h.HPAActive {
		if !ui.Confirm("HPA entfernen? (Daten im versteckten Bereich werden sichtbar)") {
			return fmt.Errorf("abgebrochen")
		}
		if err := sanitize.RemoveHPA(d, id, h, !*volatile); err != nil {
			return err
		}
		ui.OK("HPA entfernt. Laufwerk neu anschließen bzw. Rechner neu starten, damit das System die neue Größe erkennt.")
	}
	if *dcoRestore {
		if !ui.ConfirmDestructive("DCO zurücksetzen (Laufwerk danach neu anschließen)", "DCO") {
			return fmt.Errorf("abgebrochen")
		}
		if err := ata.DCORestore(d); err != nil {
			return err
		}
		ui.OK("DCO zurückgesetzt")
	}
	return nil
}

func cmdShred(args []string) error {
	c := find("shred")
	fs := flags(c)
	method := fs.String("method", "random", "Löschverfahren")
	verify := fs.Bool("verify", false, "letzten Durchgang prüfen")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	m, err := wipe.Get(*method)
	if err != nil {
		return err
	}
	ui.Println("Ziele:")
	for _, p := range pos {
		ui.Println("  " + p)
	}
	ui.Warn("Auf SSDs, Copy-on-Write-Dateisystemen (btrfs, APFS, ZFS) und mit Schattenkopien kann es Altkopien geben – zusätzlich 'fpt wipe-free' nutzen.")
	if !ui.ConfirmDestructive("Dateien werden unwiderruflich vernichtet", "LÖSCHEN") {
		return fmt.Errorf("abgebrochen")
	}
	var log []wipe.FileResult
	ok, fail := wipe.ShredTree(pos, m, *verify, func(r wipe.FileResult) {
		log = append(log, r)
		if r.Error != "" {
			ui.Err("%s: %s", r.Path, r.Error)
		} else {
			ui.OK("%s (%s)", r.Path, ui.SI(r.Size))
		}
	})
	p := cert.NewPayload("file-shred", "Festplatten-Toolkit", fpt.Version)
	p.Standard = m.Name
	p.Result = "ERFOLGREICH"
	if fail > 0 {
		p.Result = "FEHLGESCHLAGEN"
	}
	var total int64
	for _, r := range log {
		total += r.Size
	}
	p.Summary = []cert.KV{{K: ui.N("Dateien gelöscht"), V: fmt.Sprint(ok)}, {K: ui.N("Fehler"), V: fmt.Sprint(fail)}, {K: ui.N("Datenmenge"), V: ui.SI(total)}}
	p.Details, _ = json.Marshal(log)
	writeCert(getCert(), p)
	if fail > 0 {
		return fmt.Errorf("%d Fehler", fail)
	}
	return nil
}

func cmdWipeFree(args []string) error {
	c := find("wipe-free")
	fs := flags(c)
	random := fs.Bool("random", false, "Zufall statt Nullen")
	passes := fs.Int("passes", 1, "Durchgänge")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	ui.Info("Fülle freien Speicher in %s – das Dateisystem ist währenddessen kurzzeitig voll.", pos[0])
	t0 := time.Now()
	n, reserved, err := wipe.WipeFreeSpace(pos[0], *random, *passes)
	p := cert.NewPayload("freespace-wipe", "Festplatten-Toolkit", fpt.Version)
	p.Standard = fmt.Sprintf(ui.N("Freispeicher-Überschreiben, %d Durchgang/Durchgänge, %s"), *passes, map[bool]string{true: ui.N("Zufall"), false: ui.N("Nullen")}[*random])
	p.Result = "ERFOLGREICH"
	if err != nil {
		p.Result = "FEHLGESCHLAGEN"
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Fehler"), V: err.Error()})
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Ordner"), V: pos[0]}, cert.KV{K: ui.N("Überschrieben"), V: ui.SI(n)}, cert.KV{K: ui.N("Dauer"), V: ui.Duration(time.Since(t0))})
	if reserved > 0 {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Nicht erreichbar (Reserve des Dateisystems)"), V: ui.SI(reserved)})
	}
	writeCert(getCert(), p)
	if err != nil {
		return err
	}
	ui.OK("%s freier Speicher überschrieben", ui.SI(n))
	if reserved > 0 {
		ui.Warn("%s hält das Dateisystem in Reserve – dort können Reste gelöschter Dateien bleiben. Restlos geht es nur mit dem Löschen des ganzen Laufwerks.", ui.SI(reserved))
	}
	return nil
}

// labelFormat: Etikettenformat aus FPT_LABEL_FORMAT (a4 oder 62x29), Standard a4.
func labelFormat() string {
	if f := os.Getenv("FPT_LABEL_FORMAT"); f == "62x29" {
		return f
	}
	return "a4"
}

func cmdCert(args []string) error {
	c := find("cert")
	fs := flags(c)
	pub := fs.String("pubkey", "", "erwarteter öffentlicher Schlüssel (Hex)")
	out := fs.String("out", "", "label/report/export: Ausgabedatei (export: .csv oder .json, - = Standardausgabe)")
	format := fs.String("format", labelFormat(), "label: a4 (3 × 8 Etiketten 70 × 37 mm) oder 62x29 (Etikettendrucker)")
	certDirDef := config.Load().CertDir
	if certDirDef == "" {
		certDirDef = "zertifikate"
	}
	srcDir := fs.String("dir", certDirDef, "save: Zertifikatsordner, der gesichert wird")
	force := fs.Bool("force", false, "save: auch ein Laufwerk einhängen, das kein USB-/Wechseldatenträger ist")
	tsaURL := fs.String("tsa", os.Getenv("FPT_TSA"), "timestamp: Zeitstempeldienst (URL, RFC 3161); Vorgabe: fpt config set tsa URL")
	tsaCA := fs.String("tsa-ca", "", "verify: Stammzertifikat(e) des Zeitstempeldienstes (PEM) – sonst der Zertifikatsspeicher des Systems")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	switch pos[0] {
	case "key", "schluessel":
		k, err := cert.LoadOrCreateKey()
		if err != nil {
			return err
		}
		pk := k.Public()
		raw := fmt.Sprintf("%x", pk)
		ui.Printf("Schlüsselordner:  %s\nÖffentlich (Hex): %s\nFingerabdruck:    %s\n", cert.KeyDir(), raw, cert.Fingerprint([]byte(k[32:])))
		return nil
	case "verify", "pruefen", "prüfen":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		p, env, err := cert.Verify(pos[1], *pub)
		if err != nil {
			if env != nil {
				ui.Printf("Schlüssel-Fingerabdruck: %s\n", env.Fingerprint)
			}
			return err
		}
		ui.OK("Signatur GÜLTIG – Zertifikat %s ist unverändert", p.CertificateID)
		ui.Printf("  Fingerabdruck: %s\n  Ergebnis:      %s\n  Erstellt:      %s\n", env.Fingerprint, p.Result, p.Created.Format("02.01.2006 15:04"))
		if p.Device != nil {
			ui.Printf("  Gerät:         %s  SN %s  %s\n", p.Device.Model, p.Device.Serial, ui.SI(p.Device.Size))
		}
		if c := p.Compliance; c != nil {
			lvl := c.Level
			if lvl == "" {
				lvl = "keine Stufe"
			}
			ui.Printf("  Einstufung:    %s (%s)\n", lvl, c.NIST)
		}
		inf, err := checkTimestamp(pos[1], *tsaCA)
		switch {
		case err != nil:
			return fmt.Errorf("Zeitstempel %s ungültig: %v", tsrPath(pos[1]), err)
		case inf == nil:
			ui.Info("kein Zeitstempel (RFC 3161) – nachträglich: fpt cert timestamp %s --tsa URL", pos[1])
		case inf.Trusted:
			ui.OK("Zeitstempel GÜLTIG: Zertifikat existierte am %s UTC (bestätigt von %s)", inf.Time.Format("02.01.2006 15:04:05"), inf.Signer)
		default:
			ui.OK("Zeitstempel passt zum Zertifikat: %s UTC (signiert von %s)", inf.Time.Format("02.01.2006 15:04:05"), inf.Signer)
			ui.Warn("Zertifikatskette des Zeitstempeldienstes nicht bestätigt (%s) – Stammzertifikat mit --tsa-ca angeben", inf.TrustErr)
		}
		if *pub == "" {
			ui.Info("Tipp: mit --pubkey prüfen, ob der Schlüssel Ihrer Organisation verwendet wurde.")
		}
		return nil
	case "timestamp", "zeitstempel":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		url := *tsaURL
		if url == "" {
			url = config.Load().TSA
		}
		if url == "" {
			return fmt.Errorf("kein Zeitstempeldienst: --tsa URL angeben oder „fpt config set tsa URL“")
		}
		for _, f := range pos[1:] {
			if _, _, err := cert.Verify(f, *pub); err != nil {
				return fmt.Errorf("%s: %v – ein ungültiges Zertifikat bekommt keinen Zeitstempel", f, err)
			}
			out, inf, err := timestampCert(f, url)
			if err != nil {
				return fmt.Errorf("%s: %v", f, err)
			}
			ui.OK("%s: Zeitstempel %s UTC von %s → %s", filepath.Base(f), inf.Time.Format("02.01.2006 15:04:05"), inf.Signer, out)
		}
		return nil
	case "label", "etikett", "etiketten":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		var ps []*cert.Payload
		for _, f := range pos[1:] {
			p, _, err := cert.Verify(f, *pub)
			if err != nil {
				return fmt.Errorf("%s: %v", f, err)
			}
			ps = append(ps, p)
		}
		if *out == "" {
			*out = "fpt-etiketten.html"
		}
		if err := writeOutput(*out, []byte(cert.RenderLabels(ps, *format)), 0o644); err != nil {
			return err
		}
		ui.OK("%d Etikett(en) mit QR-Code: %s (im Browser öffnen und drucken)", len(ps), *out)
		return nil
	case "save", "sichern", "kopieren":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		return certSave(pos[1], *srcDir, *force)
	case "export", "exportieren":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		return certExport(pos[1:], *pub, *out)
	case "report", "bericht", "sammelbericht":
		if err := need(pos, 2, c); err != nil {
			return err
		}
		return certReport(pos[1:], *pub, *out)
	case "chain", "kette", "prüfkette", "pruefkette":
		dir := "."
		if len(pos) >= 2 {
			dir = pos[1]
		}
		entries, intact, err := cert.VerifyChain(dir, *pub)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return fmt.Errorf("keine Zertifikate in %s gefunden", dir)
		}
		for _, e := range entries {
			name := filepath.Base(e.File)
			switch {
			case e.Problem != "":
				ui.Err("Nr. %d  %s – %s", e.Seq, name, e.Problem)
			default:
				id := ""
				if e.Payload != nil {
					id = e.Payload.CertificateID
				}
				ui.OK("Nr. %d  %s  (%s)", e.Seq, name, id)
			}
		}
		if intact {
			ui.OK("Prüfkette lückenlos und unverändert – %d Glieder", len(entries))
			return nil
		}
		return fmt.Errorf("Prüfkette unterbrochen oder verändert – siehe Meldungen oben")
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (verify, chain, save, key, label, report)", pos[0])
}

// tsrPath: Ablage des Zeitstempels neben dem Zertifikat (DATEI.json → DATEI.tsr).
func tsrPath(certFile string) string { return strings.TrimSuffix(certFile, ".json") + ".tsr" }

// timestampCert holt einen RFC-3161-Zeitstempel für die Zertifikatsdatei (exakte Bytes) und legt die
// Antwort als .tsr daneben. Das Zertifikat selbst bleibt unverändert (Signatur und Prüfkette).
func timestampCert(certFile, url string) (string, *tsa.Info, error) {
	b, err := os.ReadFile(certFile)
	if err != nil {
		return "", nil, err
	}
	resp, inf, err := tsa.Stamp(url, b, nil)
	if err != nil {
		return "", nil, err
	}
	out := tsrPath(certFile)
	if err := writeOutput(out, resp, 0o644); err != nil {
		return "", nil, err
	}
	return out, inf, nil
}

// checkTimestamp prüft einen vorhandenen Zeitstempel zur Zertifikatsdatei (nil, nil = keiner vorhanden).
func checkTimestamp(certFile, caFile string) (*tsa.Info, error) {
	resp, err := os.ReadFile(tsrPath(certFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(certFile)
	if err != nil {
		return nil, err
	}
	var roots *x509.CertPool
	if caFile != "" {
		pemData, err := os.ReadFile(caFile)
		if err != nil {
			return nil, err
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("%s enthält kein PEM-Zertifikat", caFile)
		}
	}
	return tsa.Verify(resp, data, roots)
}

// wipeStateKey leitet den HMAC-Schlüssel der Fortsetzungsdatei vom Signaturschlüssel der Zertifikate
// ab: Wer den Stand fälschen will, bräuchte denselben Schlüssel, mit dem er auch Zertifikate fälschen könnte.
func wipeStateKey() []byte {
	k, err := cert.LoadOrCreateKey()
	if err != nil {
		return nil
	}
	h := sha256.Sum256(append([]byte("fpt-wipe-state-v1\x00"), k.Seed()...))
	return h[:]
}
