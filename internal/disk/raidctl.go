package disk

import (
	"regexp"
	"strings"
)

// RAIDController beschreibt ein Laufwerk, das hinter einem Hardware-RAID-Controller liegt.
// Logical = true: Das Betriebssystem sieht nur ein logisches Laufwerk (Volume) des
// Controllers, nicht die einzelnen Platten. Firmware-Löschbefehle, SMART und HPA/DCO
// erreichen die Platten dann nicht; Überschreiben erfasst nur den Nutzbereich des Volumes.
type RAIDController struct {
	Family  string // z. B. „Broadcom/LSI MegaRAID (auch Dell PERC, Lenovo, Fujitsu)“
	Logical bool
	// JBOD: Befehle, um die Platten direkt durchzureichen (JBOD/HBA-Modus)
	JBOD []string
	// SMART: Hinweis, wie man die Werte der Einzelplatten trotzdem liest
	SMART string
}

type raidFamily struct {
	name    string
	drivers []string
	vendor  *regexp.Regexp // Hersteller-Feld des logischen Laufwerks
	model   *regexp.Regexp // Modell-Feld des logischen Laufwerks
	jbod    []string
	smart   string
}

var raidFamilies = []raidFamily{
	{
		name:    "Broadcom/LSI MegaRAID (auch Dell PERC, Lenovo ThinkSystem RAID, Fujitsu PRAID, Cisco)",
		drivers: []string{"megaraid_sas", "megaraid"},
		vendor:  regexp.MustCompile(`(?i)^(LSI|AVAGO|BROADCOM|DELL|IBM|LENOVO|FTS|FUJITSU|CISCO|INTEL)\b`),
		model:   regexp.MustCompile(`(?i)MR9\d{3}|MegaRAID|PERC|ServeRAID|ThinkSystem RAID|PRAID|RAID Ctrl|RS3\w+|RMS\w+|UCSC-RAID`),
		jbod: []string{
			"storcli64 /c0 set jbod=on        (Dell: perccli64 /c0 set jbod=on)",
			"storcli64 /c0/eall/sall set jbod (Platten einzeln als JBOD freigeben)",
			"oder im Controller-BIOS (Strg+R / F2 → Controller Management → Personality Mode „HBA“/„JBOD“)",
		},
		smart: "smartctl -a -d megaraid,N GERÄT   (N = Geräte-ID der Platte laut storcli /c0/eall/sall show)",
	},
	{
		name:    "HPE Smart Array (P4xx/P8xx/E208/P408 …)",
		drivers: []string{"hpsa", "cciss", "smartpqi"},
		vendor:  regexp.MustCompile(`(?i)^(HP|HPE|COMPAQ)$`),
		model:   regexp.MustCompile(`(?i)LOGICAL VOLUME`),
		jbod: []string{
			"ssacli ctrl slot=0 modify hbamode=on    (Gen9; Neustart nötig)",
			"ssacli ctrl slot=0 modify mixedmode=on  (Gen10: nicht zugeordnete Platten werden durchgereicht)",
			"oder im System-Setup (F9 → Intelligent Provisioning / SSA → „HBA Mode“)",
		},
		smart: "smartctl -a -d cciss,N GERÄT   (N = Nummer der Platte, ab 0)",
	},
	{
		name:    "Microchip/Adaptec SmartRAID/SmartHBA (auch Lenovo, Inspur)",
		drivers: []string{"aacraid", "smartpqi"},
		vendor:  regexp.MustCompile(`(?i)^(Adaptec|ASR|Microsemi|MSCC|Microchip)`),
		model:   regexp.MustCompile(`.`),
		jbod: []string{
			"arcconf SETCONTROLLERMODE 1 2   (2 = HBA; ältere Modelle: arcconf UNINIT 1 ALL, dann JBOD)",
			"arcconf CREATE 1 JBOD 0 PLATTE   (einzelne Platte durchreichen)",
		},
		smart: "smartctl -a -d aacraid,0,0,N GERÄT   bzw. bei SmartRAID: arcconf GETSMARTSTATS 1",
	},
	{
		name:    "Areca",
		drivers: []string{"arcmsr"},
		vendor:  regexp.MustCompile(`(?i)^Areca`),
		model:   regexp.MustCompile(`.`),
		jbod:    []string{"cli64 sys mode=jbod   (oder im Web-Interface des Controllers: System Config → JBOD)"},
		smart:   "smartctl -a -d areca,N/E GERÄT",
	},
	{
		name:    "3ware/LSI 3ware",
		drivers: []string{"3w-9xxx", "3w-sas", "3w-xxxx"},
		vendor:  regexp.MustCompile(`(?i)^(AMCC|3ware)`),
		model:   regexp.MustCompile(`.`),
		jbod:    []string{"tw_cli /c0 set exportjbod=on"},
		smart:   "smartctl -a -d 3ware,N /dev/twa0",
	},
	{
		name:    "Intel RST/VROC (Firmware-RAID)",
		vendor:  regexp.MustCompile(`(?i)^Intel`),
		model:   regexp.MustCompile(`(?i)RAID ?\d+ Volume|Raid Volume|VROC`),
		jbod:    []string{"im BIOS den SATA-Modus von „RAID“/„Intel RST“ auf „AHCI“ stellen (Volume vorher auflösen)"},
		smart:   "Unter Linux sind die Einzelplatten meist direkt sichtbar (mdadm/imsm) – dort löschen.",
	},
}

// DetectRAIDController erkennt, ob ein Laufwerk zu einem Hardware-RAID-Controller gehört.
// Ein logisches Laufwerk erkennt fpt am Hersteller/Modell, das der Controller meldet; über
// den Treiber (Linux) auch Platten im JBOD-Modus (Logical = false, Löschen geht dann direkt).
func DetectRAIDController(inf *Info) *RAIDController {
	if inf == nil {
		return nil
	}
	vendor := strings.TrimSpace(inf.Vendor)
	model := strings.TrimSpace(inf.Model)
	// 1. am logischen Laufwerk selbst (Hersteller/Modell, das der Controller meldet)
	for _, f := range raidFamilies {
		byName := f.vendor.MatchString(vendor) && f.model.MatchString(model)
		if !byName && vendor == "" && f.model.String() != "." && f.model.MatchString(model) {
			byName = true // Windows/macOS liefern Hersteller und Modell oft zusammen im Modell
		}
		if byName && !looksLikePhysicalDisk(vendor, model) {
			return &RAIDController{Family: f.name, Logical: true, JBOD: f.jbod, SMART: f.smart}
		}
	}
	// 2. am Treiber (Linux): logisches Laufwerk oder durchgereichte Platte
	for _, f := range raidFamilies {
		for _, d := range f.drivers {
			if !strings.EqualFold(inf.Driver, d) {
				continue
			}
			if looksLikePhysicalDisk(vendor, model) {
				return &RAIDController{Family: f.name, Logical: false, SMART: f.smart}
			}
			return &RAIDController{Family: f.name, Logical: true, JBOD: f.jbod, SMART: f.smart}
		}
	}
	return nil
}

var physDiskVendor = regexp.MustCompile(`(?i)^(ATA|SEAGATE|HGST|WDC|TOSHIBA|SAMSUNG|HITACHI|MICRON|KIOXIA|INTEL|SANDISK|CRUCIAL|NETAPP|IBM-ESXS|HP|DELL)$`)

func looksLikePhysicalDisk(vendor, model string) bool {
	if strings.Contains(strings.ToUpper(model), "LOGICAL VOLUME") || strings.Contains(strings.ToUpper(model), "PERC") {
		return false
	}
	return physDiskVendor.MatchString(vendor)
}
