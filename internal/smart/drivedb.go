package smart

import (
	"fmt"
	"regexp"
	"strings"
)

// Laufwerksdatenbank: Hersteller belegen viele SMART-Attribute unterschiedlich – vor allem die
// Einheit der geschriebenen Daten (241/246/233) und welches Attribut die Restlebensdauer meldet.
// Ohne diese Angaben zeigt fpt z. B. bei Kingston-SSDs 1000-fach zu wenig geschriebene Daten.
// Quellen: Datenblätter der Hersteller und die öffentlichen Beschreibungen der Attribute
// (u. a. smartmontools-drivedb). Nur gut belegte Einträge; unbekannte Modelle nutzen die
// bisherige allgemeine Auswertung.

// attrKind sagt, wofür ein Attribut ausgewertet wird.
type attrKind int

const (
	kindNone    attrKind = iota
	kindWritten          // geschriebene Daten (Raw × Unit Byte)
	kindRead             // gelesene Daten (Raw × Unit Byte)
	kindLife             // Restlebensdauer in % (normalisierter Wert)
	kindLifeRaw          // Restlebensdauer in % (Raw-Wert)
	kindUsedRaw          // verbrauchte Lebensdauer in % (Raw-Wert)
)

// Einheiten der Zähler für geschriebene/gelesene Daten.
const (
	unitLBA   = -1 // logische Sektoren (Sektorgröße des Laufwerks)
	unit32MiB = 32 << 20
	unitGiB   = 1 << 30
	unit512K  = 512 << 10
)

type attrDef struct {
	Name string
	Kind attrKind
	Unit int64
}

type driveFamily struct {
	Name  string
	Model *regexp.Regexp
	Attrs map[int]attrDef
	// Firmware-Warnung: betroffene Firmware (regexp) und Hinweis
	BadFW   *regexp.Regexp
	BadNote string
}

var families = []driveFamily{
	{Name: "Samsung SATA-SSD (840/850/860/870, PM/SM)", Model: regexp.MustCompile(`(?i)^(samsung )?(ssd )?(8[4-7]0|pm8[0-9]{2}|sm8[0-9]{2}|mz7)`),
		Attrs: map[int]attrDef{
			177: {"Verschleißzähler (Wear Leveling)", kindLife, 0},
			179: {"Reserveblöcke genutzt (gesamt)", kindNone, 0},
			181: {"Programmierfehler gesamt", kindNone, 0},
			182: {"Löschfehler gesamt", kindNone, 0},
			183: {"Laufzeit-Bad-Blocks", kindNone, 0},
			235: {"Stromausfall-Wiederherstellungen", kindNone, 0},
			241: {"Geschriebene LBAs gesamt", kindWritten, unitLBA},
		},
		BadFW:   regexp.MustCompile(`^EXT0[0-9A-C]B6Q$`),
		BadNote: "Samsung 840 EVO: Diese Firmware liest alte Daten mit der Zeit sehr langsam – Firmware EXT0DB6Q (Samsung Magician) behebt das",
	},
	{Name: "Crucial m4", Model: regexp.MustCompile(`(?i)^(crucial[_ ])?(m4-ct|ct[0-9]+m4)`),
		Attrs: map[int]attrDef{
			173: {"Durchschnittliche Löschzyklen", kindNone, 0},
			202: {"Verbrauchte Lebensdauer (%)", kindUsedRaw, 0},
		},
		BadFW:   regexp.MustCompile(`^000[0-9]$`),
		BadNote: "Crucial m4: Firmware vor 0309 hängt nach 5184 Betriebsstunden jede Stunde – auf Firmware 0309 oder neuer aktualisieren",
	},
	{Name: "Crucial/Micron SATA-SSD (MX, BX, M500/M550/M600, 1100, 5100+)", Model: regexp.MustCompile(`(?i)^(crucial[_ ]|micron[_ ])?(ct[0-9]+(mx|bx|m5)|mtfd|m500|m550|m600|mx[1-5]00|bx[1-5]00)`),
		Attrs: map[int]attrDef{
			173: {"Durchschnittliche Löschzyklen", kindNone, 0},
			202: {"Verbrauchte Lebensdauer (%)", kindUsedRaw, 0},
			246: {"Geschriebene Sektoren gesamt", kindWritten, unitLBA},
			247: {"Host-Schreibseiten", kindNone, 0},
			248: {"FTL-Schreibseiten", kindNone, 0},
		},
	},
	{Name: "Intel SATA-SSD (320, 330, 335, 520, 530, 540s, 545s, DC S)", Model: regexp.MustCompile(`(?i)^intel ssd(sa|sc)`),
		Attrs: map[int]attrDef{
			225: {"Host-Schreibvorgänge (32 MiB)", kindWritten, unit32MiB},
			233: {"Medien-Verschleißindikator", kindLife, 0},
			241: {"Host-Schreibvorgänge (32 MiB)", kindWritten, unit32MiB},
			242: {"Host-Lesevorgänge (32 MiB)", kindRead, unit32MiB},
		},
		BadFW:   regexp.MustCompile(`^4PC10(302|1[0-9]{2}|2[0-9]{2}|3[0-5][0-9])$`),
		BadNote: "Intel 320: Ältere Firmware kann nach Stromausfall auf 8 MB schrumpfen („8MB-Fehler“) – Firmware 4PC10362 behebt das",
	},
	{Name: "Kingston/Phison SATA-SSD (A400, UV500, KC600, HyperX)", Model: regexp.MustCompile(`(?i)^(kingston )?(sa400|suv[45]00|skc[0-9]+|sv300|shfs|sa2000|sedc)`),
		Attrs: map[int]attrDef{
			231: {"SSD-Restlebensdauer (%)", kindLife, 0},
			241: {"Geschriebene Daten (GiB)", kindWritten, unitGiB},
			242: {"Gelesene Daten (GiB)", kindRead, unitGiB},
		},
	},
	{Name: "SanDisk / WD SATA-SSD (Ultra 3D, WD Blue/Green/Red SA500)", Model: regexp.MustCompile(`(?i)^(sandisk (sd[a-z0-9]+|ultra|ssd plus)|wdc ?wds)`),
		Attrs: map[int]attrDef{
			230: {"Medien-Verschleiß", kindNone, 0},
			232: {"Reserve verfügbar", kindNone, 0},
			233: {"NAND geschrieben (GiB)", kindNone, 0},
			234: {"NAND gelesen (GiB)", kindNone, 0},
			241: {"Geschriebene Daten (GiB)", kindWritten, unitGiB},
			242: {"Gelesene Daten (GiB)", kindRead, unitGiB},
			244: {"Durchschnittliche Löschzyklen", kindNone, 0},
		},
	},
	{Name: "Seagate-Festplatte (Barracuda, IronWolf, Exos, SkyHawk)", Model: regexp.MustCompile(`(?i)^st[0-9]+[a-z]{2}`),
		Attrs: map[int]attrDef{
			1:   {"Lesefehlerrate (Seagate: Zähler, kein Fehlermaß)", kindNone, 0},
			7:   {"Suchfehlerrate (Seagate: Zähler, kein Fehlermaß)", kindNone, 0},
			240: {"Kopf-Flugstunden", kindNone, 0},
			241: {"Geschriebene LBAs gesamt", kindWritten, unitLBA},
			242: {"Gelesene LBAs gesamt", kindRead, unitLBA},
		},
	},
	{Name: "Seagate-SSD (BarraCuda, IronWolf 110/125, Nytro)", Model: regexp.MustCompile(`(?i)^(seagate )?(za[0-9]+|xa[0-9]+)`),
		Attrs: map[int]attrDef{
			231: {"SSD-Restlebensdauer (%)", kindLife, 0},
			241: {"Geschriebene Daten (GiB)", kindWritten, unitGiB},
			242: {"Gelesene Daten (GiB)", kindRead, unitGiB},
		},
	},
	{Name: "WD-Festplatte (Blue, Red, Purple, Black, Gold)", Model: regexp.MustCompile(`(?i)^wdc ?wd[0-9]`),
		Attrs: map[int]attrDef{
			241: {"Geschriebene LBAs gesamt", kindWritten, unitLBA},
			242: {"Gelesene LBAs gesamt", kindRead, unitLBA},
		},
	},
	{Name: "HGST/WD Ultrastar (Helium)", Model: regexp.MustCompile(`(?i)^(hgst |wdc )?(huh7|hus7|wuh7|hms5|hdn7)`),
		Attrs: map[int]attrDef{
			22: {"Heliumstand", kindNone, 0},
		},
	},
	{Name: "Toshiba-Festplatte (P300, N300, X300, MG, DT)", Model: regexp.MustCompile(`(?i)^toshiba (hdw|mg0|dt0|md0|mq0|hdwd|hdwe|hdwg|hdwn|hdwq|hdwr)`),
		Attrs: map[int]attrDef{
			222: {"Ladestunden", kindNone, 0},
			223: {"Lade-Wiederholungen", kindNone, 0},
			226: {"Ladezeit", kindNone, 0},
			241: {"Geschriebene LBAs gesamt", kindWritten, unitLBA},
			242: {"Gelesene LBAs gesamt", kindRead, unitLBA},
		},
	},
	{Name: "Transcend/ADATA/Silicon Power (SMI-Controller)", Model: regexp.MustCompile(`(?i)^(ts[0-9]+gssd|adata s[pu][0-9]+|sp[0-9]+gbss3)`),
		Attrs: map[int]attrDef{
			169: {"Restlebensdauer (%)", kindLife, 0},
			241: {"Geschriebene Daten (GiB)", kindWritten, unitGiB},
			242: {"Gelesene Daten (GiB)", kindRead, unitGiB},
		},
	},
}

// NVMe: Die Zähler sind genormt; die Datenbank enthält hier nur bekannte Firmware-Fehler.
var nvmeFamilies = []driveFamily{
	{Name: "Samsung 980 PRO", Model: regexp.MustCompile(`(?i)samsung ssd 980 pro`),
		BadFW:   regexp.MustCompile(`^[1-3]B2QGXA7$`),
		BadNote: "Samsung 980 PRO: Diese Firmware lässt den Gesundheitswert schnell fallen und das Laufwerk in den Nur-Lese-Modus gehen – Firmware 5B2QGXA7 oder neuer (Samsung Magician)"},
	{Name: "Samsung 990 PRO", Model: regexp.MustCompile(`(?i)samsung ssd 990 pro`),
		BadFW:   regexp.MustCompile(`^[0-3]B2QJXD7$`),
		BadNote: "Samsung 990 PRO: Diese Firmware verschleißt das Laufwerk übermäßig schnell – Firmware 4B2QJXD7 oder neuer (Samsung Magician)"},
}

func findFamily(list []driveFamily, model string) *driveFamily {
	m := strings.TrimSpace(model)
	for i := range list {
		if list[i].Model.MatchString(m) {
			return &list[i]
		}
	}
	return nil
}

// FamilyName nennt die erkannte Laufwerksfamilie (leer, wenn unbekannt).
func FamilyName(model string, nvme bool) string {
	l := families
	if nvme {
		l = nvmeFamilies
	}
	if f := findFamily(l, model); f != nil {
		return f.Name
	}
	return ""
}

// applyFamily benennt Attribute nach der Datenbank, rechnet Zähler in Byte um und meldet
// bekannte Firmware-Fehler.
func applyFamily(r *Report, sectorBytes int64, ssd bool) {
	f := findFamily(families, r.Model)
	if f == nil {
		return
	}
	r.Family = f.Name
	if f.BadFW != nil && f.BadFW.MatchString(strings.TrimSpace(r.Firmware)) {
		r.FirmwareWarning = f.BadNote
	}
	var written, read int64
	life := -1
	for i := range r.Attrs {
		a := &r.Attrs[i]
		d, ok := f.Attrs[a.ID]
		if !ok {
			continue
		}
		a.Name = d.Name
		unit := d.Unit
		if unit == unitLBA {
			unit = sectorBytes
		}
		raw := int64(a.Raw & 0xffffffffffff)
		switch d.Kind {
		case kindWritten:
			written = raw * unit
			a.RawText = fmt.Sprintf("%d (%s)", a.Raw, humanBytes(written))
		case kindRead:
			read = raw * unit
			a.RawText = fmt.Sprintf("%d (%s)", a.Raw, humanBytes(read))
		case kindLife:
			if a.Current <= 100 {
				life = a.Current
			}
		case kindLifeRaw:
			if raw <= 100 {
				life = int(raw)
			}
		case kindUsedRaw:
			if raw <= 100 {
				life = 100 - int(raw)
			}
		}
	}
	if written > 0 {
		r.BytesWritten = written
	}
	if read > 0 {
		r.BytesRead = read
	}
	if life >= 0 && ssd {
		r.HealthPct = life
	}
}

func applyNVMeFamily(r *Report) {
	f := findFamily(nvmeFamilies, r.Model)
	if f == nil {
		return
	}
	r.Family = f.Name
	if f.BadFW != nil && f.BadFW.MatchString(strings.TrimSpace(r.Firmware)) {
		r.FirmwareWarning = f.BadNote
	}
}

func humanBytes(b int64) string {
	const u = 1000
	if b < u {
		return fmt.Sprintf("%d B", b)
	}
	v, i := float64(b), 0
	units := []string{"kB", "MB", "GB", "TB", "PB", "EB"}
	for v /= u; v >= u && i < len(units)-1; v /= u {
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
