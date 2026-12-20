package smart

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/ata"
)

// attrBlock baut einen 512-Byte-SMART-Datenblock mit den angegebenen Attributen.
func attrBlock(attrs ...[3]uint64) []byte { // {id, current, raw}
	b := make([]byte, 512)
	for i, a := range attrs {
		e := b[2+12*i:]
		e[0] = byte(a[0])
		e[3], e[4] = byte(a[1]), byte(a[1])
		raw := make([]byte, 8)
		binary.LittleEndian.PutUint64(raw, a[2])
		copy(e[5:11], raw[:6])
	}
	return b
}

func TestFamilyLookup(t *testing.T) {
	cases := map[string]string{
		"Samsung SSD 870 EVO 1TB":    "Samsung SATA-SSD",
		"Samsung SSD 840 EVO 250GB":  "Samsung SATA-SSD",
		"CT1000MX500SSD1":            "Crucial/Micron",
		"Crucial_CT500MX200SSD1":     "Crucial/Micron",
		"M4-CT256M4SSD2":             "Crucial m4",
		"INTEL SSDSC2BW240A4":        "Intel SATA-SSD",
		"KINGSTON SA400S37480G":      "Kingston",
		"SanDisk SDSSDH3500G":        "SanDisk",
		"WDC WDS100T2B0A-00SM50":     "SanDisk / WD",
		"ST4000DM004-2CV104":         "Seagate-Festplatte",
		"WDC WD40EFRX-68N32N0":       "WD-Festplatte",
		"TOSHIBA HDWD110":            "Toshiba",
		"HGST HUH721010ALE604":       "HGST",
		"Unbekanntes Modell XYZ 123": "",
	}
	for model, want := range cases {
		got := FamilyName(model, false)
		if want == "" && got != "" || want != "" && !strings.HasPrefix(got, want) {
			t.Errorf("%q: Familie %q, erwartet %q…", model, got, want)
		}
	}
	if !strings.HasPrefix(FamilyName("Samsung SSD 990 PRO 2TB", true), "Samsung 990 PRO") {
		t.Error("990 PRO nicht erkannt")
	}
}

// Kingston zählt Attribut 241 in GiB – ohne Datenbank kämen 1000-fach zu wenig heraus.
func TestUnitsFromDatabase(t *testing.T) {
	r := &Report{Model: "KINGSTON SA400S37480G", Firmware: "SBFKB1D2", HealthPct: -1, TemperatureC: -1}
	r.Attrs = ParseATA(attrBlock([3]uint64{231, 87, 87}, [3]uint64{241, 100, 12345}, [3]uint64{242, 100, 6789}), nil)
	evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 1})
	if r.BytesWritten != 12345<<30 || r.BytesRead != 6789<<30 {
		t.Fatalf("Kingston: geschrieben %d, gelesen %d", r.BytesWritten, r.BytesRead)
	}
	if r.HealthPct != 87 {
		t.Fatalf("Kingston: Lebensdauer %d", r.HealthPct)
	}
	// Intel: 32-MiB-Einheiten
	r = &Report{Model: "INTEL SSDSC2BW240A4", HealthPct: -1, TemperatureC: -1}
	r.Attrs = ParseATA(attrBlock([3]uint64{233, 95, 0}, [3]uint64{241, 100, 1000}), nil)
	evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 1})
	if r.BytesWritten != 1000*32<<20 || r.HealthPct != 95 {
		t.Fatalf("Intel: geschrieben %d, Lebensdauer %d", r.BytesWritten, r.HealthPct)
	}
	// Crucial: 202 = verbrauchte Lebensdauer (Raw), 246 = Sektoren
	r = &Report{Model: "CT1000MX500SSD1", Firmware: "M3CR046", HealthPct: -1, TemperatureC: -1}
	r.Attrs = ParseATA(attrBlock([3]uint64{202, 97, 3}, [3]uint64{246, 100, 2000000}), nil)
	evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 1})
	if r.BytesWritten != 2000000*512 || r.HealthPct != 97 || r.FirmwareWarning != "" {
		t.Fatalf("Crucial: geschrieben %d, Lebensdauer %d, Warnung %q", r.BytesWritten, r.HealthPct, r.FirmwareWarning)
	}
	// Samsung: 241 in Sektoren, Name aus der Datenbank
	r = &Report{Model: "Samsung SSD 870 EVO 1TB", HealthPct: -1, TemperatureC: -1}
	r.Attrs = ParseATA(attrBlock([3]uint64{177, 99, 4}, [3]uint64{241, 99, 1000000}), nil)
	evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 1})
	if r.BytesWritten != 1000000*512 || r.HealthPct != 99 || r.Attrs[0].Name != "Verschleißzähler (Wear Leveling)" {
		t.Fatalf("Samsung: %d, %d, %q", r.BytesWritten, r.HealthPct, r.Attrs[0].Name)
	}
}

func TestFirmwareWarnings(t *testing.T) {
	cases := []struct {
		model, fw string
		warn      bool
	}{
		{"M4-CT256M4SSD2", "0009", true},
		{"M4-CT256M4SSD2", "0309", false},
		{"Samsung SSD 840 EVO 250GB", "EXT0BB6Q", true},
		{"Samsung SSD 840 EVO 250GB", "EXT0DB6Q", false},
		{"INTEL SSDSA2CW120G3", "4PC10302", true},
		{"INTEL SSDSA2CW120G3", "4PC10362", false},
	}
	for _, c := range cases {
		r := &Report{Model: c.model, Firmware: c.fw, HealthPct: -1, TemperatureC: -1}
		r.Attrs = ParseATA(attrBlock([3]uint64{9, 100, 100}), nil)
		evalATA(r, &ata.Identify{LogicalSector: 512, RotationRate: 1})
		if (r.FirmwareWarning != "") != c.warn {
			t.Errorf("%s %s: Warnung %q", c.model, c.fw, r.FirmwareWarning)
		}
		if c.warn && r.Health != "VORSICHT" {
			t.Errorf("%s %s: Zustand %s statt VORSICHT", c.model, c.fw, r.Health)
		}
	}
	for _, c := range []struct {
		model, fw string
		warn      bool
	}{{"Samsung SSD 980 PRO 1TB", "3B2QGXA7", true}, {"Samsung SSD 980 PRO 1TB", "5B2QGXA7", false},
		{"Samsung SSD 990 PRO 2TB", "1B2QJXD7", true}, {"Samsung SSD 990 PRO 2TB", "4B2QJXD7", false}} {
		r := &Report{Model: c.model, Firmware: c.fw, NVMe: ata.ParseNVMeSMART(make([]byte, 512))}
		r.NVMe.AvailableSpare, r.NVMe.SpareThreshold = 100, 10
		evalNVMe(r)
		if (r.FirmwareWarning != "") != c.warn {
			t.Errorf("%s %s: Warnung %q", c.model, c.fw, r.FirmwareWarning)
		}
	}
}

func TestNVMeErrorLog(t *testing.T) {
	b := make([]byte, 64*4)
	put := func(i int, n uint64, sq uint16, sct, sc int, lba uint64) {
		e := b[64*i:]
		binary.LittleEndian.PutUint64(e[0:], n)
		binary.LittleEndian.PutUint16(e[8:], sq)
		binary.LittleEndian.PutUint16(e[12:], uint16((sct<<8|sc)<<1))
		binary.LittleEndian.PutUint64(e[16:], lba)
	}
	put(0, 7, 3, 2, 0x81, 123456) // Lesefehler
	put(1, 6, 0, 0, 0x02, 0)      // ungültiges Feld (harmlos)
	// Eintrag 2, 3 leer
	el := ata.ParseNVMeErrorLog(b)
	if len(el) != 2 || !el[0].Media || el[0].LBA != 123456 || el[1].Media || el[1].Text != "ungültiges Feld im Befehl" {
		t.Fatalf("%+v", el)
	}
	r := &Report{Model: "X", NVMe: ata.ParseNVMeSMART(make([]byte, 512)), NVMeErrors: el}
	r.NVMe.AvailableSpare, r.NVMe.SpareThreshold = 100, 10
	evalNVMe(r)
	if r.Health != "VORSICHT" || !strings.Contains(strings.Join(r.Reasons, ";"), "1 von 2") {
		t.Fatalf("%s %v", r.Health, r.Reasons)
	}
}
