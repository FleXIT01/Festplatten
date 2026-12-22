package ata

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Security-Status (IDENTIFY Wort 128).
type Security struct {
	Supported         bool `json:"supported"`
	Enabled           bool `json:"enabled"`
	Locked            bool `json:"locked"`
	Frozen            bool `json:"frozen"`
	CountExpired      bool `json:"count_expired"`
	EnhancedSupported bool `json:"enhanced_supported"`
	MasterMaximum     bool `json:"master_maximum"`
	NormalEraseMin    int  `json:"normal_erase_minutes"`
	EnhancedEraseMin  int  `json:"enhanced_erase_minutes"`
}

// SanitizeCaps beschreibt den ATA-Sanitize-Funktionsumfang.
type SanitizeCaps struct {
	Supported bool `json:"supported"`
	Crypto    bool `json:"crypto_scramble"`
	Overwrite bool `json:"overwrite"`
	Block     bool `json:"block_erase"`
}

// Identify enthält ausgewertete IDENTIFY-DEVICE-Daten.
type Identify struct {
	Model          string       `json:"model"`
	Serial         string       `json:"serial"`
	Firmware       string       `json:"firmware"`
	LBA48          bool         `json:"lba48"`
	Sectors        uint64       `json:"user_sectors"`
	LogicalSector  int          `json:"logical_sector"`
	PhysicalSector int          `json:"physical_sector"`
	RotationRate   int          `json:"rotation_rate"`
	HPASupported   bool         `json:"hpa_supported"`
	HPAEnabled     bool         `json:"hpa_enabled"`
	DCOSupported   bool         `json:"dco_supported"`
	AMACSupported  bool         `json:"amac_supported"`
	SMARTSupported bool         `json:"smart_supported"`
	SMARTEnabled   bool         `json:"smart_enabled"`
	TRIM           bool         `json:"trim"`
	Security       Security     `json:"security"`
	Sanitize       SanitizeCaps `json:"sanitize"`
	SATAGen        string       `json:"sata_gen,omitempty"`
	WWN            string       `json:"wwn,omitempty"`
	Raw            []byte       `json:"-"`
}

func eraseMinutes(w uint16) int {
	if w&0x8000 != 0 {
		return int(w&0x7fff) * 2
	}
	return int(w&0xff) * 2
}

// ParseIdentify wertet einen 512-Byte-IDENTIFY-Block aus.
// Kürzere Eingaben (abgeschnittene Antwort, fremde Quelle) werden mit Nullen aufgefüllt statt
// abzustürzen; fehlende Felder gelten dann als „nicht unterstützt“.
func ParseIdentify(b []byte) *Identify {
	if len(b) < 512 {
		c := make([]byte, 512)
		copy(c, b)
		b = c
	}
	id := &Identify{Raw: b}
	id.Serial = ataString(b[20:40])
	id.Firmware = ataString(b[46:54])
	id.Model = ataString(b[54:94])
	w := func(n int) uint16 { return word(b, n) }
	id.LBA48 = w(83)&(1<<10) != 0
	if id.LBA48 {
		id.Sectors = uint64(w(100)) | uint64(w(101))<<16 | uint64(w(102))<<32 | uint64(w(103))<<48
	}
	if id.Sectors == 0 {
		id.Sectors = uint64(w(60)) | uint64(w(61))<<16
	}
	id.LogicalSector, id.PhysicalSector = 512, 512
	if w106 := w(106); w106&0xC000 == 0x4000 {
		if w106&(1<<12) != 0 {
			id.LogicalSector = int(uint32(w(117))|uint32(w(118))<<16) * 2
		}
		if w106&(1<<13) != 0 {
			id.PhysicalSector = id.LogicalSector << (w106 & 0xf)
		} else {
			id.PhysicalSector = id.LogicalSector
		}
	}
	id.RotationRate = int(w(217))
	id.SMARTSupported = w(82)&1 != 0
	id.SMARTEnabled = w(85)&1 != 0
	id.HPASupported = w(82)&(1<<10) != 0
	id.HPAEnabled = w(85)&(1<<10) != 0
	id.DCOSupported = w(83)&(1<<11) != 0
	id.AMACSupported = w(119)&(1<<8) != 0
	id.TRIM = w(169)&1 != 0
	s := w(128)
	id.Security = Security{Supported: s&1 != 0, Enabled: s&2 != 0, Locked: s&4 != 0, Frozen: s&8 != 0,
		CountExpired: s&16 != 0, EnhancedSupported: s&32 != 0, MasterMaximum: s&(1<<8) != 0,
		NormalEraseMin: eraseMinutes(w(89)), EnhancedEraseMin: eraseMinutes(w(90))}
	sn := w(59)
	id.Sanitize = SanitizeCaps{Supported: sn&(1<<12) != 0, Crypto: sn&(1<<13) != 0, Overwrite: sn&(1<<14) != 0, Block: sn&(1<<15) != 0}
	switch {
	case w(76)&(1<<3) != 0:
		id.SATAGen = "SATA 6 Gb/s"
	case w(76)&(1<<2) != 0:
		id.SATAGen = "SATA 3 Gb/s"
	case w(76)&(1<<1) != 0:
		id.SATAGen = "SATA 1,5 Gb/s"
	}
	if w(87)&(1<<8) != 0 {
		id.WWN = fmt.Sprintf("%04x%04x%04x%04x", w(108), w(109), w(110), w(111))
	}
	return id
}

// IdentifyATA liest IDENTIFY DEVICE (0xEC).
func IdentifyATA(d disk.Device) (*Identify, error) {
	if d.IsFile() {
		return nil, ErrUnsupported
	}
	buf := make([]byte, 512)
	r := &Regs{Command: 0xEC, Count: 1, Device: 0xA0}
	if err := ataCmd(d.Fd(), r, false, DirIn, buf, shortTimeout, false); err != nil {
		return nil, err
	}
	if word(buf, 0)&0x8000 != 0 && word(buf, 0) != 0x848A {
		return nil, fmt.Errorf("kein ATA-Festplattengerät (ATAPI)")
	}
	allZero := true
	for _, c := range buf[54:94] {
		if c != 0 && c != ' ' {
			allZero = false
			break
		}
	}
	if allZero {
		return nil, fmt.Errorf("leere IDENTIFY-Antwort: %w", ErrUnsupported)
	}
	return ParseIdentify(buf), nil
}

// ---------- HPA / DCO / AMAC ----------

// ReadNativeMax liefert die native Sektoranzahl (inkl. versteckter HPA).
func ReadNativeMax(d disk.Device, id *Identify) (uint64, error) {
	var r Regs
	switch {
	case id.AMACSupported:
		r = Regs{Command: 0x78, Feature: 0x0000, Device: 0x40}
		if err := ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, true); err != nil {
			return 0, err
		}
	case id.LBA48:
		r = Regs{Command: 0x27, Device: 0x40}
		if err := ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, true); err != nil {
			return 0, err
		}
	default:
		r = Regs{Command: 0xF8, Device: 0x40}
		if err := ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, true); err != nil {
			return 0, err
		}
		r.LBA &= 0x0fffffff
	}
	if r.LBA == 0 {
		return 0, fmt.Errorf("Gerät lieferte keine native Maximaladresse (Adapter ohne Register-Rückgabe?)")
	}
	// Manche USB-Adapter geben nur die unteren 24 Bit zurück. Weniger als die sichtbare Größe kann nicht
	// stimmen – ohne diese Prüfung hieße es „keine HPA vorhanden“, obwohl niemand nachgesehen hat.
	if r.LBA+1 < id.Sectors {
		return 0, fmt.Errorf("Adapter liefert die native Kapazität nur verkürzt")
	}
	return r.LBA + 1, nil
}

// SetMaxSectors setzt die nutzbare Kapazität (HPA entfernen = native setzen).
func SetMaxSectors(d disk.Device, id *Identify, sectors uint64, permanent bool) error {
	if sectors == 0 {
		return fmt.Errorf("ungültige Sektoranzahl")
	}
	if id.AMACSupported {
		r := Regs{Command: 0x78, Feature: 0x0001, LBA: sectors - 1, Device: 0x40}
		return ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, false)
	}
	// Legacy-HPA: SET MAX muss direkt auf READ NATIVE MAX folgen
	if _, err := ReadNativeMax(d, id); err != nil {
		return err
	}
	var cnt uint16
	if permanent {
		cnt = 1
	}
	if id.LBA48 {
		r := Regs{Command: 0x37, LBA: sectors - 1, Count: cnt, Device: 0x40}
		return ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, false)
	}
	r := Regs{Command: 0xF9, LBA: sectors - 1, Count: cnt, Device: 0x40}
	return ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, false)
}

// DCOIdentify liefert die per DCO maximal mögliche Sektoranzahl.
func DCOIdentify(d disk.Device) (uint64, []byte, error) {
	buf := make([]byte, 512)
	r := Regs{Command: 0xB1, Feature: 0xC2, Count: 1, Device: 0xA0}
	if err := ataCmd(d.Fd(), &r, false, DirIn, buf, shortTimeout, false); err != nil {
		return 0, nil, err
	}
	max := binary.LittleEndian.Uint64(buf[6:14])
	return max + 1, buf, nil
}

// DCORestore setzt die DCO-Konfiguration auf Werkszustand zurück
// (gibt per DCO versteckte Kapazität und Funktionen frei).
func DCORestore(d disk.Device) error {
	r := Regs{Command: 0xB1, Feature: 0xC0, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, false)
}

// ---------- ATA Security ----------

func securityBlock(pw string, master, enhanced bool) []byte {
	b := make([]byte, 512)
	var w0 uint16
	if master {
		w0 |= 1
	}
	if enhanced {
		w0 |= 2
	}
	binary.LittleEndian.PutUint16(b, w0)
	copy(b[2:34], []byte(pw))
	return b
}

// SecuritySetPassword setzt ein (temporäres) Benutzerpasswort.
func SecuritySetPassword(d disk.Device, pw string, master bool) error {
	r := Regs{Command: 0xF1, Count: 1, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirOut, securityBlock(pw, master, false), shortTimeout, false)
}

// SecurityDisablePassword entfernt das Passwort wieder.
func SecurityDisablePassword(d disk.Device, pw string, master bool) error {
	r := Regs{Command: 0xF6, Count: 1, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirOut, securityBlock(pw, master, false), shortTimeout, false)
}

// SecurityUnlock entsperrt ein gesperrtes Laufwerk.
func SecurityUnlock(d disk.Device, pw string, master bool) error {
	r := Regs{Command: 0xF2, Count: 1, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirOut, securityBlock(pw, master, false), shortTimeout, false)
}

// SecurityErase führt SECURITY ERASE PREPARE + UNIT aus (blockiert bis fertig).
func SecurityErase(d disk.Device, pw string, master, enhanced bool, timeout time.Duration) error {
	r := Regs{Command: 0xF3, Device: 0xA0}
	if err := ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, false); err != nil {
		return fmt.Errorf("ERASE PREPARE: %v", err)
	}
	r = Regs{Command: 0xF4, Count: 1, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirOut, securityBlock(pw, master, enhanced), timeout, false)
}

// ---------- ATA Sanitize ----------

// ATASanitize startet CRYPTO SCRAMBLE ("crypto"), BLOCK ERASE ("block") oder OVERWRITE ("overwrite").
func ATASanitize(d disk.Device, kind string, owPasses int, pattern uint32) error {
	var r Regs
	switch kind {
	case "crypto":
		r = Regs{Command: 0xB4, Feature: 0x0011, LBA: 0x43727970, Device: 0x40}
	case "block":
		r = Regs{Command: 0xB4, Feature: 0x0012, LBA: 0x426B4572, Device: 0x40}
	case "overwrite":
		if owPasses < 1 || owPasses > 16 {
			return fmt.Errorf("ATA Sanitize Overwrite: %d Durchgänge nicht möglich (erlaubt 1 bis 16)", owPasses)
		}
		// OVERWRITE COUNT hat 4 Bit; 0 bedeutet laut ACS-3 16 Durchgänge – daher 16 & 0xf = 0.
		r = Regs{Command: 0xB4, Feature: 0x0014, LBA: 0x4F57<<32 | uint64(pattern), Count: uint16(owPasses & 0xf), Device: 0x40}
	default:
		return fmt.Errorf("unbekannte Sanitize-Art %q", kind)
	}
	return ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, false)
}

// SanitizeProgress beschreibt den Fortschritt eines Sanitize-Vorgangs.
type SanitizeProgress struct {
	InProgress bool
	Completed  bool
	Failed     bool
	Frozen     bool
	Percent    float64
}

// ATASanitizeStatus fragt SANITIZE STATUS EXT ab.
func ATASanitizeStatus(d disk.Device) (SanitizeProgress, error) {
	r := Regs{Command: 0xB4, Feature: 0x0000, Device: 0x40}
	err := ataCmd(d.Fd(), &r, true, DirNone, nil, shortTimeout, true)
	p := SanitizeProgress{}
	if err != nil {
		if ae, ok := err.(*ATAError); ok && ae.Err&0x04 != 0 {
			p.Failed = true
			return p, nil
		}
		return p, err
	}
	p.Completed = r.Count&(1<<15) != 0
	p.InProgress = r.Count&(1<<14) != 0
	p.Frozen = r.Count&(1<<13) != 0
	p.Percent = float64(r.LBA&0xffff) * 100 / 65536
	return p, nil
}

// ---------- ATA SMART ----------

const smartLBA = 0xC24F00

// SMARTReadData liest die SMART-Attributtabelle (512 Byte).
func SMARTReadData(d disk.Device) ([]byte, error) {
	buf := make([]byte, 512)
	r := Regs{Command: 0xB0, Feature: 0xD0, Count: 1, LBA: smartLBA, Device: 0xA0}
	return buf, ataCmd(d.Fd(), &r, false, DirIn, buf, shortTimeout, false)
}

// SMARTReadThresholds liest die Schwellwerte.
func SMARTReadThresholds(d disk.Device) ([]byte, error) {
	buf := make([]byte, 512)
	r := Regs{Command: 0xB0, Feature: 0xD1, Count: 1, LBA: smartLBA, Device: 0xA0}
	return buf, ataCmd(d.Fd(), &r, false, DirIn, buf, shortTimeout, false)
}

// SMARTReturnStatus liefert false, wenn ein Schwellwert überschritten wurde.
func SMARTReturnStatus(d disk.Device) (bool, error) {
	r := Regs{Command: 0xB0, Feature: 0xDA, LBA: smartLBA, Device: 0xA0}
	if err := ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, true); err != nil {
		return true, err
	}
	mid, high := byte(r.LBA>>8), byte(r.LBA>>16)
	if mid == 0xF4 && high == 0x2C {
		return false, nil
	}
	return true, nil
}

// SMARTEnable aktiviert SMART.
func SMARTEnable(d disk.Device) error {
	r := Regs{Command: 0xB0, Feature: 0xD8, LBA: smartLBA, Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, false)
}

// SMARTSelfTest startet einen Selbsttest (1=kurz, 2=lang, 3=Transport, 127=Abbruch).
func SMARTSelfTest(d disk.Device, sub byte) error {
	r := Regs{Command: 0xB0, Feature: 0xD4, LBA: smartLBA | uint64(sub), Device: 0xA0}
	return ataCmd(d.Fd(), &r, false, DirNone, nil, shortTimeout, false)
}

// SMARTReadLog liest ein SMART-Log (z. B. 0x06 Selbsttest, 0x01 Fehler).
func SMARTReadLog(d disk.Device, log byte, sectors int) ([]byte, error) {
	buf := make([]byte, 512*sectors)
	r := Regs{Command: 0xB0, Feature: 0xD5, Count: uint16(sectors), LBA: smartLBA | uint64(log), Device: 0xA0}
	return buf, ataCmd(d.Fd(), &r, false, DirIn, buf, shortTimeout, false)
}

// ATACommand erlaubt fortgeschrittenen Nutzern beliebige Befehle.
func ATACommand(d disk.Device, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration) error {
	return ataCmd(d.Fd(), r, ext, dir, data, timeout, true)
}

// ---------- SCSI Sanitize ----------

// SCSISanitize sendet SANITIZE (0x48): "overwrite", "block", "crypto", "exit".
func SCSISanitize(d disk.Device, kind string, passes int) error {
	sa := map[string]byte{"overwrite": 1, "block": 2, "crypto": 3, "exit": 0x1f}[kind]
	if sa == 0 {
		return fmt.Errorf("unbekannte Sanitize-Art %q", kind)
	}
	cdb := make([]byte, 10)
	cdb[0] = 0x48
	cdb[1] = sa | 1<<5 // IMMED
	var data []byte
	dir := DirNone
	if sa == 1 {
		if passes < 1 || passes > 31 {
			return fmt.Errorf("SCSI Sanitize Overwrite: %d Durchgänge nicht möglich (erlaubt 1 bis 31)", passes)
		}
		data = make([]byte, 8)
		data[0] = byte(passes)
		binary.BigEndian.PutUint16(data[2:], 4)
		dir = DirOut
		binary.BigEndian.PutUint16(cdb[7:], uint16(len(data)))
	}
	_, err := SCSI(d.Fd(), cdb, dir, data, time.Minute)
	return err
}

// SCSISanitizeSupported fragt per REPORT SUPPORTED OPERATION CODES (MAINTENANCE IN 0xA3/0x0C), ob das
// Gerät SANITIZE mit der Dienstaktion kind („overwrite“, „block“, „crypto“) kann. known=false heißt: Das
// Gerät beantwortet die Frage nicht (häufig bei USB-Brücken) – dann ist es weder bestätigt noch ausgeschlossen.
func SCSISanitizeSupported(d disk.Device, kind string) (supported, known bool) {
	sa := map[string]uint16{"overwrite": 1, "block": 2, "crypto": 3}[kind]
	if sa == 0 {
		return false, false
	}
	cdb := make([]byte, 12)
	cdb[0] = 0xA3
	cdb[1] = 0x0C
	cdb[2] = 0x02 // Meldeoption 010: Befehl samt Dienstaktion
	cdb[3] = 0x48 // SANITIZE
	binary.BigEndian.PutUint16(cdb[4:], sa)
	buf := make([]byte, 64)
	binary.BigEndian.PutUint32(cdb[6:], uint32(len(buf)))
	if _, err := SCSI(d.Fd(), cdb, DirIn, buf, shortTimeout); err != nil {
		return false, false
	}
	return rsocSupport(buf)
}

// rsocSupport wertet das SUPPORT-Feld einer REPORT-SUPPORTED-OPERATION-CODES-Antwort (Meldeoption 1/2) aus:
// 011/101 unterstützt, 001 nicht unterstützt, 000 „keine Auskunft“.
func rsocSupport(b []byte) (supported, known bool) {
	if len(b) < 2 {
		return false, false
	}
	switch b[1] & 0x07 {
	case 0x03, 0x05:
		return true, true
	case 0x01:
		return false, true
	}
	return false, false
}

// SCSISanitizeProgress liest den Fortschritt per REQUEST SENSE.
func SCSISanitizeProgress(d disk.Device) (SanitizeProgress, error) {
	cdb := []byte{0x03, 0, 0, 0, 252, 0}
	buf := make([]byte, 252)
	_, err := SCSI(d.Fd(), cdb, DirIn, buf, shortTimeout)
	if err != nil {
		return SanitizeProgress{}, err
	}
	return scsiSanitizeState(buf)
}

// scsiSanitizeState wertet die REQUEST-SENSE-Antwort während bzw. nach SANITIZE aus (SBC-4):
// „läuft“ = NOT READY 04/1B (mit Fortschritt), „fehlgeschlagen“ = 31/03. Als fertig gilt nur eine
// Antwort ohne Fehlerzustand (NO SENSE, RECOVERED ERROR, UNIT ATTENTION). Alles andere – etwa
// NOT READY ohne Medium, MEDIUM/HARDWARE ERROR oder eine ungültige Antwort – ist ein Fehler und
// wird nie als abgeschlossene Löschung gemeldet.
func scsiSanitizeState(buf []byte) (SanitizeProgress, error) {
	p := SanitizeProgress{}
	if len(buf) < 3 {
		return p, fmt.Errorf("Sanitize-Status: Antwort des Laufwerks zu kurz")
	}
	rc := buf[0] & 0x7f
	if rc != 0x70 && rc != 0x71 && rc != 0x72 && rc != 0x73 {
		return p, fmt.Errorf("Sanitize-Status: ungültige Antwort des Laufwerks (Antwortcode %#02x)", rc)
	}
	key, asc, ascq := parseSense(buf)
	switch {
	case asc == 0x31 && ascq == 0x03:
		p.Failed = true
		return p, nil
	case key == 0x2 && asc == 0x04:
		// NOT READY „wird bereit“: 04/1B = Sanitize läuft; andere 04/xx (z. B. 04/01, 04/07) heißen
		// ebenfalls „noch beschäftigt“ – weiter warten, aber ohne Prozentangabe.
		p.InProgress = true
		if ascq == 0x1b {
			p.Percent = sensePercent(buf)
		}
		return p, nil
	case key == 0x0 || key == 0x1 || key == 0x6:
		p.Completed = true
		p.Percent = 100
		return p, nil
	}
	return p, fmt.Errorf("Sanitize-Status unklar: Laufwerk meldet Sense %#x/%#02x/%#02x – Löschung NICHT bestätigt", key, asc, ascq)
}

// sensePercent liest den Fortschritt (Sense Key Specific, SKSV) aus Fixed- oder Descriptor-Sense.
func sensePercent(buf []byte) float64 {
	rc := buf[0] & 0x7f
	if (rc == 0x70 || rc == 0x71) && len(buf) >= 18 && buf[15]&0x80 != 0 {
		return float64(binary.BigEndian.Uint16(buf[16:])) * 100 / 65536
	}
	if (rc == 0x72 || rc == 0x73) && len(buf) >= 8 {
		end := 8 + int(buf[7])
		if end > len(buf) {
			end = len(buf)
		}
		for i := 8; i+1 < end; {
			typ, l := buf[i], int(buf[i+1])
			if typ == 0x02 && l >= 6 && i+8 <= end && buf[i+4]&0x80 != 0 {
				return float64(binary.BigEndian.Uint16(buf[i+5:])) * 100 / 65536
			}
			i += 2 + l
		}
	}
	return 0
}
