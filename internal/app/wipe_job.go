package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

// „fpt wipe“ in Schritten: Angaben lesen (parseWipe) → Ziele prüfen und Vorschau zeigen (preview) →
// bestätigen → jedes Laufwerk löschen (wipeRun) → Zertifikat → Ergebnis.

// wipeJob: was gelöscht werden soll und wie – für alle Ziele gleich.
type wipeJob struct {
	auto      bool        // Verfahren passend zur Laufwerksart
	method    wipe.Method // sonst dieses
	verify    wipe.VerifyMode
	verifyArg string
	samplePct float64
	chunk     int64

	// Teillöschung (--range/--part). Wer einen Bereich verlangt, bekommt IMMER eine Teillöschung – auch
	// wenn der Bereich zufällig das ganze Laufwerk umfasst. Geräteweite Verfahren gibt es nur ohne.
	ranged     bool
	start, end int64

	quick, removeHPA, sanFirst, flashPasses bool
	planOnly, parallel, forceSys            bool
	resume, proof                           bool

	cert certMeta
}

type wipeTarget struct {
	path string
	inf  *disk.Info
}

type wipeOutcome struct {
	path string
	ok   bool
	msg  string
}

func cmdWipe(args []string) error {
	j, paths, err := parseWipe(args)
	if err != nil || j == nil {
		return err
	}
	adminHint()
	targets, err := j.preview(paths)
	if err != nil {
		return err
	}
	if j.planOnly {
		ui.Info("Nur Vorschau (--plan) – nichts wurde verändert.")
		return nil
	}
	j.printMethod()
	if !j.quick {
		if err := j.cert.ready(); err != nil {
			return err
		}
	}
	if !ui.ConfirmDestructive("LÖSCHEN", "Ziele, die gelöscht werden: %d", len(targets)) {
		return fmt.Errorf("abgebrochen")
	}
	return printOutcomes(j.wipeAll(targets))
}

// ---------- Angaben ----------

// parseWipe liest die Befehlszeile. Ohne Fehler und ohne Auftrag war nur die Liste der Verfahren gewünscht.
func parseWipe(args []string) (*wipeJob, []string, error) {
	c := find("wipe")
	fs := flags(c)
	j := &wipeJob{}
	method := fs.String("method", "auto", "Löschverfahren: auto (passend zur Laufwerksart) oder eines aus --list-methods")
	fs.BoolVar(&j.planOnly, "plan", false, "nur anzeigen, wie jedes Laufwerk gelöscht würde (ändert nichts)")
	fs.BoolVar(&j.flashPasses, "flash-passes", false, "Mehrfachdurchgänge auf Flash-Speicher (SSD, Stick) ausdrücklich erlauben")
	fs.StringVar(&j.verifyArg, "verify", "last", "Verifikation: last, all, sample:PROZENT, none")
	fs.BoolVar(&j.parallel, "parallel", false, "mehrere Laufwerke gleichzeitig löschen")
	fs.BoolVar(&j.removeHPA, "remove-hpa", false, "versteckte HPA vor dem Löschen entfernen (empfohlen)")
	fs.BoolVar(&j.sanFirst, "sanitize-first", false, "zuerst Hardware-Sanitize (SSD), dann überschreiben + verifizieren")
	fs.BoolVar(&j.quick, "quick", false, "nur Partitionstabellen und Signaturen löschen (Sekunden, nicht sicher)")
	list := fs.Bool("list-methods", false, "verfügbare Verfahren anzeigen")
	fs.BoolVar(&j.forceSys, "force-system", false, "Systemlaufwerk erlauben (nur von Live-Medium sinnvoll)")
	fs.BoolVar(&j.resume, "resume", true, "unterbrochene Vorgänge fortsetzen (Statusdatei im Zertifikatsordner)")
	chunk := fs.String("block", "4M", "Blockgröße")
	rangeArg := fs.String("range", "", "nur Bereich START:ENDE löschen (Bytes, z. B. 0:10G)")
	partNo := fs.Int("part", 0, "nur diese Partition löschen (Teillöschung), Rest bleibt erhalten")
	fs.BoolVar(&j.proof, "proof", false, "nach dem Löschen eine Gegenprobe (Carving) durchführen und ins Zertifikat schreiben")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return nil, nil, err
	}
	if *list {
		printMethods()
		return nil, nil, nil
	}
	if err := need(pos, 1, c); err != nil {
		return nil, nil, err
	}
	j.auto = *method == "auto" || *method == "automatisch"
	if !j.auto {
		if j.method, err = wipe.Get(*method); err != nil {
			return nil, nil, err
		}
	}
	if j.verify, j.samplePct, err = parseVerify(j.verifyArg); err != nil {
		return nil, nil, err
	}
	if j.chunk, err = ui.ParseSize(*chunk); err != nil {
		return nil, nil, err
	}
	if err := j.setRange(*rangeArg, *partNo, pos); err != nil {
		return nil, nil, err
	}
	j.cert = getCert()
	return j, pos, nil
}

// setRange wertet --range und --part aus und lehnt alles ab, was dabei das ganze Laufwerk träfe.
func (j *wipeJob) setRange(rangeArg string, partNo int, pos []string) (err error) {
	if rangeArg != "" {
		parts := strings.SplitN(rangeArg, ":", 2)
		if len(parts) != 2 {
			return fmt.Errorf("--range erwartet START:ENDE")
		}
		if j.start, err = ui.ParseSize(parts[0]); err != nil {
			return err
		}
		if j.end, err = ui.ParseSize(parts[1]); err != nil {
			return err
		}
		if j.start < 0 || j.end <= j.start {
			return fmt.Errorf("--range %s: leerer oder umgekehrter Bereich – START muss kleiner als ENDE sein", rangeArg)
		}
	}
	if partNo > 0 {
		if len(pos) != 1 {
			return fmt.Errorf("--part NR nur mit genau einem Laufwerk")
		}
		if j.start, j.end, err = partitionRange(pos[0], partNo); err != nil {
			return err
		}
		ui.Info("Teillöschung: nur Partition %d (Byte %d–%d, %s)", partNo, j.start, j.end, ui.SI(j.end-j.start))
	}
	j.ranged = rangeArg != "" || partNo > 0
	if j.sanFirst || j.removeHPA {
		for _, p := range pos {
			if disk.IsPartition(p) {
				return fmt.Errorf("%s ist nur ein Teil eines Laufwerks (Partition oder LVM): --sanitize-first und --remove-hpa wirken auf das ganze Laufwerk und sind hier nicht erlaubt", p)
			}
		}
	}
	switch {
	case j.ranged && j.quick:
		return fmt.Errorf("--quick löscht Signaturen aller Partitionen und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	case j.ranged && j.removeHPA:
		return fmt.Errorf("--remove-hpa ändert das ganze Laufwerk und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	case j.ranged && j.sanFirst:
		return fmt.Errorf("--sanitize-first löscht das ganze Laufwerk und ist bei einer Teillöschung (--range/--part) nicht erlaubt")
	}
	return nil
}

// plan erstellt den Löschplan – IMMER an den verlangten Bereich gebunden, damit Vorschau und
// Ausführung übereinstimmen und eine Teillöschung nie geräteweite Verfahren auslöst.
func (j *wipeJob) plan(d disk.Device, inf *disk.Info) *wipePlan {
	var pl *wipePlan
	if j.auto {
		pl = makeAutoPlan(d, inf, j.verify)
	} else {
		pl = manualPlan(d, inf, j.method, j.verify, j.sanFirst, j.removeHPA)
	}
	if j.ranged {
		pl = pl.restrictToRange(j.start, j.end)
	}
	return pl
}

// ---------- Vorschau ----------

// preview prüft alle Ziele und zeigt, was mit ihnen passieren wird. Verändert nichts.
func (j *wipeJob) preview(paths []string) ([]wipeTarget, error) {
	var targets []wipeTarget
	var total wipeEstimate // geschätzte Gesamtdauer
	ui.Header("Zu löschende Ziele")
	for _, p := range paths {
		var inf *disk.Info
		var err error
		if simEnabled(p) { // simuliertes Laufwerk (Tests, Trockenlauf)
			_, inf = openSim(p)
		} else if inf, err = checkWritable(p, j.forceSys); err != nil {
			return nil, err
		} else if inf.Transport == "file" { // Tippfehler im Pfad: nicht erst bestätigen lassen
			if _, err := os.Stat(p); err != nil {
				return nil, err
			}
		}
		if j.ranged && j.end > inf.Size {
			return nil, fmt.Errorf("%s: Bereich endet bei Byte %d, das Laufwerk hat nur %d Byte – Bereich prüfen", inf.Path, j.end, inf.Size)
		}
		targets = append(targets, wipeTarget{inf.Path, inf})
		ui.Println("  " + describe(inf))
		if len(inf.Mounts) > 0 {
			ui.Warn("    eingehängt: %s (wird ausgehängt)", strings.Join(inf.Mounts, ", "))
		}
		if j.quick {
			continue
		}
		est, err := j.previewPlan(inf)
		if err != nil {
			return nil, err
		}
		if !j.parallel {
			total.Min, total.Max = total.Min+est.Min, total.Max+est.Max
			continue
		}
		// gleichzeitig: das langsamste Laufwerk bestimmt die Dauer
		if est.Min > total.Min {
			total.Min = est.Min
		}
		if est.Max > total.Max {
			total.Max = est.Max
		}
	}
	if len(targets) > 1 && total.Max > 0 {
		ui.Info("Geschätzte Gesamtdauer: %s", durationSpan(total.Min, total.Max))
	}
	return targets, nil
}

// previewPlan zeigt den Löschplan eines Laufwerks samt geschätzter Dauer (0, wenn nicht schätzbar) und
// fragt nach, wenn das Verfahren Flash-Speicher unnötig abnützt.
func (j *wipeJob) previewPlan(inf *disk.Info) (est wipeEstimate, err error) {
	d, err := openRead(inf.Path, false)
	if err != nil {
		return est, nil // kommt beim Löschen mit klarer Meldung
	}
	if id, err := ata.IdentifyATA(d); err == nil && id.Security.Locked {
		d.Close()
		return est, fmt.Errorf("%s ist mit einem Kennwort gesperrt und lässt sich so weder lesen noch überschreiben. Blieb die Sperre nach einer unterbrochenen Löschung zurück, hebt „Hardware-Löschung (SSD/NVMe)“ oder fpt sanitize %s sie auf", inf.Path, inf.Path)
	}
	pl := j.plan(d, inf)
	start, end := int64(0), inf.Size
	if j.ranged {
		start, end = j.start, j.end
	}
	rate := 0.0
	if dd, err := openRead(inf.Path, true); err == nil && !simEnabled(inf.Path) { // am Systemcache vorbei messen
		rate = measureReadRate(dd, start, end)
		dd.Close()
	}
	if rate == 0 {
		rate = measureReadRate(d, start, end)
	}
	d.Close()
	ui.Printf("    Laufwerksart: %s\n    Vorgehen:     %s\n", pl.Class.Name, pl.describe())
	if pl.Fallback != nil {
		ui.Printf("    falls nicht möglich: %s\n", pl.Fallback.describe())
	}
	if rate > 0 {
		e := estimateWipe(pl, end-start, rate, j.samplePct)
		if t := e.text(rate); t != "" {
			ui.Printf("    %s %s\n", ui.T("Geschätzte Dauer:"), t)
			est = e
		}
	}
	for _, n := range pl.Notes {
		ui.Info("    %s", n)
	}
	if msg, warn := flashWear(pl, inf.Size); warn {
		ui.Warn("    %s", msg)
		if !j.flashPasses && !j.planOnly && (ui.AssumeYes || !ui.Confirm("Trotzdem alle Durchgänge schreiben?")) {
			return est, fmt.Errorf("abgebrochen – für Flash-Speicher --method auto verwenden oder Mehrfachdurchgänge mit --flash-passes ausdrücklich erlauben")
		}
	}
	return est, nil
}

func (j *wipeJob) printMethod() {
	switch {
	case j.quick:
		ui.Printf("\nModus: SCHNELL (nur Strukturen) – Daten bleiben mit Rettungswerkzeugen auffindbar!\n")
	case j.auto:
		ui.Printf("\nVerfahren: %s\n", ui.Bold("automatisch passend zur Laufwerksart"))
	default:
		dg := ui.T("1 Durchgang")
		if n := len(j.method.Passes); n != 1 {
			dg = ui.Tf("Durchgänge: %d", n)
		}
		ui.Printf("\nVerfahren: %s – %s (%s), Verifikation: %s\n", ui.Bold(j.method.Name), dg, passList(j.method), j.verifyArg)
	}
}

// ---------- Ausführung ----------

// wipeAll löscht alle Ziele, nacheinander oder gleichzeitig.
func (j *wipeJob) wipeAll(targets []wipeTarget) []wipeOutcome {
	results := make([]wipeOutcome, len(targets))
	progs := make([]*ui.Progress, len(targets))
	names := make([]string, len(targets))
	for i, t := range targets {
		progs[i] = ui.NewProgress("Vorbereitung", 1)
		names[i] = trunc(t.inf.Name, 14)
	}
	if !j.parallel || len(targets) == 1 {
		for i, t := range targets {
			if stopped() {
				break
			}
			results[i] = j.wipeOne(t, progs[i], false)
		}
		return results
	}
	multi := ui.NewMulti(names, progs)
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = j.wipeOne(targets[i], progs[i], true)
		}(i)
	}
	wg.Wait()
	multi.Stop()
	return results
}

// wipeOne öffnet ein Ziel zum Schreiben, prüft, ob es noch dasselbe Laufwerk ist, und löscht es.
func (j *wipeJob) wipeOne(t wipeTarget, prog *ui.Progress, quiet bool) (res wipeOutcome) {
	res.path = t.path
	var d disk.Device
	var err error
	if simEnabled(t.path) {
		d, _ = openSim(t.path)
	} else if d, err = disk.Open(t.path, disk.OpenOptions{Write: true, Direct: true, Exclusive: true, PrepareWrite: true}); err != nil {
		res.msg = err.Error()
		return res
	}
	defer d.Close()
	// Zwischen Anzeige/Bestätigung und jetzt kann das Laufwerk getauscht worden sein (Wechselrahmen,
	// Dock, neu vergebene Gerätenamen): vor dem ersten Schreibzugriff Seriennummer und Größe vergleichen.
	if err := ensureSameDrive(t.path, d, t.inf); err != nil {
		res.msg = err.Error()
		return res
	}
	w := &wipeRun{job: j, d: d, inf: t.inf, dev: deviceSection(d, t.inf), prog: prog, quiet: quiet}
	if j.cert.report != "" { // Live-Ansicht der Zentrale: Fortschritt alle paar Sekunden melden
		lr := startLiveReport(j.cert.report, t.path, w.dev.Model, w.dev.Serial, j.cert.customer, prog)
		defer func() { lr.finish(res.ok, res.msg) }()
	}
	res.ok, res.msg = w.run()
	return res
}

// wipeRun ist ein Löschvorgang auf einem Laufwerk.
type wipeRun struct {
	job   *wipeJob
	d     disk.Device
	inf   *disk.Info
	dev   *cert.DeviceSection
	prog  *ui.Progress
	quiet bool // mehrere gleichzeitig: keine Zwischenmeldungen in die Balken schreiben

	planned *wipePlan // vorgesehener Plan (nil bei --quick)
	used    *wipePlan // wirklich ausgeführt: planned oder dessen Ersatzweg

	hw       *sanitize.Result // Firmware-Löschung, falls versucht
	hwOK     bool
	over     *wipe.Result // Überschreiben, falls ausgeführt
	trimNote string
	sample   string // Stichprobe nach reiner Firmware-Löschung
}

func (w *wipeRun) logf(f string, a ...interface{}) {
	if !w.quiet {
		ui.Info("%s: %s", w.inf.Name, fmt.Sprintf(f, a...))
	}
}

func (w *wipeRun) run() (ok bool, msg string) {
	if !w.job.quick {
		w.planned = w.job.plan(w.d, w.inf)
		w.used = w.planned
	}
	if err := w.checkHPA(); err != nil {
		w.logf("%s", err)
		return false, err.Error()
	}
	if w.job.quick {
		if err := w.wipeSignatures(); err != nil {
			return false, err.Error()
		}
		return true, ui.T("Strukturen gelöscht")
	}
	w.firmware()
	w.overwrite()
	_ = disk.RereadPartitions(w.d)
	if w.over != nil && w.over.Error == wipe.ErrAborted.Error() || w.over == nil && !w.hwOK && stopped() {
		return false, wipe.ErrAborted.Error()
	}
	if err := writeCert(w.job.cert, w.certificate()); err != nil && w.ok() {
		return false, certLostText(err)
	}
	return w.ok(), w.message()
}

// ok: Hat das Überschreiben (samt Prüfung) geklappt bzw. ohne Überschreiben die Firmware-Löschung?
func (w *wipeRun) ok() bool {
	if w.over != nil {
		return w.over.Success
	}
	return w.hwOK
}

// checkHPA entfernt einen versteckten Bereich, wenn der Plan das vorsieht, sonst warnt es.
func (w *wipeRun) checkHPA() error {
	if w.d.IsFile() || w.planned != nil && w.planned.Partial != [2]int64{} {
		return nil
	}
	id, err := ata.IdentifyATA(w.d)
	if err != nil {
		return nil
	}
	h := sanitize.CheckHPA(w.d, id)
	if !h.HPAActive {
		return nil
	}
	if !w.job.removeHPA && (w.planned == nil || !w.planned.RemoveHPA) {
		w.logf("WARNUNG: HPA aktiv – versteckter Bereich wird NICHT gelöscht (--remove-hpa)")
		return nil
	}
	if err := freeHPA(w.d, id, h); errors.Is(err, errReplug) {
		return err
	} else if err != nil {
		// Nicht still weiterlöschen: sonst bliebe der versteckte Bereich ungelöscht, obwohl
		// der Plan ihn einschließt. Abbruch vor dem ersten Schreibzugriff.
		return fmt.Errorf("HPA (versteckter Bereich) ließ sich nicht entfernen: %v – Löschen abgebrochen, bevor etwas geschrieben wurde. Abhilfe: Laufwerk direkt per SATA anschließen (nicht über USB) und neu versuchen, oder bewusst ohne versteckten Bereich löschen mit --method zero (das Zertifikat weist die HPA dann als „AKTIV – versteckt“ aus)", err)
	}
	w.logf("HPA entfernt – volle native Kapazität wird gelöscht.")
	w.dev.HPA = "entfernt vor dem Löschen"
	return nil
}

// errReplug: Der versteckte Bereich ist frei, für das Betriebssystem endet das Laufwerk aber noch an der alten
// Stelle. Jetzt zu löschen hieße, den eben freigelegten Teil stillschweigend auszulassen.
var errReplug = errors.New("Der versteckte Bereich (HPA) ist jetzt freigelegt, aber das Betriebssystem kennt die neue Größe noch nicht. Bitte das Laufwerk neu anstecken (eingebautes Laufwerk: Rechner ganz ausschalten und wieder einschalten) und das Löschen noch einmal starten. Gelöscht wurde noch nichts.")

// freeHPA entfernt den versteckten Bereich dauerhaft und prüft, ob das Betriebssystem ihn auch sieht (sonst errReplug).
func freeHPA(d disk.Device, id *ata.Identify, h *sanitize.HPAInfo) error {
	if err := sanitize.RemoveHPA(d, id, h, true); err != nil {
		return err
	}
	if d.Size() < int64(h.NativeSectors)*int64(id.LogicalSector) {
		return errReplug
	}
	return nil
}

// wipeSignatures (--quick) löscht nur Partitionstabellen und Dateisystem-Köpfe.
func (w *wipeRun) wipeSignatures() error {
	var starts []int64
	if tb, err := part.Read(w.d); err == nil {
		for _, p := range tb.Partitions {
			starts = append(starts, int64(p.StartLBA)*int64(tb.SectorSize))
		}
	}
	if err := wipe.QuickWipeSignatures(w.d, starts); err != nil {
		return err
	}
	_ = disk.RereadPartitions(w.d)
	return nil
}

// firmware lässt das Laufwerk sich selbst löschen, wenn der Plan das vorsieht. Klappt es nicht, gilt der
// Ersatzweg.
func (w *wipeRun) firmware() {
	if w.planned.Hardware == "" {
		if w.job.sanFirst && !w.job.auto {
			w.logf("kein Hardware-Sanitize verfügbar – nur Überschreiben")
		}
		return
	}
	w.logf("Firmware-Löschung: %s (vorher Marker zur Kontrolle)", w.planned.HardwareN)
	w.hw = sanitize.RunVerified(w.d, w.planned.caps, w.planned.Hardware, "", 1)
	if w.hw.Success && w.hw.Checked == 0 { // ohne Nachweis gilt der Ersatzweg
		w.hw.Success = false
		w.hw.Error = "Die Firmware meldet Erfolg, aber keine einzige Kontrollstelle ließ sich danach lesen – die Löschung ist nicht nachgewiesen"
	}
	w.hwOK = w.hw.Success
	if w.hwOK {
		return
	}
	w.logf("Firmware-Löschung fehlgeschlagen: %s", w.hw.Error)
	if w.planned.Fallback != nil {
		w.used = w.planned.Fallback
		w.logf("Ersatzweg: %s", w.used.describe())
	}
}

// overwrite überschreibt und prüft; ohne Überschreiben folgt auf die Firmware-Löschung eine Stichprobe.
func (w *wipeRun) overwrite() {
	j := w.job
	if w.used.Overwrite != nil && !stopped() {
		stateFile := ""
		if j.resume && j.cert.dir != "" {
			_ = os.MkdirAll(j.cert.dir, 0o755)
			stateFile = wipeStateFile(j.cert.dir, w.dev.Serial, w.inf.Name)
		}
		w.over = wipe.Run(w.d, wipe.Options{Method: *w.used.Overwrite, Verify: w.used.Verify, SamplePct: j.samplePct, ChunkSize: int(j.chunk), Start: j.start, End: j.end,
			StateFile: stateFile, StateKey: wipeStateKey(), DriveID: wipeDriveID(w.dev), Progress: w.prog, Log: w.logf, Stop: &Stop})
	}
	if w.used.Trim && w.over != nil && w.over.Success {
		w.trimNote = trimAll(w.d)
		w.logf("TRIM: %s", w.trimNote)
	}
	if w.hwOK && w.used.Overwrite == nil {
		if err := disk.FlushCache(w.d); err != nil {
			w.logf("Cache vor der Stichprobe nicht geleert: %v", err)
		}
		w.sample = sampleContent(w.d)
	}
}

// wipeStateFile liefert die Fortsetzungsdatei eines Laufwerks. Heißt es nach dem Anstecken anders (sdb → sdc),
// wird sein Stand unter dem neuen Namen weitergeführt.
func wipeStateFile(dir, serial, name string) string {
	want := filepath.Join(dir, ".fpt-wipe-"+safeName(serial+"-"+name)+".state")
	if _, err := os.Stat(want); err == nil || safeName(serial) == "" {
		return want
	}
	prefix := ".fpt-wipe-" + safeName(serial) + "-"
	ents, _ := os.ReadDir(dir) // kein Glob: Der Ordnername darf Sonderzeichen enthalten
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".state") {
			_ = os.Rename(filepath.Join(dir, e.Name()), want)
			break
		}
	}
	return want
}

// wipeDriveID: Seriennummer und Modell; ohne Seriennummer leer, dann zählt der Gerätename.
func wipeDriveID(dev *cert.DeviceSection) string {
	if safeName(dev.Serial) == "" {
		return ""
	}
	return dev.Serial + "|" + dev.Model
}

// ---------- Zertifikat und Ergebnis ----------

func (w *wipeRun) certificate() *cert.Payload {
	kind := "disk-wipe"
	if w.over == nil {
		kind = "sanitize" // nur Firmware-Löschung
	}
	p := cert.NewPayload(kind, "Festplatten-Toolkit", fpt.Version)
	p.Device = w.dev
	level := w.planned.nist(w.hwOK)
	short := strings.SplitN(level, " ", 2)[0]
	if w.job.auto {
		p.Standard = fmt.Sprintf(ui.N("fpt Automatik – %s (NIST SP 800-88 %s)"), w.planned.Class.Name, short)
	} else {
		p.Standard = fmt.Sprintf(ui.N("%s (%s), NIST SP 800-88 %s"), w.job.method.Name, w.job.method.ID, short)
	}
	p.Result = "ERFOLGREICH"
	if !w.ok() {
		p.Result = "FEHLGESCHLAGEN"
	}
	switch {
	case w.planned.Partial != [2]int64{}:
		p.Compliance = partialCompliance()
	case w.hwOK:
		p.Compliance = sanitizeCompliance(w.planned.Hardware, level)
	default:
		p.Compliance = sanitizeCompliance("", level)
	}
	p.Summary = append(planSummary(w.planned, w.used, w.hw, w.hwOK, w.dev, level, w.trimNote, w.sample), summarizeWipe(w.over, w.hw)...)
	if w.over != nil && w.used.Verify == wipe.VerifyNone && !w.hwOK {
		markUnverified(p)
	}
	if w.ok() {
		w.addEvidence(p)
	}
	details := map[string]interface{}{"plan": map[string]interface{}{"class": w.planned.Class.ID, "steps": w.used.describeDE(), "nist": level}}
	if w.over != nil {
		details["wipe"] = w.over
	}
	if w.hw != nil {
		details["sanitize"] = w.hw
	}
	p.Details, _ = json.Marshal(details)
	return p
}

// markUnverified: Ohne Rücklesen ist der Erfolg nicht nachgewiesen, NIST SP 800-88 verlangt eine
// Verifikation. Das muss im Zertifikat sichtbar sein, nicht nur im Feld „Prüfmodus“.
func markUnverified(p *cert.Payload) {
	p.Standard += " – OHNE Verifikation"
	if p.Compliance != nil {
		n := "ohne Verifikation (--verify none) – Stufe nicht belegt"
		if p.Compliance.Note != "" {
			n = p.Compliance.Note + "; " + n
		}
		p.Compliance.Note = n
	}
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Verifikation"), V: ui.N("keine – mit --verify none abgeschaltet; der Löscherfolg ist nicht durch Rücklesen belegt (für NIST SP 800-88 nicht ausreichend)")})
}

// addEvidence ergänzt nach erfolgreicher Löschung, was sie belegt: Marker, SMART-Vergleich, Gegenprobe.
func (w *wipeRun) addEvidence(p *cert.Payload) {
	if w.hw != nil {
		if c := confidenceKV(w.hw.Checked, w.hw.Unchanged, w.dev.Size); c != nil {
			p.Summary = append(p.Summary, *c)
		}
	}
	p.Summary = append(p.Summary, smartAfter(p, w.d)...)
	if !w.job.proof {
		return
	}
	found, note := recoveryProof(w.d, w.job.start, w.job.end)
	p.Summary = append(p.Summary, cert.KV{K: ui.N("Gegenprobe (Carving)"), V: note})
	switch {
	case found < 0:
		w.logf("Gegenprobe: %s", ui.T(note))
	case found == 0:
		w.logf("Gegenprobe bestanden: keine Datei mehr auffindbar")
	default:
		w.logf("Gegenprobe: gefundene Reste: %d", found)
	}
}

func (w *wipeRun) message() string {
	switch {
	case w.over != nil && w.over.Success:
		return fmt.Sprintf("%s in %s", ui.SI(w.over.End-w.over.Start), ui.Duration(w.over.Finished.Sub(w.over.Started)))
	case w.over != nil:
		return w.over.Error
	case w.hwOK:
		return fmt.Sprintf("Firmware-Löschung (%s) in %s, Markerkontrolle bestanden", w.hw.Name, ui.Duration(w.hw.Finished.Sub(w.hw.Started)))
	case w.hw != nil:
		return w.hw.Error
	}
	return "nichts ausgeführt"
}

func printOutcomes(results []wipeOutcome) error {
	ui.Header("Ergebnis")
	failed := 0
	for _, r := range results {
		if r.path == "" { // nach Abbruch nicht mehr begonnen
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
		return fmt.Errorf("Ziele mit Fehlern: %d", failed)
	}
	return nil
}
