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
	if !ui.ConfirmDestructive("ALLE Daten auf "+inf.Path+" werden unwiederbringlich überschrieben", "REINIGEN") {
		return fmt.Errorf("abgebrochen")
	}

	// Versteckte Bereiche (HPA) einbeziehen, damit dort nichts überlebt.
	hpaNote := ui.N("nicht zutreffend")
	hpaLeft := false // versteckter Bereich bleibt ungelöscht
	if !d.IsFile() {
		if id, e := ata.IdentifyATA(d); e == nil {
			h := sanitize.CheckHPA(d, id)
			if h.Error != "" {
				hpaNote = ui.N("nicht feststellbar")
			} else if h.HPAActive {
				if e := freeHPA(d, id, h); errors.Is(e, errReplug) {
					return e
				} else if e == nil {
					ui.OK("Versteckter Bereich (HPA) entfernt – die volle native Kapazität wird überschrieben.")
					hpaNote = ui.N("entfernt, volle Kapazität überschrieben")
				} else {
					ui.Warn("HPA konnte nicht entfernt werden: %v", e)
					hpaNote = ui.N("aktiv – konnte nicht entfernt werden")
					hpaLeft = true
				}
			} else {
				hpaNote = ui.N("keiner vorhanden")
			}
		}
	}

	method := wipe.Methods["zero"]
	if *random {
		method = wipe.Methods["random"]
	}
	prog := ui.NewProgress("Überschreiben", d.Size())
	r := wipe.Run(d, wipe.Options{Method: method, Verify: wipe.VerifyLast, Progress: prog, Stop: &Stop})
	if !r.Success {
		return fmt.Errorf("Überschreiben fehlgeschlagen: %s", r.Error)
	}
	ui.OK("Ganzes Laufwerk überschrieben (%s, %d nicht beschreibbare Sektoren).", method.Name, len(r.BadSectors))

	proofNote := ui.N("nicht durchgeführt")
	proofFailed := false
	if *proof {
		found, note := recoveryProof(d, 0, d.Size())
		proofNote = note
		if found == 0 {
			ui.OK("Gegenprobe bestanden: keine Dateireste mehr auffindbar.")
		} else {
			proofFailed = true
			ui.Err("Gegenprobe: %s", note)
		}
	}

	fsDone := "—"
	tblDone := "—"
	fsFailed := false
	if !*keepTable {
		kind := strings.ToLower(*tableKind)
		if kind != "gpt" && kind != "mbr" {
			kind = "gpt"
		}
		t := part.NewTable(d, kind)
		ty := ""
		if g, m := part.TypeForFS(fsDisplay(*fsName)); kind == "gpt" {
			ty = g
		} else {
			ty = fmt.Sprintf("0x%02x", m)
		}
		p, err := t.Add(0, 0, ty, *label) // ganze Platte
		if err == nil {
			err = part.Write(d, t)
		}
		if err != nil {
			// Die Löschung ist geschehen – das Zertifikat muss trotzdem entstehen, mit fehlgeschlagener Neuanlage.
			ui.Err("Partitionstabelle: %v", err)
			tblDone = fmt.Sprintf(ui.N("nicht angelegt (%s)"), err)
			fsDone = ui.N("nicht angelegt")
			fsFailed = true
		} else {
			_ = disk.RereadPartitions(d)
			tblDone = fmt.Sprintf(ui.N("%s mit einer Partition"), strings.ToUpper(kind))
			ui.OK("Neue %s geschrieben.", tblDone)
			if err := formatPartition(d, inf, t, p, *fsName, *label); err != nil {
				ui.Err("Formatieren: %v", err)
				fsDone = fmt.Sprintf(ui.N("nicht formatiert (%s)"), err)
				fsFailed = true
			} else {
				fsDone = strings.ToLower(*fsName)
			}
		}
	}

	// Zertifikat
	cm := getCert()
	p := cert.NewPayload("disk-clean", "Festplatten-Toolkit", fpt.Version)
	p.Device = deviceSection(d, inf)
	p.Standard = ui.N("Reinigung: vollständiges Überschreiben + Neuanlage (kein Einhängen, keine Ausführung)")
	p.Compliance = sanitizeCompliance("", "Clear")
	// Löschung und Neuanlage getrennt ausweisen; das Gesamtergebnis sagt nicht mehr, als belegt ist.
	erase := ui.N("ERFOLGREICH – ganzes Laufwerk überschrieben und geprüft")
	if hpaLeft {
		erase = ui.N("TEILWEISE – sichtbarer Teil überschrieben, versteckter Bereich (HPA) nicht gelöscht")
	}
	if proofFailed {
		erase = ui.N("FEHLGESCHLAGEN – die Gegenprobe fand noch Dateireste")
	}
	recreate := fmt.Sprintf(ui.N("ERFOLGREICH – %s, %s"), tblDone, fsDone)
	switch {
	case *keepTable:
		recreate = ui.N("nicht verlangt (--keep-table)")
	case fsFailed:
		recreate = fmt.Sprintf(ui.N("FEHLGESCHLAGEN – Tabelle: %s, Dateisystem: %s"), tblDone, fsDone)
	}
	p.Result = "ERFOLGREICH"
	switch {
	case proofFailed:
		p.Result = "FEHLGESCHLAGEN"
	case fsFailed || hpaLeft:
		p.Result = "TEILWEISE"
	}
	p.Summary = []cert.KV{
		{K: ui.N("Löschung"), V: erase},
		{K: ui.N("Neuanlage"), V: recreate},
		{K: ui.N("Überschrieben"), V: fmt.Sprintf(ui.N("%s über das ganze Laufwerk"), method.Name)},
		{K: ui.N("Versteckte Bereiche (HPA)"), V: hpaNote},
		{K: ui.N("Nicht beschreibbare Sektoren"), V: fmt.Sprint(len(r.BadSectors))},
		{K: ui.N("Gegenprobe (Carving)"), V: proofNote},
		{K: ui.N("Neue Partitionstabelle"), V: tblDone},
		{K: ui.N("Neues Dateisystem"), V: fsDone},
	}
	for _, w := range r.Warnings {
		p.Summary = append(p.Summary, cert.KV{K: ui.N("Einschränkung"), V: w})
	}
	writeCert(cm, p)

	switch {
	case proofFailed:
		return fmt.Errorf("Reinigung nicht bestätigt: Die Gegenprobe fand noch Dateireste (%s) – Laufwerk prüfen (fpt hwtest) oder physisch vernichten", proofNote)
	case hpaLeft:
		return fmt.Errorf("Der sichtbare Teil ist überschrieben, aber ein versteckter Bereich (HPA) ließ sich nicht löschen (Zertifikat: TEILWEISE). Laufwerk direkt per SATA anschließen (nicht über USB) und noch einmal starten")
	case fsFailed:
		ui.Warn("Der Datenträger ist vollständig überschrieben und sauber, aber das neue Dateisystem fehlt – bitte mit „fpt part format“ oder beim Neuinstallieren anlegen.")
		return fmt.Errorf("Löschung erfolgreich, Neuanlage fehlgeschlagen (Zertifikat: TEILWEISE)")
	case *keepTable:
		ui.OK("Fertig. Der Datenträger ist vollständig überschrieben und sauber (ohne neue Partition – z. B. für eine Neuinstallation).")
	default:
		ui.OK("Fertig. Der Datenträger ist überschrieben und neu angelegt – sauber und sofort nutzbar.")
	}
	return nil
}
