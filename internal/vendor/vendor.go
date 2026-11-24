// Package vendor erkennt Laufwerkshersteller und stellt Hersteller-
// Funktionen bereit (Firmware-Infos, Firmware-Update, Hersteller-Tools).
package vendor

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/flexit01/festplatten/internal/ata"
	"github.com/flexit01/festplatten/internal/disk"
)

// Vendor beschreibt einen Hersteller.
type Vendor struct {
	Name    string `json:"name"`
	Tool    string `json:"tool"`
	URL     string `json:"url"`
	FwURL   string `json:"firmware_url,omitempty"`
	Notes   string `json:"notes,omitempty"`
	modelRe *regexp.Regexp
	pciVIDs []uint16
}

var vendors = []Vendor{
	{Name: "Samsung", Tool: "Samsung Magician", URL: "https://semiconductor.samsung.com/consumer-storage/support/tools/",
		Notes: "Firmware-ISOs für Linux/Mac verfügbar; fpt kann NVMe-Firmware direkt einspielen", modelRe: regexp.MustCompile(`(?i)^samsung|^MZ[-\w]`), pciVIDs: []uint16{0x144D}},
	{Name: "Western Digital / SanDisk", Tool: "WD Dashboard / SanDisk Dashboard", URL: "https://support-en.wd.com/app/products/downloads/softwaredownloads",
		modelRe: regexp.MustCompile(`(?i)^WDC|^WD[ \w]|western digital|^sandisk`), pciVIDs: []uint16{0x15B7, 0x1B96, 0x1C58}},
	{Name: "Crucial / Micron", Tool: "Crucial Storage Executive (Linux: Micron msecli)", URL: "https://www.crucial.com/support/storage-executive",
		modelRe: regexp.MustCompile(`(?i)^CT\d|crucial|^micron|^MTFD`), pciVIDs: []uint16{0xC0A9, 0x1344}},
	{Name: "Kingston", Tool: "Kingston SSD Manager", URL: "https://www.kingston.com/de/support/technical/ssdmanager",
		modelRe: regexp.MustCompile(`(?i)^kingston|^SA400|^SUV|^SKC|^SNV|^SA2000|^SNVS`), pciVIDs: []uint16{0x2646}},
	{Name: "Seagate", Tool: "SeaTools (Linux: openSeaChest)", URL: "https://www.seagate.com/support/downloads/seatools/",
		modelRe: regexp.MustCompile(`(?i)^ST\d|seagate`), pciVIDs: []uint16{0x1BB1}},
	{Name: "Toshiba / Kioxia", Tool: "KIOXIA SSD Utility", URL: "https://personal.kioxia.com/support/download/ssd-utility/",
		modelRe: regexp.MustCompile(`(?i)^toshiba|^kioxia|^KBG|^KXG`), pciVIDs: []uint16{0x1179, 0x1E0F}},
	{Name: "Intel / Solidigm", Tool: "Solidigm Storage Tool (Windows/Linux)", URL: "https://www.solidigm.com/support-page/drivers-downloads.html",
		modelRe: regexp.MustCompile(`(?i)^intel|^SSDSC|^SSDPE|^solidigm`), pciVIDs: []uint16{0x8086, 0x025E}},
	{Name: "SK hynix", Tool: "SK hynix Drive Manager", URL: "https://ssd.skhynix.com/download/",
		modelRe: regexp.MustCompile(`(?i)^sk ?hynix|^HFS|^HFM`), pciVIDs: []uint16{0x1C5C}},
	{Name: "ADATA / XPG", Tool: "ADATA SSD ToolBox", URL: "https://www.adata.com/de/ss/software-5/",
		modelRe: regexp.MustCompile(`(?i)^adata|^XPG`), pciVIDs: []uint16{0x1CC1}},
	{Name: "Corsair", Tool: "Corsair SSD Toolbox / iCUE", URL: "https://www.corsair.com/de/de/downloads",
		modelRe: regexp.MustCompile(`(?i)^corsair|^Force MP`)},
	{Name: "Transcend", Tool: "Transcend SSD Scope", URL: "https://de.transcend-info.com/supports/software-gallery",
		modelRe: regexp.MustCompile(`(?i)^TS\d+G|transcend`)},
	{Name: "Hitachi / HGST", Tool: "WD Data Lifeguard / HGST Device Manager", URL: "https://support-en.wd.com/",
		modelRe: regexp.MustCompile(`(?i)^HGST|^HUS|^HTS|^HDS|^HDT|hitachi`)},
	{Name: "Phison (OEM)", Tool: "Hersteller der Marke (z. B. Corsair, Seagate, Sabrent)", URL: "", pciVIDs: []uint16{0x1987}},
	{Name: "Silicon Motion (OEM)", Tool: "Hersteller der Marke", URL: "", pciVIDs: []uint16{0x126F}},
	{Name: "Lexar", Tool: "Lexar DiskMaster", URL: "https://www.lexar.com/support/downloads/", modelRe: regexp.MustCompile(`(?i)^lexar`), pciVIDs: []uint16{0x1D97}},
	{Name: "Sabrent", Tool: "Sabrent Rocket Control Panel", URL: "https://sabrent.com/pages/downloads", modelRe: regexp.MustCompile(`(?i)^sabrent`)},
	{Name: "Teamgroup", Tool: "T-FORCE SSD Toolbox", URL: "https://www.teamgroupinc.com/de/download/", modelRe: regexp.MustCompile(`(?i)^T-?FORCE|^TEAM`)},
}

// Detect ermittelt den Hersteller anhand Modell bzw. PCI-Vendor-ID.
func Detect(model string, pciVID uint16) *Vendor {
	for i := range vendors {
		v := &vendors[i]
		for _, id := range v.pciVIDs {
			if pciVID != 0 && id == pciVID {
				// OEM-Controller: Modellname bevorzugen
				if strings.Contains(v.Name, "OEM") {
					if m := byModel(model); m != nil {
						return m
					}
				}
				return v
			}
		}
	}
	return byModel(model)
}

func byModel(model string) *Vendor {
	for i := range vendors {
		if vendors[i].modelRe != nil && vendors[i].modelRe.MatchString(strings.TrimSpace(model)) {
			return &vendors[i]
		}
	}
	return nil
}

// Report fasst Hersteller- und Firmwareinformationen zusammen.
type Report struct {
	Model        string   `json:"model"`
	Serial       string   `json:"serial"`
	Firmware     string   `json:"firmware"`
	Vendor       *Vendor  `json:"vendor"`
	Protocol     string   `json:"protocol"`
	FwSlots      []string `json:"firmware_slots,omitempty"`
	ActiveSlot   int      `json:"active_slot,omitempty"`
	FwUpdate     string   `json:"firmware_update"`
	Capabilities []string `json:"fpt_capabilities"`
}

// Inspect erstellt einen Herstellerbericht.
func Inspect(d disk.Device, inf *disk.Info) *Report {
	r := &Report{}
	if inf != nil {
		r.Model, r.Serial, r.Firmware = inf.Model, inf.Serial, inf.Firmware
	}
	var vid uint16
	if c, err := ata.NVMeIdentifyController(d); err == nil {
		r.Protocol = "NVMe"
		r.Model, r.Serial, r.Firmware = c.Model, c.Serial, c.Firmware
		vid = c.VendorID
		if a, s, err := ata.NVMeFirmwareSlots(d); err == nil {
			r.ActiveSlot = a
			for i := 0; i < c.FwSlots && i < len(s); i++ {
				r.FwSlots = append(r.FwSlots, s[i])
			}
		}
		if c.FwDownload {
			r.FwUpdate = "unterstützt (fpt firmware DEV --file IMAGE)"
		} else {
			r.FwUpdate = "laut Controller nicht unterstützt"
		}
		r.Capabilities = []string{"SMART/Health-Log", "NVMe Sanitize/Format", "Selbsttest", "Firmware-Update"}
	} else if id, err := ata.IdentifyATA(d); err == nil {
		r.Protocol = "ATA"
		r.Model, r.Serial, r.Firmware = id.Model, id.Serial, id.Firmware
		r.FwUpdate = "ATA DOWNLOAD MICROCODE (fpt firmware DEV --file IMAGE) – nur mit Hersteller-Image"
		r.Capabilities = []string{"SMART", "Security Erase", "Sanitize", "HPA/DCO", "Selbsttest", "Firmware-Update"}
	} else {
		r.Protocol = "unbekannt"
		r.FwUpdate = "nicht ermittelbar (keine Pass-Through-Befehle möglich)"
	}
	r.Vendor = Detect(r.Model, vid)
	return r
}

// UpdateFirmware spielt ein Firmware-Image ein (NVMe oder ATA).
func UpdateFirmware(d disk.Device, img []byte, slot int, activate bool) error {
	if len(img) == 0 {
		return fmt.Errorf("leeres Firmware-Image")
	}
	if c, err := ata.NVMeIdentifyController(d); err == nil {
		if !c.FwDownload {
			return fmt.Errorf("Controller unterstützt keinen Firmware-Download")
		}
		if slot <= 0 {
			slot = 1
			if c.FwSlot1RO && c.FwSlots > 1 {
				slot = 2
			}
		}
		action := 1 // ersetzen, bei nächstem Reset aktivieren
		if activate {
			action = 3 // sofort aktivieren
		}
		return ata.NVMeFirmwareUpdate(d, img, slot, action, c.FwUpdateGran)
	}
	if _, err := ata.IdentifyATA(d); err != nil {
		return fmt.Errorf("weder NVMe noch ATA: %v", err)
	}
	return ataMicrocode(d, img)
}

// ataMicrocode nutzt DOWNLOAD MICROCODE (0x92) Modus 0x03 (segmentiert, ACS-2+)
// und aktiviert mit Modus 0x0F (falls nötig).
func ataMicrocode(d disk.Device, img []byte) error {
	if len(img)%512 != 0 {
		return fmt.Errorf("ATA-Firmware-Image muss ein Vielfaches von 512 Byte sein")
	}
	const seg = 64 * 512
	blocks := len(img) / 512
	for off := 0; off < len(img); off += seg {
		end := off + seg
		if end > len(img) {
			end = len(img)
		}
		n := (end - off) / 512
		r := &ata.Regs{Command: 0x92, Feature: 0x03, Count: uint16(n & 0xff), LBA: uint64(n>>8) | uint64(off/512)<<8, Device: 0xA0}
		if err := ata.ATACommand(d, r, false, ata.DirOut, img[off:end], 5*time.Minute); err != nil {
			return fmt.Errorf("Microcode-Segment bei Block %d/%d: %v", off/512, blocks, err)
		}
	}
	return nil
}
