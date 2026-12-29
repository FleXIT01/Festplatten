package app

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	fpt "github.com/flexit01/festplatten"
	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

func init() {
	register(&command{name: "clean", aliases: []string{"reinigen", "disinfect"}, group: "Sicher löschen",
		short: "Infizierte/fremde Platte sicher reinigen: ganz überschreiben, dann frische Partition + Dateisystem",
		usage: `clean GERÄT [--fs fat32|ntfs|exfat|ext4] [--label NAME] [--random] [--keep-table] [--cert-dir DIR]
       Für Datenträger mit Schadsoftware oder unbekanntem Inhalt. fpt hängt NICHTS ein und führt NICHTS aus –
       es schreibt nur Rohblöcke. Zuerst wird das ganze Laufwerk überschrieben (dabei werden Bootsektoren,
       Partitionstabellen und – bei ATA – der versteckte Bereich HPA erfasst), wodurch Schadcode zerstört
       wird; danach werden eine neue Partitionstabelle und ein leeres Dateisystem angelegt.
       WICHTIG: Eine infizierte Platte zum Reinigen möglichst über einen Schreibschutz-Adapter anschließen
       oder vom fpt-Live-System aus arbeiten – dann kann das Betriebssystem sie gar nicht erst einhängen.`,
		run: cmdClean})
}

// cleanRun ist eine laufende Reinigung. Die Texte beschreiben je einen Schritt fürs Zertifikat.
type cleanRun struct {
	d             disk.Device
	inf           *disk.Info
	fs, label     string
	keepTable     bool
	result        *wipe.Result
	hpa           string
	hpaLeft       bool // versteckter Bereich bleibt ungelöscht
	proof         string
	proofFailed   bool
	table, fsDone string
	fsFailed      bool
}

func cmdClean(args []string) error {
	c := find("clean")
	fs := flags(c)
	fsName := fs.String("fs", "fat32", "Dateisystem danach (fat32 ohne Zusatzwerkzeuge; ntfs/exfat/ext4 brauchen System-Werkzeuge)")
	label := fs.String("fs-label", "", "Datenträgerbezeichnung des neuen Dateisystems")
	random := fs.Bool("random", false, "mit Zufall statt Nullen überschreiben (gleich sicher gegen Schadcode, aber nicht komprimierbar)")
	keepTable := fs.Bool("keep-table", false, "nur überschreiben, keine neue Partition/Dateisystem anlegen")
	proof := fs.Bool("proof", false, "Gegenprobe: nach dem Überschreiben nach Dateiresten suchen (muss nichts finden)")
	tableKind := fs.String("table", "gpt", "Partitionstabelle: gpt oder mbr")
	forceSys := fs.Bool("force-system", false, "Systemlaufwerk erlauben (nur vom Live-Medium sinnvoll)")
	getCert := certFlags(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	adminHint()
	// Unter Linux kann O_DIRECT bei Images eine größere Ausrichtung als die GPT- oder FAT-Sektorgröße verlangen.
	direct := runtime.GOOS != "linux" || disk.IsDeviceTarget(pos[0])
	d, inf, err := openForWrite(pos[0], *forceSys, direct)
	if err != nil {
		return err
	}
	defer d.Close()

	ui.Header("Platte sicher reinigen")
	ui.Println("  " + describe(inf))
	ui.Info("fpt hängt den Datenträger nicht ein und führt nichts von ihm aus – Schadcode kann dabei nicht aktiv werden.")
	if err := getCert().ready(); err != nil {
		return err
	}
	if !ui.ConfirmDestructive("REINIGEN", "ALLE Daten auf %s werden unwiederbringlich überschrieben", inf.Path) {
		return fmt.Errorf("abgebrochen")
	}
	r := &cleanRun{d: d, inf: inf, fs: *fsName, label: *label, keepTable: *keepTable,
		hpa: ui.N("nicht zutreffend"), proof: ui.N("nicht durchgeführt"), table: "—", fsDone: "—"}
	if err := r.freeHidden(); err != nil {
		return err
	}
	method := wipe.Methods["zero"]
	if *random {
		method = wipe.Methods["random"]
	}
	prog := ui.NewProgress("Überschreiben", d.Size())
	r.result = wipe.Run(d, wipe.Options{Method: method, Verify: wipe.VerifyLast, Progress: prog, Stop: &Stop})
	if !r.result.Success {
		return fmt.Errorf("Überschreiben fehlgeschlagen: %s", r.result.Error)
	}
	ui.OK("Ganzes Laufwerk überschrieben (%s, nicht beschreibbare Sektoren: %d).", method.Name, len(r.result.BadSectors))
	if *proof {
		r.prove()
	}
	if !*keepTable {
		r.recreate(strings.ToLower(*tableKind))
	}
	certErr := writeCert(getCert(), r.certificate(method.Name))
	return certLost(r.outcome(), certErr)
}

// freeHidden legt den versteckten Bereich (HPA) frei, damit dort nichts überlebt.
func (r *cleanRun) freeHidden() error {
	if r.d.IsFile() {
		return nil
	}
	id, err := ata.IdentifyATA(r.d)
	if err != nil {
		return nil // kein ATA-Laufwerk
	}
	h := sanitize.CheckHPA(r.d, id)
	if h.Error != "" {
		r.hpa = ui.N("nicht feststellbar")
		return nil
	}
	if !h.HPAActive {
		r.hpa = ui.N("keiner vorhanden")
		return nil
	}
	switch err := freeHPA(r.d, id, h); {
	case errors.Is(err, errReplug):
		return err
	case err != nil:
		ui.Warn("HPA konnte nicht entfernt werden: %v", err)
		r.hpa, r.hpaLeft = ui.N("aktiv – konnte nicht entfernt werden"), true
	default:
		ui.OK("Versteckter Bereich (HPA) entfernt – die volle native Kapazität wird überschrieben.")
		r.hpa = ui.N("entfernt, volle Kapazität überschrieben")
	}
	return nil
}

// prove sucht nach dem Überschreiben nach Dateiresten.
func (r *cleanRun) prove() {
	found, note := recoveryProof(r.d, 0, r.d.Size())
	r.proof = note
	if found == 0 {
		ui.OK("Gegenprobe bestanden: keine Dateireste mehr auffindbar.")
		return
	}
	r.proofFailed = true
	ui.Err("Gegenprobe: %s", note)
}

// recreate legt Partitionstabelle, eine Partition und das Dateisystem an. Ein Fehler hier ändert nichts daran, dass
// gelöscht ist: Das Zertifikat muss trotzdem entstehen, mit fehlgeschlagener Neuanlage.
func (r *cleanRun) recreate(kind string) {
	if kind != "gpt" && kind != "mbr" {
		kind = "gpt"
	}
	t := part.NewTable(r.d, kind)
	ty := ""
	if g, m := part.TypeForFS(fsDisplay(r.fs)); kind == "gpt" {
		ty = g
	} else {
		ty = fmt.Sprintf("0x%02x", m)
	}
	p, err := t.Add(0, 0, ty, r.label) // ganze Platte
	if err == nil {
		err = part.Write(r.d, t)
	}
	if err != nil {
		ui.Err("Partitionstabelle: %v", err)
		r.table = fmt.Sprintf(ui.N("nicht angelegt (%s)"), err)
		r.fsDone, r.fsFailed = ui.N("nicht angelegt"), true
		return
	}
	_ = disk.RereadPartitions(r.d)
	r.table = fmt.Sprintf(ui.N("%s mit einer Partition"), strings.ToUpper(kind))
	ui.OK("Neue %s geschrieben.", r.table)
	if err := formatPartition(r.d, r.inf, t, p, r.fs, r.label); err != nil {
		ui.Err("Formatieren: %v", err)
		r.fsDone, r.fsFailed = fmt.Sprintf(ui.N("nicht formatiert (%s)"), err), true
		return
	}
	r.fsDone = strings.ToLower(r.fs)
}

// certificate weist Löschung und Neuanlage getrennt aus; das Gesamtergebnis sagt nicht mehr, als belegt ist.
func (r *cleanRun) certificate(method string) *cert.Payload {
	p := cert.NewPayload("disk-clean", "Festplatten-Toolkit", fpt.Version)
	p.Device = deviceSection(r.d, r.inf)
	p.Standard = ui.N("Reinigung: vollständiges Überschreiben + Neuanlage (kein Einhängen, keine Ausführung)")
	p.Compliance = sanitizeCompliance("", "Clear")
	erase := ui.N("ERFOLGREICH – ganzes Laufwerk überschrieben und geprüft")
	switch {
	case r.proofFailed:
		erase = ui.N("FEHLGESCHLAGEN – die Gegenprobe fand noch Dateireste")
	case r.hpaLeft:
		erase = ui.N("TEILWEISE – sichtbarer Teil überschrieben, versteckter Bereich (HPA) nicht gelöscht")
	}
	recreate := fmt.Sprintf(ui.N("ERFOLGREICH – %s, %s"), r.table, r.fsDone)
	switch {
	case r.keepTable:
		recreate = ui.N("nicht verlangt (--keep-table)")
	case r.fsFailed:
		recreate = fmt.Sprintf(ui.N("FEHLGESCHLAGEN – Tabelle: %s, Dateisystem: %s"), r.table, r.fsDone)
	}
	p.Result = "ERFOLGREICH"
	switch {
	case r.proofFailed:
		p.Result = "FEHLGESCHLAGEN"
	case r.fsFailed || r.hpaLeft:
		p.Result = "TEILWEISE"
	}
	p.Summary = []cert.KV{
		{K: ui.N("Löschung"), V: erase},
		{K: ui.N("Neuanlage"), V: recreate},
		{K: ui.N("Überschrieben"), V: fmt.Sprintf(ui.N("%s über das ganze Laufwerk"), method)},
		{K: ui.N("Versteckte Bereiche (HPA)"), V: r.hpa},
		{K: ui.N("Nicht beschreibbare Sektoren"), V: fmt.Sprint(len(r.result.BadSectors))},
		{K: ui.N("Gegenprobe (Carving)"), V: r.proof},
		{K: ui.N("Neue Partitionstabelle"), V: r.table},
		{K: ui.N("Neues Dateisystem"), V: r.fsDone},
	}
	for _, w := range r.result.Warnings {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Einschränkung"), V: w})
	}
	return p
}

// outcome ist die Schlussmeldung; alles, was offen blieb, ist ein Fehler.
func (r *cleanRun) outcome() error {
	switch {
	case r.proofFailed:
		return fmt.Errorf("Reinigung nicht bestätigt: Die Gegenprobe fand noch Dateireste (%s) – Laufwerk prüfen (fpt hwtest) oder physisch vernichten", r.proof)
	case r.hpaLeft:
		return fmt.Errorf("Der sichtbare Teil ist überschrieben, aber ein versteckter Bereich (HPA) ließ sich nicht löschen (Zertifikat: TEILWEISE). Laufwerk direkt per SATA anschließen (nicht über USB) und noch einmal starten")
	case r.fsFailed:
		ui.Warn("Der Datenträger ist vollständig überschrieben und sauber, aber das neue Dateisystem fehlt – bitte mit „fpt part format“ oder beim Neuinstallieren anlegen.")
		return fmt.Errorf("Löschung erfolgreich, Neuanlage fehlgeschlagen (Zertifikat: TEILWEISE)")
	case r.keepTable:
		ui.OK("Fertig. Der Datenträger ist vollständig überschrieben und sauber (ohne neue Partition – z. B. für eine Neuinstallation).")
	default:
		ui.OK("Fertig. Der Datenträger ist überschrieben und neu angelegt – sauber und sofort nutzbar.")
	}
	return nil
}
