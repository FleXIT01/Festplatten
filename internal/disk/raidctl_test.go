package disk

import "testing"

func TestDetectRAIDController(t *testing.T) {
	cases := []struct {
		vendor, model, driver string
		family                string // Anfang, "" = keiner
		logical               bool
	}{
		{"DELL", "PERC H730P Mini", "megaraid_sas", "Broadcom/LSI MegaRAID", true},
		{"AVAGO", "MR9361-8i", "", "Broadcom/LSI MegaRAID", true},
		{"LSI", "MR9271-8i", "megaraid_sas", "Broadcom/LSI MegaRAID", true},
		{"LENOVO", "ThinkSystem RAID 930-8i", "megaraid_sas", "Broadcom/LSI MegaRAID", true},
		{"ATA", "Samsung SSD 860", "megaraid_sas", "Broadcom/LSI MegaRAID", false}, // JBOD
		{"HP", "LOGICAL VOLUME", "hpsa", "HPE Smart Array", true},
		{"HPE", "LOGICAL VOLUME", "smartpqi", "HPE Smart Array", true},
		{"ATA", "MB4000GVYZK", "smartpqi", "HPE Smart Array", false}, // HBA-Modus
		{"Adaptec", "RAID10", "aacraid", "Microchip/Adaptec", true},
		{"MSCC", "Logical Drv 1", "smartpqi", "Microchip/Adaptec", true},
		{"Areca", "ARC-1883-VOL#000", "arcmsr", "Areca", true},
		{"AMCC", "9650SE-4LPML DISK", "3w-9xxx", "3ware", true},
		{"", "Intel Raid 1 Volume", "", "Intel RST", true}, // Windows
		{"ATA", "WDC WD40EFRX-68N", "ahci", "", false},
		{"ATA", "Samsung SSD 970", "", "", false},
		{"Kingston", "DataTraveler 3.0", "usb-storage", "", false},
		{"", "", "", "", false},
	}
	for _, c := range cases {
		r := DetectRAIDController(&Info{Vendor: c.vendor, Model: c.model, Driver: c.driver})
		if c.family == "" {
			if r != nil {
				t.Errorf("%s %s: fälschlich als %s erkannt", c.vendor, c.model, r.Family)
			}
			continue
		}
		if r == nil || len(r.Family) < len(c.family) || r.Family[:len(c.family)] != c.family || r.Logical != c.logical {
			t.Errorf("%s %s (%s): %+v, erwartet %s logisch=%v", c.vendor, c.model, c.driver, r, c.family, c.logical)
			continue
		}
		if r.Logical && len(r.JBOD) == 0 {
			t.Errorf("%s: keine JBOD-Anleitung", c.model)
		}
	}
	if DetectRAIDController(nil) != nil {
		t.Fatal("nil")
	}
}
