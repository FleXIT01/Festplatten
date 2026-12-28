// Package sanitize steuert firmwarebasierte Löschverfahren (NIST 800-88 Purge):
// ATA Security Erase, ATA/NVMe/SCSI Sanitize, NVMe Format, TRIM sowie
// HPA/DCO-Erkennung und -Entfernung.
package sanitize

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// Option ist ein verfügbares Hardware-Löschverfahren.
type Option struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Available   bool   `json:"available"`
	Blocked     string `json:"blocked,omitempty"`
	Unverified  bool   `json:"unverified,omitempty"` // Gerät beantwortet die Frage nach dem Befehl nicht – erst ein Versuch zeigt es
	NIST        string `json:"nist"`                 // Clear / Purge
	Description string `json:"description"`
}

// Caps beschreibt die Fähigkeiten eines Laufwerks.
type Caps struct {
	Protocol   string              `json:"protocol"`
	Options    []Option            `json:"options"`
	Identify   *ata.Identify       `json:"identify,omitempty"`
	Controller *ata.NVMeController `json:"controller,omitempty"`
	HPA        *HPAInfo            `json:"hpa,omitempty"`
	Recommend  string              `json:"recommended"`
}

// HPAInfo beschreibt versteckte Bereiche.
type HPAInfo struct {
	UserSectors   uint64 `json:"user_sectors"`
	NativeSectors uint64 `json:"native_sectors"`
	DCOSectors    uint64 `json:"dco_sectors"`
	HPAActive     bool   `json:"hpa_active"`
	DCOActive     bool   `json:"dco_active"`
	SectorSize    int    `json:"sector_size"`
	Error         string `json:"error,omitempty"`
}

// Describe gibt eine kurze Beschreibung zurück.
func (h *HPAInfo) Describe() (hpa, dco string) {
	if h == nil {
		return "", ""
	}
	if h.Error != "" {
		return fmt.Sprintf(ui.N("nicht prüfbar: %s"), h.Error), ""
	}
	ss := uint64(h.SectorSize)
	if h.HPAActive {
		hpa = fmt.Sprintf(ui.N("AKTIV – %d Sektoren (%s) versteckt"), h.NativeSectors-h.UserSectors, ui.SI(int64((h.NativeSectors-h.UserSectors)*ss)))
	} else if h.NativeSectors > 0 {
		hpa = ui.N("nicht vorhanden")
	}
	if h.DCOActive {
		dco = fmt.Sprintf(ui.N("AKTIV – Kapazität per DCO von %s auf %s reduziert"), ui.SI(int64(h.DCOSectors*ss)), ui.SI(int64(h.NativeSectors*ss)))
	} else if h.DCOSectors > 0 {
		dco = ui.N("nicht verändert")
	}
	return
}

// Detect ermittelt die verfügbaren Verfahren.
func Detect(d disk.Device) (*Caps, error) {
	c := &Caps{}
	if d.IsFile() {
		return nil, fmt.Errorf("Hardware-Löschbefehle nur für echte Laufwerke")
	}
	if ctrl, err := ata.NVMeIdentifyController(d); err == nil {
		c.Protocol = "NVMe"
		c.Controller = ctrl
		win := runtime.GOOS == "windows"
		c.Options = []Option{
			{ID: "nvme-sanitize-crypto", Name: "NVMe Sanitize – Crypto Erase", Available: ctrl.SanitizeCrypto, NIST: "Purge",
				Description: "Verwirft den internen Schlüssel – alle Daten sofort unlesbar (Sekunden)"},
			{ID: "nvme-sanitize-block", Name: "NVMe Sanitize – Block Erase", Available: ctrl.SanitizeBlock, NIST: "Purge",
				Description: "Löscht alle NAND-Blöcke inkl. Reservebereich (Minuten)"},
			{ID: "nvme-sanitize-overwrite", Name: "NVMe Sanitize – Overwrite", Available: ctrl.SanitizeOverwr && !win, NIST: "Purge",
				Description: "Controller überschreibt alle Zellen"},
			{ID: "nvme-format-crypto", Name: "NVMe Format – Cryptographic Erase", Available: ctrl.FormatSupported && ctrl.FormatCrypto, NIST: "Purge",
				Description: "Format NVM mit Schlüsselvernichtung"},
			{ID: "nvme-format-erase", Name: "NVMe Format – User Data Erase", Available: ctrl.FormatSupported, NIST: "Clear/Purge (herstellerabhängig)",
				Description: "Format NVM mit Löschung der Nutzerdaten"},
		}
		if win {
			for i := range c.Options {
				if c.Options[i].ID == "nvme-format-crypto" || c.Options[i].ID == "nvme-format-erase" {
					c.Options[i].Description += " (Windows: über IOCTL_STORAGE_REINITIALIZE_MEDIA)"
				}
			}
		}
	} else if id, err := ata.IdentifyATA(d); err == nil {
		c.Protocol = "ATA"
		c.Identify = id
		sec := id.Security
		blocked := ""
		switch {
		case sec.Frozen:
			blocked = "Laufwerk ist 'frozen' (BIOS) – mit --unfreeze (Linux: Standby) oder Hot-Plug aufheben"
		case sec.Locked:
			blocked = "Laufwerk ist gesperrt (Passwort nötig)"
		case sec.CountExpired:
			blocked = "Passwortversuche aufgebraucht – Stromzyklus nötig"
		}
		c.Options = []Option{
			{ID: "ata-sanitize-crypto", Name: "ATA Sanitize – Crypto Scramble", Available: id.Sanitize.Crypto, NIST: "Purge",
				Description: "Wechselt den internen Schlüssel (Sekunden)"},
			{ID: "ata-sanitize-block", Name: "ATA Sanitize – Block Erase", Available: id.Sanitize.Block, NIST: "Purge",
				Description: "Löscht alle Flash-Blöcke inkl. Reserve"},
			{ID: "ata-sanitize-overwrite", Name: "ATA Sanitize – Overwrite", Available: id.Sanitize.Overwrite, NIST: "Purge",
				Description: "Firmware überschreibt alle Sektoren inkl. Reserve"},
			{ID: "ata-enhanced-erase", Name: "ATA Enhanced Security Erase", Available: sec.Supported && sec.EnhancedSupported, Blocked: blocked, NIST: "Purge",
				Description: fmt.Sprintf("Löscht inkl. neu zugewiesener Sektoren (geschätzt %s)", minutes(sec.EnhancedEraseMin))},
			{ID: "ata-secure-erase", Name: "ATA Security Erase", Available: sec.Supported, Blocked: blocked, NIST: "Purge (HDD) / Clear",
				Description: fmt.Sprintf("Firmware überschreibt alle Nutzersektoren (geschätzt %s)", minutes(sec.NormalEraseMin))},
		}
		c.HPA = CheckHPA(d, id)
	} else {
		c.Protocol = "SCSI/SAS"
		c.Options = []Option{
			{ID: "scsi-sanitize-crypto", Name: "SCSI Sanitize – Crypto Erase", Available: true, NIST: "Purge", Description: "Nur wenn vom Gerät unterstützt"},
			{ID: "scsi-sanitize-block", Name: "SCSI Sanitize – Block Erase", Available: true, NIST: "Purge", Description: "Nur wenn vom Gerät unterstützt"},
			{ID: "scsi-sanitize-overwrite", Name: "SCSI Sanitize – Overwrite", Available: true, NIST: "Purge", Description: "Nur wenn vom Gerät unterstützt"},
		}
		if !ata.Supported() {
			for i := range c.Options {
				c.Options[i].Available = false
				c.Options[i].Blocked = "Plattform erlaubt keine Laufwerksbefehle"
			}
		} else {
			// Nachfragen statt annehmen: kann das Gerät SANITIZE wirklich? (USB-Sticks fast nie)
			for i, kind := range []string{"crypto", "block", "overwrite"} {
				ok, known := ata.SCSISanitizeSupported(d, kind)
				switch {
				case known && !ok:
					c.Options[i].Available = false
				case known && ok:
					c.Options[i].Description = "vom Gerät bestätigt"
				default:
					c.Options[i].Unverified = true
					c.Options[i].Description = "Gerät beantwortet die Abfrage nicht – erst ein Löschversuch zeigt, ob es SANITIZE kann"
				}
			}
		}
	}
	c.Options = append(c.Options, Option{ID: "trim", Name: "TRIM/Discard des gesamten Laufwerks", Available: true, NIST: "– (kein Nachweis)",
		Description: "Gibt alle Blöcke frei; schnell, aber nicht zertifizierbar"})
	for _, o := range c.Options {
		if o.Available && o.Blocked == "" && o.ID != "trim" {
			c.Recommend = o.ID
			break
		}
	}
	return c, nil
}

func minutes(m int) string {
	if m <= 0 {
		return "unbekannt"
	}
	if m >= 508 {
		return "> 8 Stunden"
	}
	return fmt.Sprintf("%d min", m)
}

// CheckHPA prüft HPA und DCO.
func CheckHPA(d disk.Device, id *ata.Identify) *HPAInfo {
	h := &HPAInfo{UserSectors: id.Sectors, SectorSize: id.LogicalSector}
	if !id.HPASupported && !id.AMACSupported {
		h.NativeSectors = id.Sectors
	} else {
		n, err := ata.ReadNativeMax(d, id)
		if err != nil {
			h.Error = err.Error()
			return h
		}
		h.NativeSectors = n
		h.HPAActive = n > id.Sectors
	}
	if id.DCOSupported {
		if n, _, err := ata.DCOIdentify(d); err == nil && n > 1 {
			h.DCOSectors = n
			h.DCOActive = n > h.NativeSectors
		}
	}
	return h
}

// RemoveHPA stellt die native Kapazität her.
func RemoveHPA(d disk.Device, id *ata.Identify, h *HPAInfo, permanent bool) error {
	if !h.HPAActive {
		return nil
	}
	return ata.SetMaxSectors(d, id, h.NativeSectors, permanent)
}

// Unfreeze versucht unter Linux, den Frozen-Zustand per kurzem Suspend-to-RAM aufzuheben.
func Unfreeze(seconds int) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("automatisches Entfrieren nur unter Linux; alternativ SATA-Kabel im Betrieb kurz ab- und anstecken (Hot-Plug)")
	}
	if seconds < 3 {
		seconds = 5
	}
	wa := "/sys/class/rtc/rtc0/wakealarm"
	_ = os.WriteFile(wa, []byte("0"), 0)
	if err := os.WriteFile(wa, []byte(fmt.Sprintf("+%d", seconds)), 0); err != nil {
		return fmt.Errorf("RTC-Weckzeit setzen: %v", err)
	}
	ui.Info("System geht für %d s in Standby, um den Frozen-Zustand aufzuheben ...", seconds)
	if err := os.WriteFile("/sys/power/state", []byte("mem"), 0); err != nil {
		return fmt.Errorf("Standby fehlgeschlagen: %v", err)
	}
	time.Sleep(3 * time.Second)
	return nil
}

// Result eines Hardware-Löschvorgangs.
type Result struct {
	Method   string    `json:"method"`
	Name     string    `json:"name"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Success  bool      `json:"success"`
	Error    string    `json:"error,omitempty"`
	Log      []string  `json:"log"`
	// Refused: Das Gerät hat schon den Startbefehl als unbekannt abgelehnt (ILLEGAL REQUEST), es lief also nichts an.
	Refused bool `json:"-"`
	// Fingerabdruck-Kontrolle (RunVerified): geprüfte und unveränderte Stichproben
	Checked   int `json:"probe_checked,omitempty"`
	Unchanged int `json:"probe_unchanged,omitempty"`
	Markers   int `json:"probe_markers,omitempty"` // davon vorher geschriebene Zufallsmarker
}

// Run führt das gewählte Verfahren aus.
// CheckWholeDrive lehnt Partitionen ab: Löschbefehle der Firmware treffen immer das ganze Laufwerk.
func CheckWholeDrive(d disk.Device) error {
	if d.IsFile() || !disk.IsPartition(d.Path()) {
		return nil
	}
	return fmt.Errorf("%s ist nur ein Teil eines Laufwerks (Partition oder LVM). Löschbefehle der Firmware treffen immer das ganze Laufwerk mit allem, was darauf ist – dafür das Laufwerk selbst angeben, oder nur diesen Teil überschreiben (fpt wipe %s)", d.Path(), d.Path())
}

// Usable prüft, ob das Verfahren auf diesem Laufwerk laufen kann – bevor irgendetwas geschrieben wird.
func Usable(c *Caps, method string) (*Option, error) {
	if method == "auto" || method == "" {
		method = c.Recommend
	}
	for i := range c.Options {
		if o := &c.Options[i]; o.ID == method {
			switch {
			case !o.Available:
				return o, errors.New(o.Name + " wird vom Laufwerk nicht unterstützt")
			case o.Blocked != "":
				return o, errors.New(o.Blocked)
			}
			return o, nil
		}
	}
	return nil, fmt.Errorf("Verfahren %q für dieses Laufwerk nicht verfügbar", method)
}

// methodIDs sind alle Namen, die Detect vergibt (ohne TRIM).
var methodIDs = []string{"nvme-sanitize-crypto", "nvme-sanitize-block", "nvme-sanitize-overwrite", "nvme-format-crypto", "nvme-format-erase",
	"ata-sanitize-crypto", "ata-sanitize-block", "ata-sanitize-overwrite", "ata-enhanced-erase", "ata-secure-erase",
	"scsi-sanitize-crypto", "scsi-sanitize-block", "scsi-sanitize-overwrite"}

// CheckMethod lehnt Verfahrensnamen ab, die es nicht gibt (Tippfehler).
func CheckMethod(id string) error {
	if id == "auto" {
		return nil
	}
	for _, m := range methodIDs {
		if m == id {
			return nil
		}
	}
	return fmt.Errorf("unbekanntes Löschverfahren %q – möglich sind: auto, %s", id, strings.Join(methodIDs, ", "))
}

func Run(d disk.Device, c *Caps, method string, password string, owPasses int) *Result {
	if err := CheckWholeDrive(d); err != nil {
		return &Result{Method: method, Started: time.Now(), Finished: time.Now(), Error: err.Error()}
	}
	if method == "auto" || method == "" {
		method = c.Recommend
	}
	r := &Result{Method: method, Started: time.Now()}
	opt, err := Usable(c, method)
	if opt != nil {
		r.Name = opt.Name
	}
	if err != nil {
		r.Error = err.Error()
		return r
	}
	logf := func(f string, a ...interface{}) {
		r.Log = append(r.Log, time.Now().Format("15:04:05")+" "+fmt.Sprintf(f, a...))
		ui.Info(f, a...)
	}
	prog := ui.NewPercent(opt.Name)
	onProg := func(p ata.SanitizeProgress) { prog.Set(int64(p.Percent * 100)) }
	switch {
	case strings.HasPrefix(method, "nvme-sanitize-"):
		kind := strings.TrimPrefix(method, "nvme-sanitize-")
		logf("Sende NVMe Sanitize (%s) ...", kind)
		if err = ata.NVMeSanitize(d, kind, owPasses); err == nil {
			if runtime.GOOS == "windows" {
				logf("Windows-Treiber hat den Vorgang synchron abgeschlossen")
			} else {
				err = ata.WaitSanitize(func() (ata.SanitizeProgress, error) { return ata.NVMeSanitizeStatus(d) }, onProg, 48*time.Hour)
			}
		}
	case method == "nvme-format-crypto" || method == "nvme-format-erase":
		ses := 1
		if method == "nvme-format-crypto" {
			ses = 2
		}
		logf("Sende NVMe Format NVM (SES=%d) – kann einige Minuten dauern ...", ses)
		stop := ticker(prog, 10*time.Minute)
		err = ata.NVMeFormat(d, ses, -1)
		stop()
	case strings.HasPrefix(method, "ata-sanitize-"):
		kind := strings.TrimPrefix(method, "ata-sanitize-")
		logf("Sende ATA SANITIZE (%s) ...", kind)
		if err = ata.ATASanitize(d, kind, owPasses, 0); err == nil {
			err = ata.WaitSanitize(func() (ata.SanitizeProgress, error) { return ata.ATASanitizeStatus(d) }, onProg, 72*time.Hour)
		}
	case method == "ata-secure-erase" || method == "ata-enhanced-erase":
		err = securityErase(d, c.Identify, method == "ata-enhanced-erase", password, prog, logf)
	case strings.HasPrefix(method, "scsi-sanitize-"):
		kind := strings.TrimPrefix(method, "scsi-sanitize-")
		logf("Sende SCSI SANITIZE (%s) ...", kind)
		if err = ata.SCSISanitize(d, kind, owPasses); err != nil {
			var se *ata.SCSIError
			r.Refused = errors.As(err, &se) && se.Key == 0x5
		} else {
			err = ata.WaitSanitize(func() (ata.SanitizeProgress, error) { return ata.SCSISanitizeProgress(d) }, onProg, 72*time.Hour)
		}
	case method == "trim":
		logf("Sende TRIM/Discard für %s ...", ui.SI(d.Size()))
		const step = 1 << 30
		for off := int64(0); off < d.Size() && err == nil; off += step {
			n := int64(step)
			if d.Size()-off < n {
				n = d.Size() - off
			}
			err = disk.Discard(d, off, n, false)
			prog.Set(off * 10000 / d.Size())
		}
	default:
		err = fmt.Errorf("unbekanntes Verfahren")
	}
	if err == nil {
		prog.Set(10000)
	}
	prog.Finish()
	r.Finished = time.Now()
	if err != nil {
		r.Error = err.Error()
		logf("FEHLER: %v", err)
		return r
	}
	r.Success = true
	logf("Abgeschlossen nach %s", ui.Duration(r.Finished.Sub(r.Started)))
	return r
}

func ticker(p *ui.Progress, est time.Duration) func() {
	done := make(chan struct{})
	start := time.Now()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				v := int64(float64(time.Since(start)) / float64(est) * 10000)
				if v > 9900 {
					v = 9900
				}
				p.Set(v)
			}
		}
	}()
	return func() { close(done) }
}

func securityErase(d disk.Device, id *ata.Identify, enhanced bool, password string, prog *ui.Progress, logf func(string, ...interface{})) error {
	if id == nil {
		return fmt.Errorf("keine IDENTIFY-Daten")
	}
	userSetPW := false
	if id.Security.Enabled {
		if password == "" {
			return fmt.Errorf("Security ist bereits aktiv – vorhandenes Passwort mit --password angeben")
		}
	} else {
		if password == "" {
			password = "fpt"
		}
		logf("Setze temporäres Security-Passwort ...")
		if err := ata.SecuritySetPassword(d, password, false); err != nil {
			return fmt.Errorf("Passwort setzen: %v", err)
		}
		userSetPW = true
	}
	est := id.Security.NormalEraseMin
	if enhanced {
		est = id.Security.EnhancedEraseMin
	}
	timeout := 24 * time.Hour
	if est > 0 && est < 508 {
		timeout = time.Duration(est*2+60) * time.Minute
	}
	estDur := time.Duration(est) * time.Minute
	if estDur <= 0 {
		estDur = 2 * time.Hour
	}
	logf("Starte %s (geschätzte Dauer %s, Laufwerk ist währenddessen blockiert) ...",
		map[bool]string{true: "ENHANCED SECURITY ERASE", false: "SECURITY ERASE"}[enhanced], minutes(est))
	stop := ticker(prog, estDur)
	err := ata.SecurityErase(d, password, false, enhanced, timeout)
	stop()
	if err != nil {
		if userSetPW {
			logf("Fehler – entferne temporäres Passwort, damit das Laufwerk nicht gesperrt bleibt ...")
			if e2 := ata.SecurityDisablePassword(d, password, false); e2 != nil {
				logf("WARNUNG: Passwort konnte nicht entfernt werden (%v). Passwort lautet: %q", e2, password)
			}
		}
		return err
	}
	// Nach erfolgreichem Erase ist Security deaktiviert; zur Sicherheit prüfen
	if nid, err := ata.IdentifyATA(d); err == nil && nid.Security.Enabled {
		_ = ata.SecurityDisablePassword(d, password, false)
	}
	return nil
}
