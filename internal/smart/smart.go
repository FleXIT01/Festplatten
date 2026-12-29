// Package smart liest und bewertet SMART-/Health-Daten von ATA- und
// NVMe-Laufwerken direkt über Pass-Through-Befehle.
package smart

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"sort"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
)

// Attr ist ein ATA-SMART-Attribut.
type Attr struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Current   int    `json:"current"`
	Worst     int    `json:"worst"`
	Threshold int    `json:"threshold"`
	Raw       uint64 `json:"raw"`
	RawText   string `json:"raw_text"`
	Prefail   bool   `json:"prefail"`
	Status    string `json:"status"` // OK, WARNUNG, FEHLER
}

// Report ist das Ergebnis einer SMART-Auswertung.
type Report struct {
	Device          string               `json:"device"`
	Model           string               `json:"model"`
	Serial          string               `json:"serial"`
	Firmware        string               `json:"firmware"`
	Protocol        string               `json:"protocol"`
	Health          string               `json:"health"`
	HealthPct       int                  `json:"health_percent"`
	Reasons         []string             `json:"reasons,omitempty"`
	TemperatureC    int                  `json:"temperature_c"`
	PowerOnHours    int64                `json:"power_on_hours"`
	PowerCycles     int64                `json:"power_cycles"`
	BytesWritten    int64                `json:"bytes_written"`
	BytesRead       int64                `json:"bytes_read"`
	Reallocated     int64                `json:"reallocated_sectors"`
	Pending         int64                `json:"pending_sectors"`
	Uncorrect       int64                `json:"uncorrectable_sectors"`
	CRCErrors       int64                `json:"crc_errors"`
	SmartPassed     *bool                `json:"smart_passed,omitempty"`
	Attrs           []Attr               `json:"attributes,omitempty"`
	NVMe            *ata.NVMeSMART       `json:"nvme,omitempty"`
	Identify        *ata.Identify        `json:"identify,omitempty"`
	Controller      *ata.NVMeController  `json:"nvme_controller,omitempty"`
	Note            string               `json:"note,omitempty"`
	Family          string               `json:"family,omitempty"`           // aus der Laufwerksdatenbank
	FirmwareWarning string               `json:"firmware_warning,omitempty"` // bekannter Firmware-Fehler
	Bridge          string               `json:"usb_bridge,omitempty"`       // NVMe-SSD im USB-Gehäuse: Brückenchip
	NVMeErrors      []ata.NVMeErrorEntry `json:"nvme_errors,omitempty"`      // Fehlerprotokoll (neueste zuerst)
}

// Attributnamen (deutsch).
var names = map[int]string{
	1: "Lesefehlerrate", 2: "Durchsatzleistung", 3: "Anlaufzeit", 4: "Start/Stopp-Zähler", 5: "Neu zugewiesene Sektoren",
	7: "Suchfehlerrate", 8: "Suchzeit-Leistung", 9: "Betriebsstunden", 10: "Anlauf-Wiederholungen", 11: "Kalibrierungs-Wiederholungen",
	12: "Einschaltvorgänge", 13: "Soft-Lesefehlerrate", 22: "Heliumstand", 170: "Verfügbarer Reservebereich", 171: "Programmierfehler",
	172: "Löschfehler", 173: "Wear-Leveling-Zähler", 174: "Unerwartete Stromausfälle", 175: "Stromausfallschutz-Fehler",
	176: "Löschfehler (Chip)", 177: "Wear-Leveling-Zähler", 178: "Reserveblöcke genutzt (Chip)", 179: "Reserveblöcke genutzt (gesamt)",
	180: "Unbenutzte Reserveblöcke", 181: "Programmierfehler gesamt", 182: "Löschfehler gesamt", 183: "Laufzeit-Bad-Blocks / SATA-Downshift",
	184: "End-to-End-Fehler", 187: "Gemeldete unkorrigierbare Fehler", 188: "Befehls-Zeitüberschreitungen", 189: "Hochflug-Schreibvorgänge",
	190: "Luftstrom-Temperatur", 191: "Erschütterungsfehler", 192: "Notparkvorgänge", 193: "Lade-/Entladezyklen", 194: "Temperatur",
	195: "ECC-korrigierte Fehler", 196: "Neuzuweisungs-Ereignisse", 197: "Schwebende Sektoren", 198: "Nicht korrigierbare Sektoren (offline)",
	199: "UDMA-CRC-Fehler (Kabel)", 200: "Schreibfehlerrate", 201: "Soft-Lesefehler", 202: "Verbleibende Lebensdauer (%)",
	206: "Flughöhe", 210: "Vibration beim Schreiben", 220: "Plattenverschiebung", 222: "Ladestunden", 223: "Lade-Wiederholungen",
	225: "Lade-/Entladezyklen (Host)", 226: "Ladezeit", 230: "GMR-Kopf-Amplitude / Lebensdauer", 231: "SSD-Restlebensdauer", 232: "Reservebereich verfügbar",
	233: "Medien-Verschleißindikator", 234: "Durchschnittliche Löschungen", 235: "Gute Blöcke / Stromausfall-Wiederherstellungen",
	240: "Kopf-Flugstunden", 241: "Geschriebene LBAs gesamt", 242: "Gelesene LBAs gesamt", 243: "Geschriebene LBAs (erweitert)",
	244: "Gelesene LBAs (erweitert)", 246: "Host-Schreibvorgänge gesamt", 247: "Host-Schreibseiten", 248: "FTL-Schreibseiten",
	249: "NAND-Schreibvorgänge (GiB)", 250: "Lesefehler-Wiederholungen", 251: "Mindest-Reservebereich", 252: "Neu erkannte Bad Blocks",
	254: "Freifall-Schutz",
}

// Name liefert den deutschen Attributnamen.
func Name(id int) string {
	if n, ok := names[id]; ok {
		return n
	}
	return fmt.Sprintf("Herstellerspezifisch %d", id)
}

// ParseATA wertet SMART-Daten und Schwellwerte aus.
func ParseATA(data, thresh []byte) []Attr {
	th := map[int]int{}
	if len(thresh) >= 362 {
		for i := 0; i < 30; i++ {
			e := thresh[2+12*i:]
			if e[0] != 0 {
				th[int(e[0])] = int(e[1])
			}
		}
	}
	var out []Attr
	for i := 0; i < 30; i++ {
		e := data[2+12*i:]
		id := int(e[0])
		if id == 0 {
			continue
		}
		flags := binary.LittleEndian.Uint16(e[1:])
		raw := uint64(e[5]) | uint64(e[6])<<8 | uint64(e[7])<<16 | uint64(e[8])<<24 | uint64(e[9])<<32 | uint64(e[10])<<40
		a := Attr{ID: id, Name: Name(id), Current: int(e[3]), Worst: int(e[4]), Threshold: th[id], Raw: raw, Prefail: flags&1 != 0, Status: "OK"}
		a.RawText = fmt.Sprintf("%d", raw)
		switch id {
		case 9:
			a.RawText = fmt.Sprintf("%d h", raw&0xffffffff)
		case 190, 194:
			a.RawText = fmt.Sprintf("%d °C", raw&0xff)
			if mn, mx := (raw>>16)&0xff, (raw>>32)&0xff; mx > 0 && mx < 150 && mn < mx {
				a.RawText += fmt.Sprintf(" (min %d, max %d)", mn, mx)
			}
		}
		if a.Threshold > 0 && a.Current <= a.Threshold {
			a.Status = "FEHLER"
		} else if (id == 5 || id == 197 || id == 198 || id == 196 || id == 187) && raw > 0 {
			a.Status = "WARNUNG"
		}
		out = append(out, a)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

func boolp(b bool) *bool { return &b }

func bigToInt64(b *big.Int) int64 {
	if b == nil {
		return 0
	}
	if !b.IsInt64() {
		return 1<<63 - 1
	}
	return b.Int64()
}

// Read liest SMART-Daten des Geräts (ATA oder NVMe).
func Read(d disk.Device) (*Report, error) {
	r := &Report{Device: d.Path(), HealthPct: -1, Health: "UNBEKANNT", TemperatureC: -1}
	if d.IsFile() {
		return nil, fmt.Errorf("SMART ist nur für echte Laufwerke verfügbar")
	}
	if c, err := ata.NVMeIdentifyController(d); err == nil {
		r.Protocol = "NVMe"
		r.Controller = c
		r.Model, r.Serial, r.Firmware = c.Model, c.Serial, c.Firmware
		s, err := ata.NVMeReadSMART(d)
		if err != nil {
			return r, fmt.Errorf("NVMe-Health-Log: %v", err)
		}
		r.NVMe = s
		if c.ErrLogEntries > 0 {
			if el, err := ata.NVMeErrorLog(d, c.ErrLogEntries); err == nil {
				r.NVMeErrors = el
			}
		}
		evalNVMe(r)
		return r, nil
	}
	// NVMe-SSD im USB-Gehäuse: über den Brückenchip (JMicron, ASMedia, Realtek)
	if b, name := ata.DetectBridge(d); b != ata.BridgeNone {
		if c, err := ata.BridgeIdentifyController(d, b); err == nil {
			r.Protocol, r.Bridge, r.Controller = "NVMe", name, c
			r.Model, r.Serial, r.Firmware = c.Model, c.Serial, c.Firmware
			s, err := ata.BridgeReadSMART(d, b)
			if err != nil {
				return r, fmt.Errorf("NVMe-Health-Log über %s: %v", name, err)
			}
			r.NVMe = s
			if c.ErrLogEntries > 0 {
				if el, err := ata.BridgeErrorLog(d, b, c.ErrLogEntries); err == nil {
					r.NVMeErrors = el
				}
			}
			evalNVMe(r)
			return r, nil
		}
	}
	id, err := ata.IdentifyATA(d)
	if err != nil {
		if fb, ferr := fallback(d, r); ferr == nil {
			return fb, nil
		}
		return nil, fmt.Errorf("Dieses Gerät gibt keine Gesundheitswerte heraus. Der Laufwerks-Check geht trotzdem (%v)", err)
	}
	r.Protocol = "ATA"
	r.Identify = id
	r.Model, r.Serial, r.Firmware = id.Model, id.Serial, id.Firmware
	if !id.SMARTSupported {
		r.Note = "Laufwerk unterstützt kein SMART"
		return r, nil
	}
	if !id.SMARTEnabled {
		_ = ata.SMARTEnable(d)
	}
	data, err := ata.SMARTReadData(d)
	if err != nil {
		return r, fmt.Errorf("SMART READ DATA: %v", err)
	}
	th, _ := ata.SMARTReadThresholds(d)
	r.Attrs = ParseATA(data, th)
	if ok, err := ata.SMARTReturnStatus(d); err == nil {
		r.SmartPassed = boolp(ok)
	}
	evalATA(r, id)
	return r, nil
}

func evalATA(r *Report, id *ata.Identify) {
	health := 0 // 0 gut, 1 vorsicht, 2 schlecht
	bump := func(l int, why string) {
		if l > health {
			health = l
		}
		r.Reasons = append(r.Reasons, why)
	}
	if r.SmartPassed != nil && !*r.SmartPassed {
		bump(2, "SMART-Gesamtstatus: FEHLGESCHLAGEN (Ausfall vorhergesagt)")
	}
	ssd := id.RotationRate == 1
	sectorBytes := int64(id.LogicalSector)
	if sectorBytes == 0 {
		sectorBytes = 512
	}
	for _, a := range r.Attrs {
		raw := int64(a.Raw)
		switch a.ID {
		case 5:
			r.Reallocated = raw
		case 197:
			r.Pending = raw
		case 198:
			r.Uncorrect = raw
		case 199:
			r.CRCErrors = raw
		case 9:
			r.PowerOnHours = raw & 0xffffffff
		case 12:
			r.PowerCycles = raw
		case 194:
			r.TemperatureC = int(raw & 0xff)
		case 190:
			if r.TemperatureC < 0 {
				r.TemperatureC = int(raw & 0xff)
			}
		case 241:
			r.BytesWritten = raw * sectorBytes
		case 242:
			r.BytesRead = raw * sectorBytes
		case 249:
			if r.BytesWritten == 0 {
				r.BytesWritten = raw << 30
			}
		case 177, 231, 233, 202, 169:
			if ssd && (r.HealthPct < 0 || a.Current < r.HealthPct) && a.Current <= 100 {
				r.HealthPct = a.Current
			}
		}
		if a.Status == "FEHLER" {
			bump(2, fmt.Sprintf("Attribut %d (%s) unter Schwellwert: %d ≤ %d", a.ID, a.Name, a.Current, a.Threshold))
		}
	}
	applyFamily(r, sectorBytes, ssd)
	if r.FirmwareWarning != "" {
		bump(1, r.FirmwareWarning)
	}
	if r.Reallocated > 0 {
		bump(1, fmt.Sprintf("%d neu zugewiesene Sektoren", r.Reallocated))
	}
	if r.Pending > 0 {
		bump(1, fmt.Sprintf("%d schwebende (instabile) Sektoren", r.Pending))
	}
	if r.Uncorrect > 0 {
		bump(1, fmt.Sprintf("%d nicht korrigierbare Sektoren", r.Uncorrect))
	}
	if r.CRCErrors > 0 {
		r.Reasons = append(r.Reasons, fmt.Sprintf("%d CRC-Fehler: Kabel/Anschluss prüfen", r.CRCErrors))
	}
	if r.TemperatureC >= 60 {
		bump(1, fmt.Sprintf("hohe Temperatur: %d °C", r.TemperatureC))
	}
	if r.HealthPct >= 0 && r.HealthPct <= 10 {
		bump(1, fmt.Sprintf("SSD-Lebensdauer fast aufgebraucht (%d%%)", r.HealthPct))
	}
	if r.HealthPct < 0 && !ssd {
		r.HealthPct = 100
		if health == 1 {
			r.HealthPct = 60
		} else if health == 2 {
			r.HealthPct = 10
		}
	}
	r.Health = []string{"GUT", "VORSICHT", "SCHLECHT"}[health]
}

func evalNVMe(r *Report) {
	s := r.NVMe
	health := 0
	bump := func(l int, why string) {
		if l > health {
			health = l
		}
		r.Reasons = append(r.Reasons, why)
	}
	cw := s.CriticalWarning
	if cw&0x01 != 0 {
		bump(2, "Reservebereich unter Schwellwert")
	}
	if cw&0x02 != 0 {
		bump(1, "Temperatur außerhalb des zulässigen Bereichs")
	}
	if cw&0x04 != 0 {
		bump(2, "Zuverlässigkeit beeinträchtigt (Medien-/Controllerfehler)")
	}
	if cw&0x08 != 0 {
		bump(2, "Laufwerk im Nur-Lese-Modus")
	}
	if cw&0x10 != 0 {
		bump(2, "flüchtiger Sicherungsspeicher ausgefallen")
	}
	if s.PercentageUsed >= 100 {
		bump(2, fmt.Sprintf("Lebensdauer überschritten (%d%% genutzt)", s.PercentageUsed))
	} else if s.PercentageUsed >= 90 {
		bump(1, fmt.Sprintf("Lebensdauer fast aufgebraucht (%d%% genutzt)", s.PercentageUsed))
	}
	if s.AvailableSpare < s.SpareThreshold {
		bump(2, fmt.Sprintf("Reserve %d%% < Schwelle %d%%", s.AvailableSpare, s.SpareThreshold))
	}
	if me := bigToInt64(s.MediaErrors); me > 0 {
		bump(1, fmt.Sprintf("%d Medienfehler (Datenintegrität)", me))
		r.Uncorrect = me
	}
	if s.TemperatureC >= 70 {
		bump(1, fmt.Sprintf("hohe Temperatur: %d °C", s.TemperatureC))
	}
	applyNVMeFamily(r)
	if r.FirmwareWarning != "" {
		bump(1, r.FirmwareWarning)
	}
	if media := 0; len(r.NVMeErrors) > 0 {
		for _, e := range r.NVMeErrors {
			if e.Media {
				media++
			}
		}
		if media > 0 {
			bump(1, fmt.Sprintf("Fehlerprotokoll: %d von %d Einträgen sind Lese-/Schreibfehler", media, len(r.NVMeErrors)))
		}
	}
	r.TemperatureC = s.TemperatureC
	r.PowerOnHours = bigToInt64(s.PowerOnHours)
	r.PowerCycles = bigToInt64(s.PowerCycles)
	r.BytesWritten = bigToInt64(new(big.Int).Mul(s.DataUnitsWritten, big.NewInt(512000)))
	r.BytesRead = bigToInt64(new(big.Int).Mul(s.DataUnitsRead, big.NewInt(512000)))
	pct := 100 - s.PercentageUsed
	if pct < 0 {
		pct = 0
	}
	r.HealthPct = pct
	r.SmartPassed = boolp(cw&0x0D == 0)
	r.Health = []string{"GUT", "VORSICHT", "SCHLECHT"}[health]
}

func evalATAMinimal(r *Report) {
	evalATA(r, &ata.Identify{LogicalSector: 512})
}
