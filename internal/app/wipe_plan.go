package app

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/sanitize"
	"github.com/flexit01/festplatten/internal/smart"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/wipe"
)

// Löschplan je Laufwerksart („--method auto“, Standard): Festplatten werden überschrieben,
// Flash-Speicher (SSD, NVMe, Hybridplatten-Cache) zuerst per Firmware gelöscht – nur so werden
// Reserve- und Over-Provisioning-Bereiche erfasst –, mit Kontrolle durch vorher geschriebene
// Marker. USB-Sticks und Speicherkarten haben keinen Löschbefehl: einmal überschreiben,
// vollständig prüfen, danach TRIM. Mehrfachdurchgänge bringen auf Flash keinen Gewinn.

// driveKind ist die Laufwerksart.
type driveKind struct {
	ID    string // hdd, sshd, ssd, usb-ssd, nvme, flash, file, unknown
	Name  string
	Flash bool // Flash-Speicher mit Reservebereichen (Überschreiben erreicht nicht alles)
}

var sshdModel = regexp.MustCompile(`(?i)SSHD|^ST\d+(LX|DX|LM)\d{3}|FireCuda.*(2\.5|3\.5)|MQ02ABD|WD\d+.*(BLHX|S1X)`)

func classifyDrive(d disk.Device, inf *disk.Info) (driveKind, *ata.Identify) {
	if d.IsFile() || inf.Transport == "file" {
		return driveKind{"file", "Image-Datei", false}, nil
	}
	if rc := disk.DetectRAIDController(inf); rc != nil && rc.Logical {
		return driveKind{"raid-volume", "Logisches Laufwerk eines RAID-Controllers", true}, nil
	}
	if inf.Transport == "nvme" {
		return driveKind{"nvme", "NVMe-SSD", true}, nil
	}
	if _, err := ata.NVMeIdentifyController(d); err == nil {
		return driveKind{"nvme", "NVMe-SSD", true}, nil
	}
	id, idErr := ata.IdentifyATA(d)
	rot, known := inf.Rotational, inf.RotationalKnown
	if idErr == nil && id.RotationRate != 0 && !known {
		rot, known = id.RotationRate != 1, true
	}
	model := inf.Model
	if idErr == nil && id.Model != "" {
		model = id.Model
	}
	if inf.Transport == "usb" {
		// USB meldet „drehend“ oft pauschal – maßgeblich ist, was das Laufwerk hinter dem Adapter selbst sagt
		switch {
		case idErr == nil && id.RotationRate > 1 && sshdModel.MatchString(model):
			return driveKind{"sshd", "Hybridfestplatte (SSHD, über USB)", true}, id
		case idErr == nil && id.RotationRate > 1:
			return driveKind{"hdd", "Festplatte (HDD, über USB)", false}, id
		case idErr == nil && (id.RotationRate == 1 || !(known && rot)):
			return driveKind{"usb-ssd", "SSD (über USB-Adapter)", true}, id
		case idErr == nil:
			return driveKind{"hdd", "Festplatte (HDD, über USB)", false}, id
		case inf.Removable || known && !rot:
			return driveKind{"flash", "USB-Stick / Speicherkarte", true}, nil
		}
		// Art nicht feststellbar: wie Flash behandeln (einmal überschreiben genügt auch einer Festplatte)
		return driveKind{"usb-unknown", "USB-Laufwerk (Art nicht feststellbar)", true}, nil
	}
	switch {
	case inf.Transport == "mmc":
		return driveKind{"flash", "Speicherkarte / eMMC", true}, nil
	case known && rot && sshdModel.MatchString(model):
		return driveKind{"sshd", "Hybridfestplatte (SSHD)", true}, id
	case known && rot:
		return driveKind{"hdd", "Festplatte (HDD)", false}, id
	case known && !rot && inf.Removable:
		return driveKind{"flash", "USB-Stick / Speicherkarte", true}, nil
	case known && !rot && idErr != nil:
		return driveKind{"ssd", "SSD / Flash-Laufwerk", true}, nil
	case known && !rot:
		return driveKind{"ssd", "SSD (SATA)", true}, id
	}
	return driveKind{"unknown", "unbekannte Laufwerksart", false}, id
}

// wipePlan beschreibt, was mit einem Laufwerk geschieht.
type wipePlan struct {
	Class       driveKind
	Hardware    string // Firmware-Löschverfahren (sanitize-ID), leer = keines
	HardwareN   string
	Overwrite   *wipe.Method
	Verify      wipe.VerifyMode
	Trim        bool // danach das ganze Laufwerk per TRIM freigeben
	RemoveHPA   bool
	Fallback    *wipePlan // wenn die Hardware-Löschung nicht klappt
	Notes       []string
	NoHWReason  string
	caps        *sanitize.Caps
	hpaActive   bool
	reallocated int64
	written     int64    // bisher vom Laufwerk geschriebene Bytes (SMART)
	Partial     [2]int64 // Teillöschung: [Start, Ende) in Bytes; {0,0} = ganzes Laufwerk
}

// restrictToRange macht aus einem Plan einen Teillöschungs-Plan. Firmware-Löschungen (Sanitize, Secure
// Erase, NVMe Format), TRIM über das Laufwerk und das Entfernen der HPA wirken immer auf das GANZE Gerät –
// bei einer Teillöschung sind sie deshalb ausgeschlossen. Übrig bleibt Überschreiben genau des Bereichs.
func (p *wipePlan) restrictToRange(start, end int64) *wipePlan {
	src := p
	if p.Overwrite == nil && p.Fallback != nil {
		src = p.Fallback
	}
	q := *src
	q.Hardware, q.HardwareN, q.Fallback = "", "", nil
	q.Trim, q.RemoveHPA = false, false
	if q.Overwrite == nil {
		m := wipe.Methods["random"]
		q.Overwrite = &m
	}
	if q.Verify == wipe.VerifyNone {
		q.Verify = wipe.VerifyLast
	}
	q.Partial = [2]int64{start, end}
	note := fmt.Sprintf("Teillöschung Byte %d–%d (%s): nur dieser Bereich wird überschrieben und geprüft (NIST „Clear“). "+
		"Firmware-Löschung, TRIM und HPA-Entfernung wirken auf das ganze Laufwerk und sind deshalb ausgeschlossen.", start, end, ui.SI(end-start))
	q.Notes = append([]string{note}, q.Notes...)
	return &q
}

// hwUsable liefert das beste Firmware-Löschverfahren (TRIM zählt nicht) oder den Grund, warum keines geht.
func hwUsable(c *sanitize.Caps, prefer []string) (id, name, why string) {
	if c == nil {
		return "", "", "Laufwerk nimmt keine Löschbefehle an (USB-Adapter, Kartenleser oder Treiber)"
	}
	opts := map[string]sanitize.Option{}
	for _, o := range c.Options {
		opts[o.ID] = o
	}
	order := prefer
	if len(order) == 0 {
		for _, o := range c.Options {
			order = append(order, o.ID)
		}
	}
	for _, k := range order {
		o, ok := opts[k]
		if !ok || k == "trim" || !o.Available {
			continue
		}
		if o.Blocked != "" {
			if why == "" {
				why = o.Blocked
			}
			continue
		}
		if k == "nvme-format-erase" { // herstellerabhängig, nur wenn nichts Besseres da ist
			if id == "" {
				id, name = k, o.Name
			}
			continue
		}
		if strings.HasPrefix(k, "scsi-") {
			return k, o.Name + " (wenn vom Gerät unterstützt)", ""
		}
		return k, o.Name, ""
	}
	if id != "" {
		return id, name, ""
	}
	if why == "" {
		why = "Laufwerk bietet keinen Firmware-Löschbefehl"
	}
	return "", "", why
}

// makeAutoPlan wählt das Vorgehen passend zur Laufwerksart.
func makeAutoPlan(d disk.Device, inf *disk.Info, vm wipe.VerifyMode) *wipePlan {
	cl, _ := classifyDrive(d, inf)
	if !d.IsFile() && disk.IsPartition(d.Path()) {
		return partitionPlan(cl, vm)
	}
	p := &wipePlan{Class: cl, Verify: vm, RemoveHPA: true}
	if !d.IsFile() {
		p.caps, _ = sanitize.Detect(d)
		if r, err := smart.Read(d); err == nil {
			p.reallocated, p.written = r.Reallocated, r.BytesWritten
		}
		p.hpaActive = p.caps != nil && p.caps.HPA != nil && p.caps.HPA.HPAActive
	}
	once := wipe.Methods["nist-random"]
	secure := wipe.Methods["fpt-secure"]
	switch cl.ID {
	case "hdd":
		p.Overwrite = &secure
		p.Notes = append(p.Notes, "Festplatte: Überschreiben erfasst den ganzen Nutzbereich; Mehrfachdurchgänge bringen bei heutigen Platten keinen Gewinn.")
		if p.reallocated > 0 {
			p.Notes = append(p.Notes, fmt.Sprintf("Umgeleitete (defekte) Sektoren: %d – sie können nicht überschrieben werden; für höchsten Schutzbedarf zusätzlich ATA Security Erase (fpt sanitize) oder physisch vernichten.", p.reallocated))
		}
	case "sshd":
		p.Hardware, p.HardwareN, p.NoHWReason = hwUsable(p.caps, []string{"ata-enhanced-erase", "ata-secure-erase", "ata-sanitize-crypto", "ata-sanitize-block", "ata-sanitize-overwrite"})
		p.Overwrite = &once
		p.Notes = append(p.Notes, "Hybridfestplatte: Die Firmware-Löschung leert auch den Flash-Cache, das Überschreiben danach wird vollständig geprüft.")
		if p.Hardware == "" {
			p.Notes = append(p.Notes, "Flash-Cache nicht sicher erfasst: "+p.NoHWReason)
		}
	case "ssd", "nvme", "usb-ssd":
		p.Hardware, p.HardwareN, p.NoHWReason = hwUsable(p.caps, []string{"nvme-sanitize-crypto", "nvme-sanitize-block", "ata-sanitize-crypto", "ata-sanitize-block",
			"nvme-format-crypto", "ata-enhanced-erase", "ata-secure-erase", "nvme-sanitize-overwrite", "ata-sanitize-overwrite", "scsi-sanitize-crypto", "scsi-sanitize-block", "nvme-format-erase"})
		fb := &wipePlan{Class: cl, Overwrite: &once, Verify: wipe.VerifyAll, Trim: true, RemoveHPA: true, hpaActive: p.hpaActive, reallocated: p.reallocated}
		fb.Notes = []string{"Ersatzweg: einmal mit Zufall überschrieben und vollständig geprüft, danach TRIM. Reserve- und Over-Provisioning-Bereiche der SSD sind damit NICHT erfasst (NIST „Clear“)."}
		fb.Notes = append(fb.Notes, flashHints(d, inf, p.NoHWReason)...)
		if p.Hardware == "" {
			fb.Notes = append([]string{"Keine Firmware-Löschung möglich: " + p.NoHWReason}, fb.Notes...)
			fb.caps, fb.written = p.caps, p.written
			return fb
		}
		p.Fallback = fb
		p.Notes = append(p.Notes, "Flash-Speicher: Die Firmware löscht alle Speicherzellen einschließlich Reserve- und Over-Provisioning-Bereich; vorher geschriebene Marker beweisen danach, dass wirklich gelöscht wurde.")
	case "raid-volume":
		p.Overwrite, p.Verify, p.Trim, p.RemoveHPA = &once, wipe.VerifyAll, false, false
		p.Notes = append(p.Notes, raidVolumeNotes(inf)...)
	case "flash", "usb-unknown":
		p.Overwrite, p.Verify, p.Trim, p.RemoveHPA = &once, wipe.VerifyAll, true, false
		p.Notes = append(p.Notes, "USB-Stick/Speicherkarte: Es gibt keinen Firmware-Löschbefehl. Einmal mit Zufall überschrieben und vollständig geprüft, danach TRIM (wenn unterstützt).",
			"Reservebereiche des Flash-Controllers sind NICHT erfasst (NIST „Clear“). Bei hohem Schutzbedarf physisch vernichten (DIN 66399, Klasse E).")
	default:
		p.Overwrite = &secure
	}
	return p
}

// partitionPlan: Nur überschreiben. Was die Firmware erledigt, träfe das ganze Laufwerk mit allen Partitionen.
func partitionPlan(cl driveKind, vm wipe.VerifyMode) *wipePlan {
	m := wipe.Methods["nist-random"]
	if cl.ID == "hdd" {
		m = wipe.Methods["fpt-secure"]
	}
	if cl.Flash {
		vm = wipe.VerifyAll
	}
	return &wipePlan{Class: cl, Overwrite: &m, Verify: vm, Trim: cl.Flash, Notes: []string{
		"Nur dieser Teil des Laufwerks: Firmware-Löschung und HPA-Entfernung wirken auf das ganze Laufwerk und sind deshalb ausgeschlossen (NIST „Clear“)."}}
}

// raidVolumeNotes erklärt, was beim Löschen eines logischen RAID-Laufwerks fehlt und wie man es besser macht.
func raidVolumeNotes(inf *disk.Info) []string {
	rc := disk.DetectRAIDController(inf)
	if rc == nil {
		return nil
	}
	n := []string{
		ui.Tf("Hardware-RAID (%s): Das Betriebssystem sieht nur das logische Laufwerk. Überschrieben und geprüft wird dessen ganzer Nutzbereich – NICHT erfasst sind Paritäts- und Metadatenbereiche des Controllers, Ersatzplatten (Hot Spare), umgeleitete Sektoren sowie Reservebereiche von SSDs. Firmware-Löschung, SMART und HPA/DCO erreichen die Platten nicht.", ui.T(rc.Family)),
		"Für ein Löschzertifikat je Platte (NIST „Purge“): Volume auflösen, Controller auf JBOD/HBA umstellen und jede Platte einzeln mit fpt löschen:",
	}
	for _, j := range rc.JBOD {
		n = append(n, "  "+j)
	}
	if rc.SMART != "" {
		n = append(n, ui.Tf("SMART der Einzelplatten: %s", rc.SMART))
	}
	return n
}

// flashHints: was man tun kann, wenn eine SSD keine Firmware-Löschung annimmt.
func flashHints(d disk.Device, inf *disk.Info, why string) []string {
	var h []string
	switch {
	case strings.Contains(why, "frozen"):
		h = append(h, "Tipp: „frozen“ hebt „fpt sanitize GERÄT --unfreeze“ (kurzer Standby) auf, oder das Laufwerk bei laufendem Rechner neu anstecken – dann erneut löschen.")
	case inf.Transport == "usb":
		h = append(h, "Tipp: Viele USB-Adapter lassen keine Löschbefehle durch – die SSD direkt per SATA bzw. M.2 anschließen (z. B. im fpt-Live-System) und erneut löschen.")
	}
	if !d.IsFile() {
		if oi, err := ata.OpalDiscovery(d); err == nil && oi != nil && len(oi.SSC) > 0 {
			h = append(h, "Selbstverschlüsselnde SSD (Opal): Der PSID-Werksreset vernichtet den Schlüssel – fpt opal GERÄT --psid-revert PSID (32 Zeichen vom Etikett).")
		}
	}
	return h
}

// manualPlan: ausdrücklich gewähltes Verfahren (wie bisher), optional mit Hardware-Löschung zuerst.
func manualPlan(d disk.Device, inf *disk.Info, m wipe.Method, vm wipe.VerifyMode, sanFirst, removeHPA bool) *wipePlan {
	cl, _ := classifyDrive(d, inf)
	part := !d.IsFile() && disk.IsPartition(d.Path())
	p := &wipePlan{Class: cl, Overwrite: &m, Verify: vm, RemoveHPA: removeHPA && !part}
	if !d.IsFile() && !part {
		if r, err := smart.Read(d); err == nil {
			p.reallocated, p.written = r.Reallocated, r.BytesWritten
		}
		if id, err := ata.IdentifyATA(d); err == nil {
			p.hpaActive = sanitize.CheckHPA(d, id).HPAActive
		}
		if sanFirst {
			p.caps, _ = sanitize.Detect(d)
			p.Hardware, p.HardwareN, p.NoHWReason = hwUsable(p.caps, nil)
		}
	}
	if cl.Flash && p.Hardware == "" {
		p.Notes = append(p.Notes, "Flash-Speicher nur überschrieben: Reserve- und Over-Provisioning-Bereiche sind NICHT erfasst (NIST „Clear“). Empfohlen: --method auto.")
	}
	return p
}

// hwClass: Stufe des Firmware-Verfahrens, wo sie nicht einfach „Purge“ ist. Das einfache Security Erase erfasst bei
// Flash-Speicher die Reservebereiche nicht zugesichert, NVMe Format hängt vom Hersteller ab.
func (p *wipePlan) hwClass() string {
	switch {
	case p.Hardware == "ata-secure-erase" && p.Class.Flash:
		return "Clear"
	case p.Hardware == "nvme-format-erase":
		return "Clear/Purge (herstellerabhängig)"
	}
	return ""
}

// nist liefert die erreichte Stufe nach NIST SP 800-88.
func (p *wipePlan) nist(hwOK bool) string {
	switch {
	case hwOK && p.hwClass() != "":
		return p.hwClass()
	case hwOK:
		return "Purge"
	case p.Class.ID == "raid-volume":
		return "Clear (nur der Nutzbereich des logischen RAID-Laufwerks)"
	case p.Class.ID == "hdd" || p.Class.ID == "file" || p.Class.ID == "unknown":
		return "Clear (bei Festplatten genügt Überschreiben für die Weitergabe)"
	}
	return "Clear"
}

// describe gibt den Plan als lesbare Schritte aus (Bildschirm: übersetzt; Zertifikat: describeDE).
func (p *wipePlan) describe() string { return p.steps(true) }

func (p *wipePlan) describeDE() string { return p.steps(false) }

func (p *wipePlan) steps(tr bool) string {
	f := fmt.Sprintf
	if tr {
		f = ui.Tf
	}
	var s []string
	if p.RemoveHPA && p.hpaActive {
		s = append(s, f("versteckten Bereich (HPA) freilegen"))
	}
	if p.Hardware != "" {
		s = append(s, f("Firmware-Löschung „%s“ mit Markerkontrolle", p.HardwareN))
	}
	if p.Overwrite != nil {
		name := p.Overwrite.Name
		if i := strings.LastIndex(name, " ("); i > 0 && strings.Contains(name[i:], "Durchg") {
			name = name[:i] // „Nullen (1 Durchgang)“: die Zahl folgt ohnehin
		}
		if len(p.Overwrite.Passes) == 1 {
			s = append(s, f("überschreiben: %s (1 Durchgang)", name))
		} else {
			s = append(s, f("überschreiben: %s (%d Durchgänge)", name, len(p.Overwrite.Passes)))
		}
	}
	if p.Trim {
		s = append(s, "TRIM")
	}
	return strings.Join(s, " → ")
}

// flashWear: Warnung vor Mehrfachdurchgängen auf Flash (Schreibmenge, bisheriger Verschleiß).
func flashWear(p *wipePlan, size int64) (string, bool) {
	if !p.Class.Flash || p.Overwrite == nil || len(p.Overwrite.Passes) <= 1 {
		return "", false
	}
	n := len(p.Overwrite.Passes)
	msg := ui.Tf("%s ist Flash-Speicher: Durchgänge: %d, geschrieben werden %s (%d × %s), bringen aber keinen Sicherheitsgewinn – die Reservebereiche erreicht kein Überschreiben.",
		p.Class.Name, n, ui.SI(int64(n)*size), n, ui.SI(size))
	if p.written > 0 {
		msg += " " + ui.Tf("Bisher hat das Laufwerk insgesamt %s geschrieben.", ui.SI(p.written))
	}
	return msg, true
}

// trimAll gibt das ganze Laufwerk per TRIM/Discard frei und meldet das Ergebnis.
func trimAll(d disk.Device) string {
	const step = 1 << 30
	for off := int64(0); off < d.Size(); off += step {
		n := int64(step)
		if d.Size()-off < n {
			n = d.Size() - off
		}
		if err := disk.Discard(d, off, n, false); err != nil {
			if off == 0 {
				return "vom Laufwerk bzw. Adapter nicht unterstützt"
			}
			return fmt.Sprintf("nach %s abgebrochen: %v", ui.SI(off), err)
		}
	}
	return "ganzes Laufwerk freigegeben"
}

// planSummary: was gelöscht und was nicht erfasst wurde – ehrlich, fürs Zertifikat.
func planSummary(orig, used *wipePlan, hw *sanitize.Result, hwOK bool, dev *cert.DeviceSection, level, trimNote, sample string) []cert.KV {
	kv := []cert.KV{{K: ui.N("Laufwerksart"), V: orig.Class.Name}}
	steps := used.describeDE()
	if used != orig {
		steps = fmt.Sprintf(ui.N("Firmware-Löschung fehlgeschlagen → %s"), steps)
	}
	kv = append(kv, cert.KV{K: ui.N("Vorgehen"), V: steps}, cert.KV{K: ui.N("NIST SP 800-88"), V: level})
	hidden := ui.N("nicht vorhanden bzw. nicht prüfbar")
	if dev != nil && dev.HPA != "" {
		hidden = dev.HPA
	}
	cover := ui.N("Nutzbereich: ja") + " · " + fmt.Sprintf(ui.N("versteckte Bereiche (HPA): %s"), hidden)
	if used.Partial != [2]int64{} {
		cover = fmt.Sprintf(ui.N("NUR Byte %d–%d (Teillöschung, %s)"), used.Partial[0], used.Partial[1], ui.SI(used.Partial[1]-used.Partial[0])) +
			" · " + ui.N("übriger Nutzbereich unverändert") + " · " + ui.N("versteckte Bereiche und Reserve: nicht erfasst")
	}
	switch {
	case hwOK && orig.hwClass() != "":
		cover += " · " + ui.N("Reserve-/Over-Provisioning-Bereiche: nicht zugesichert (hängt bei diesem Verfahren vom Hersteller ab)")
	case hwOK:
		cover += " · " + ui.N("Reserve-/Over-Provisioning-Bereiche: ja (Firmware-Löschung)")
	case orig.Class.Flash:
		cover += " · " + ui.N("Reserve-/Over-Provisioning-Bereiche: NEIN (nur überschrieben)")
	}
	kv = append(kv, cert.KV{K: ui.N("Erfasst"), V: cover})
	if orig.reallocated > 0 {
		v := fmt.Sprintf(ui.N("%d (nicht überschreibbar"), orig.reallocated)
		if hwOK {
			v += ui.N("; durch die Firmware-Löschung erfasst)")
		} else {
			v += ")"
		}
		kv = append(kv, cert.KV{K: ui.N("Umgeleitete Sektoren"), V: v})
	}
	if hw != nil && hw.Checked > 0 {
		kv = append(kv, cert.KV{K: ui.N("Markerkontrolle"), V: fmt.Sprintf(ui.N("%d Stellen geprüft (davon %d vorher geschriebene Zufallsmarker), %d unverändert"), hw.Checked, hw.Markers, hw.Unchanged)})
	}
	if sample != "" {
		kv = append(kv, cert.KV{K: ui.N("Nachkontrolle (Stichprobe)"), V: sample})
	}
	if trimNote != "" {
		kv = append(kv, cert.KV{K: ui.N("TRIM"), V: trimNote})
	}
	for _, n := range used.Notes {
		kv = append(kv, cert.KV{K: ui.N("Hinweis"), V: n})
	}
	return kv
}
