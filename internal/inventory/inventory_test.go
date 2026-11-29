package inventory

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func smbios17(sizeField uint16, ext uint32) []byte {
	b := make([]byte, 0x22)
	b[0], b[1] = 17, 0x22
	binary.LittleEndian.PutUint16(b[0x0C:], sizeField)
	binary.LittleEndian.PutUint32(b[0x1C:], ext)
	return append(b, 'D', 'I', 'M', 'M', 0, 0) // eine Zeichenkette, dann Doppel-Null
}

func TestLinux(t *testing.T) {
	root := t.TempDir()
	w := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(s+"\n"), 0o644)
	}
	d := "sys/class/dmi/id/"
	w(d+"sys_vendor", "LENOVO")
	w(d+"product_name", "20W0004YGE")
	w(d+"product_version", "ThinkPad T14 Gen 2i")
	w(d+"product_serial", "PF3ABC12")
	w(d+"product_uuid", "To be filled by O.E.M.")
	w(d+"bios_vendor", "LENOVO")
	w(d+"bios_version", "N34ET56W (1.56 )")
	w(d+"bios_date", "05/12/2023")
	w(d+"chassis_type", "10")
	w("proc/cpuinfo", "processor\t: 0\nmodel name\t: 11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz\n\nprocessor\t: 1\nmodel name\t: x\n")
	w("proc/meminfo", "MemTotal:       15998000 kB\n")
	tbl := append(append(smbios17(8192, 0), smbios17(0x7FFF, 32768)...), smbios17(0xFFFF, 0)...)
	tbl = append(tbl, 127, 4, 0, 0, 0, 0)
	os.MkdirAll(filepath.Join(root, "sys/firmware/dmi/tables"), 0o755)
	os.WriteFile(filepath.Join(root, "sys/firmware/dmi/tables/DMI"), tbl, 0o444)
	w("sys/class/power_supply/AC/type", "Mains")
	w("sys/class/power_supply/BAT0/type", "Battery")
	w("sys/class/power_supply/BAT0/energy_full", "42560000")
	w("sys/class/power_supply/BAT0/energy_full_design", "50240000")
	w("sys/class/power_supply/BAT0/cycle_count", "187")
	Root = root
	defer func() { Root = "/" }()
	c := collectLinux()
	clean(c)
	if c.Vendor != "LENOVO" || c.Model != "20W0004YGE ThinkPad T14 Gen 2i" || c.Serial != "PF3ABC12" || c.UUID != "" {
		t.Fatalf("DMI: %+v", c)
	}
	if c.ChassisType != "Notebook" || c.CPUCores != 2 || c.CPU == "" || c.BIOS != "LENOVO N34ET56W (1.56 ) (05/12/2023)" {
		t.Fatalf("Details: %+v", c)
	}
	if c.RAMBytes != 40<<30 { // 8 GiB + 32 GiB (erweiterte Größe), leerer Steckplatz zählt nicht
		t.Fatalf("RAM %d", c.RAMBytes)
	}
	if c.BatteryPct != 84.7 || c.BatteryCycle != 187 {
		t.Fatalf("Akku %v %d", c.BatteryPct, c.BatteryCycle)
	}
	if s := Summary(c); s != "LENOVO 20W0004YGE ThinkPad T14 Gen 2i, SN PF3ABC12" {
		t.Fatal(s)
	}
	os.Remove(filepath.Join(root, "sys/firmware/dmi/tables/DMI")) // ohne SMBIOS: MemTotal aufgerundet
	if c := collectLinux(); c.RAMBytes != 16<<30 {
		t.Fatalf("MemTotal-Rundung: %d", c.RAMBytes)
	}
}

func TestWindowsAndMacParsing(t *testing.T) {
	c := parseWindows([]byte(`{"Vendor":"Dell Inc.","Model":"Latitude 5420","Serial":"7XK2LM3","SKU":"0A21","UUID":"4C4C4544-0058-4B10-8032-B7C04F4C4D33","BoardVendor":"Dell Inc.","BoardModel":"0X8T7C","BIOS":"Dell Inc. 1.29.0","CPU":"11th Gen Intel(R) Core(TM) i5-1145G7 @ 2.60GHz","Cores":8,"RAM":17179869184,"Chassis":10,"BatDesign":63000,"BatFull":51660,"BatCycles":312}`))
	clean(c)
	if c.Vendor != "Dell Inc." || c.Serial != "7XK2LM3" || c.RAMBytes != 16<<30 || c.BatteryPct != 82 || c.ChassisType != "Notebook" {
		t.Fatalf("Windows: %+v", c)
	}
	m := parseMac([]byte(`{"SPHardwareDataType":[{"machine_name":"MacBook Pro","machine_model":"MacBookPro18,3","serial_number":"C02XL0ABCDEF","platform_UUID":"1234","chip_type":"Apple M1 Pro","number_processors":"proc 8:6:2","physical_memory":"16 GB","boot_rom_version":"10151.1.1"}],
	"SPPowerDataType":[{"_name":"spbattery_information","sppower_battery_health_info":{"sppower_battery_cycle_count":143,"sppower_battery_health_maximum_capacity":"89%"}}]}`))
	if m.Model != "MacBook Pro (MacBookPro18,3)" || m.CPU != "Apple M1 Pro" || m.CPUCores != 8 || m.RAMBytes != 16<<30 || m.BatteryPct != 89 || m.BatteryCycle != 143 {
		t.Fatalf("macOS: %+v", m)
	}
}

func TestCollectHere(t *testing.T) {
	c := Collect() // auf dem Testrechner: darf nichts abstürzen lassen
	t.Logf("%s / %d Threads / %d GB", Summary(c), c.CPUCores, c.RAMBytes>>30)
}
