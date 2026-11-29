// Package inventory erfasst die Hardware des Rechners (Hersteller, Modell, Seriennummer,
// Prozessor, Arbeitsspeicher, Akku-Zustand) für Löschzertifikate und den Wiederverkauf.
// Linux: DMI/SMBIOS aus /sys, Windows: CIM/WMI per PowerShell, macOS: system_profiler.
package inventory

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/cert"
)

// Root ist das Wurzelverzeichnis für /sys und /proc (in Tests austauschbar).
var Root = "/"

// Collect erfasst den Rechner. Fehlende Angaben bleiben leer.
func Collect() *cert.ComputerSection {
	var c *cert.ComputerSection
	switch runtime.GOOS {
	case "windows":
		c = collectWindows()
	case "darwin":
		c = collectMac()
	default:
		c = collectLinux()
	}
	clean(c)
	return c
}

func rd(p string) string {
	b, err := os.ReadFile(filepath.Join(Root, p))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Platzhalter, die Hersteller statt echter Angaben eintragen
var junk = regexp.MustCompile(`(?i)^(to be filled by o\.?e\.?m\.?|default string|system (product name|manufacturer|serial number|version)|not (specified|applicable)|none|n/a|0+|x+|123456789|oem|o\.e\.m\.)$`)

func clean(c *cert.ComputerSection) {
	for _, p := range []*string{&c.Vendor, &c.Model, &c.Serial, &c.SKU, &c.UUID, &c.BoardVendor, &c.BoardModel, &c.BIOS, &c.CPU, &c.ChassisType} {
		*p = strings.Join(strings.Fields(*p), " ")
		if junk.MatchString(*p) {
			*p = ""
		}
	}
}

var chassis = map[int]string{3: "Desktop", 4: "Desktop (flach)", 5: "Pizza-Box", 6: "Mini-Tower", 7: "Tower", 8: "Tragbar", 9: "Laptop",
	10: "Notebook", 11: "Handheld", 13: "All-in-One", 14: "Sub-Notebook", 15: "Platzsparend", 16: "Lunch-Box", 17: "Server",
	23: "Rack-Server", 24: "Sealed-Case-PC", 30: "Tablet", 31: "Convertible", 32: "Detachable", 35: "Mini-PC", 36: "Stick-PC"}

func collectLinux() *cert.ComputerSection {
	d := "sys/class/dmi/id/"
	c := &cert.ComputerSection{Vendor: rd(d + "sys_vendor"), Model: rd(d + "product_name"), Serial: rd(d + "product_serial"),
		SKU: rd(d + "product_sku"), UUID: rd(d + "product_uuid"), BoardVendor: rd(d + "board_vendor"), BoardModel: rd(d + "board_name")}
	if v := rd(d + "product_version"); v != "" && !junk.MatchString(v) && !strings.Contains(c.Model, v) && len(v) < 30 {
		c.Model += " " + v
	}
	if b := strings.TrimSpace(rd(d+"bios_vendor") + " " + rd(d+"bios_version")); b != "" {
		if dt := rd(d + "bios_date"); dt != "" {
			b += " (" + dt + ")"
		}
		c.BIOS = b
	}
	if n, err := strconv.Atoi(rd(d + "chassis_type")); err == nil {
		c.ChassisType = chassis[n]
	}
	// Einplatinenrechner ohne DMI (z. B. Raspberry Pi): Modell aus dem Gerätebaum
	if c.Model == "" {
		c.Model = strings.TrimRight(rd("proc/device-tree/model"), "\x00")
		if s := strings.TrimRight(rd("proc/device-tree/serial-number"), "\x00"); s != "" && c.Serial == "" {
			c.Serial = s
		}
	}
	// Prozessor
	if f, err := os.Open(filepath.Join(Root, "proc/cpuinfo")); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "processor":
				c.CPUCores++
			case "model name", "Model":
				if c.CPU == "" && k == "model name" {
					c.CPU = v
				}
			case "Serial":
				if c.Serial == "" && strings.Trim(v, "0") != "" {
					c.Serial = v
				}
			}
		}
		f.Close()
	}
	// Arbeitsspeicher: eingebaute Module aus der SMBIOS-Tabelle, sonst MemTotal
	if b, err := os.ReadFile(filepath.Join(Root, "sys/firmware/dmi/tables/DMI")); err == nil {
		c.RAMBytes = smbiosRAM(b)
	}
	if c.RAMBytes == 0 {
		for _, l := range strings.Split(rd("proc/meminfo"), "\n") {
			if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
				kb, _ := strconv.ParseInt(f[1], 10, 64)
				c.RAMBytes = roundGiB(kb * 1024)
			}
		}
	}
	// Akku
	bats, _ := filepath.Glob(filepath.Join(Root, "sys/class/power_supply/*"))
	for _, b := range bats {
		rel, _ := filepath.Rel(Root, b)
		if rd(filepath.Join(rel, "type")) != "Battery" {
			continue
		}
		full, design := num(rd(filepath.Join(rel, "energy_full"))), num(rd(filepath.Join(rel, "energy_full_design")))
		if design == 0 {
			full, design = num(rd(filepath.Join(rel, "charge_full"))), num(rd(filepath.Join(rel, "charge_full_design")))
		}
		if design > 0 && full > 0 {
			c.BatteryPct = math.Round(full/design*1000) / 10
		}
		c.BatteryCycle = int(num(rd(filepath.Join(rel, "cycle_count"))))
		break
	}
	return c
}

func num(s string) float64 { f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return f }

// roundGiB rundet den vom System gemeldeten Speicher auf die eingebaute Größe (volle GiB).
func roundGiB(n int64) int64 {
	g := int64(1 << 30)
	return (n + g - 1) / g * g
}

// smbiosRAM summiert die Größen aller Speichermodule (SMBIOS-Typ 17).
func smbiosRAM(t []byte) int64 {
	var sum int64
	for off := 0; off+4 <= len(t); {
		typ, l := t[off], int(t[off+1])
		if l < 4 || off+l > len(t) {
			break
		}
		if typ == 127 {
			break
		}
		if typ == 17 && l >= 0x0E {
			sz := binary.LittleEndian.Uint16(t[off+0x0C:])
			switch {
			case sz == 0 || sz == 0xFFFF:
			case sz == 0x7FFF && l >= 0x20:
				sum += int64(binary.LittleEndian.Uint32(t[off+0x1C:])&0x7FFFFFFF) << 20
			case sz&0x8000 != 0:
				sum += int64(sz&0x7FFF) << 10
			default:
				sum += int64(sz) << 20
			}
		}
		// Zeichenketten hinter dem formatierten Bereich bis zur doppelten Null überspringen
		i := off + l
		for i+1 < len(t) && !(t[i] == 0 && t[i+1] == 0) {
			i++
		}
		off = i + 2
	}
	return sum
}

// ---------- Windows ----------

const psInventory = `$ErrorActionPreference='SilentlyContinue'
$cs=Get-CimInstance Win32_ComputerSystem; $p=Get-CimInstance Win32_ComputerSystemProduct; $b=Get-CimInstance Win32_BIOS
$bb=Get-CimInstance Win32_BaseBoard; $cpu=@(Get-CimInstance Win32_Processor); $en=Get-CimInstance Win32_SystemEnclosure
$ram=(Get-CimInstance Win32_PhysicalMemory | Measure-Object Capacity -Sum).Sum
$bs=@(Get-CimInstance -Namespace root\wmi BatteryStaticData)[0]; $bf=@(Get-CimInstance -Namespace root\wmi BatteryFullChargedCapacity)[0]; $bc=@(Get-CimInstance -Namespace root\wmi BatteryCycleCount)[0]
[pscustomobject]@{Vendor=$cs.Manufacturer;Model=$cs.Model;Serial=$b.SerialNumber;SKU=$cs.SystemSKUNumber;UUID=$p.UUID;BoardVendor=$bb.Manufacturer;BoardModel=$bb.Product;
BIOS=("$($b.Manufacturer) $($b.SMBIOSBIOSVersion)");CPU=$cpu[0].Name;Cores=($cpu|Measure-Object NumberOfLogicalProcessors -Sum).Sum;RAM=$ram;
Chassis=@($en.ChassisTypes)[0];BatDesign=$bs.DesignedCapacity;BatFull=$bf.FullChargedCapacity;BatCycles=$bc.CycleCount} | ConvertTo-Json -Compress`

func collectWindows() *cert.ComputerSection {
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psInventory)
	hide(cmd)
	out, err := cmd.Output()
	if err != nil {
		return &cert.ComputerSection{}
	}
	return parseWindows(out)
}

func parseWindows(out []byte) *cert.ComputerSection {
	var w struct {
		Vendor, Model, Serial, SKU, UUID, BoardVendor, BoardModel, BIOS, CPU string
		Cores                                                                int
		RAM                                                                  float64
		Chassis                                                              int
		BatDesign, BatFull                                                   float64
		BatCycles                                                            int
	}
	c := &cert.ComputerSection{}
	if json.Unmarshal(bytes.TrimSpace(out), &w) != nil {
		return c
	}
	*c = cert.ComputerSection{Vendor: w.Vendor, Model: w.Model, Serial: w.Serial, SKU: w.SKU, UUID: w.UUID, BoardVendor: w.BoardVendor,
		BoardModel: w.BoardModel, BIOS: strings.TrimSpace(w.BIOS), CPU: w.CPU, CPUCores: w.Cores, RAMBytes: int64(w.RAM),
		ChassisType: chassis[w.Chassis], BatteryCycle: w.BatCycles}
	if w.BatDesign > 0 && w.BatFull > 0 {
		c.BatteryPct = math.Round(w.BatFull/w.BatDesign*1000) / 10
	}
	return c
}

// ---------- macOS ----------

func collectMac() *cert.ComputerSection {
	out, err := exec.Command("system_profiler", "-json", "SPHardwareDataType", "SPPowerDataType").Output()
	if err != nil {
		return &cert.ComputerSection{Vendor: "Apple"}
	}
	return parseMac(out)
}

func parseMac(out []byte) *cert.ComputerSection {
	var m struct {
		HW []map[string]interface{} `json:"SPHardwareDataType"`
		PW []map[string]interface{} `json:"SPPowerDataType"`
	}
	c := &cert.ComputerSection{Vendor: "Apple"}
	if json.Unmarshal(out, &m) != nil || len(m.HW) == 0 {
		return c
	}
	s := func(mp map[string]interface{}, k string) string { v, _ := mp[k].(string); return v }
	h := m.HW[0]
	c.Model = strings.TrimSpace(s(h, "machine_name") + " (" + s(h, "machine_model") + ")")
	if s(h, "machine_model") == "" {
		c.Model = s(h, "machine_name")
	}
	c.Serial, c.UUID, c.BIOS = s(h, "serial_number"), s(h, "platform_UUID"), s(h, "boot_rom_version")
	c.CPU = s(h, "chip_type")
	if c.CPU == "" {
		c.CPU = strings.TrimSpace(s(h, "cpu_type") + " " + s(h, "current_processor_speed"))
	}
	if n, ok := h["number_processors"].(float64); ok {
		c.CPUCores = int(n)
	} else if p := s(h, "number_processors"); strings.HasPrefix(p, "proc ") { // „proc 10:8:2“
		c.CPUCores, _ = strconv.Atoi(strings.SplitN(strings.TrimPrefix(p, "proc "), ":", 2)[0])
	}
	if f := strings.Fields(s(h, "physical_memory")); len(f) == 2 {
		n, _ := strconv.ParseFloat(f[0], 64)
		switch strings.ToUpper(f[1]) {
		case "GB":
			c.RAMBytes = int64(n * (1 << 30))
		case "TB":
			c.RAMBytes = int64(n * (1 << 40))
		}
	}
	for _, p := range m.PW {
		hi, ok := p["sppower_battery_health_info"].(map[string]interface{})
		if !ok {
			continue
		}
		if n, ok := hi["sppower_battery_cycle_count"].(float64); ok {
			c.BatteryCycle = int(n)
		}
		if v, ok := hi["sppower_battery_health_maximum_capacity"].(string); ok {
			c.BatteryPct = num(strings.TrimSuffix(v, "%"))
		}
	}
	return c
}

// Summary liefert eine kurze Zeile für Listen („Lenovo ThinkPad T14, SN PF3ABC12“).
func Summary(c *cert.ComputerSection) string {
	if c == nil {
		return ""
	}
	s := strings.TrimSpace(c.Vendor + " " + c.Model)
	if c.Serial != "" {
		s += ", SN " + c.Serial
	}
	return s
}

// Lines liefert alle Angaben als Schlüssel/Wert-Zeilen.
func Lines(c *cert.ComputerSection) [][2]string {
	var r [][2]string
	add := func(k, v string) {
		if v != "" {
			r = append(r, [2]string{k, v})
		}
	}
	add("Hersteller", c.Vendor)
	add("Modell", c.Model)
	add("Seriennummer", c.Serial)
	add("SKU", c.SKU)
	add("UUID", c.UUID)
	add("Typ", c.ChassisType)
	add("Hauptplatine", strings.TrimSpace(c.BoardVendor+" "+c.BoardModel))
	add("BIOS/Firmware", c.BIOS)
	if c.CPU != "" {
		cpu := c.CPU
		if c.CPUCores > 0 {
			cpu += fmt.Sprintf(" (%d Threads)", c.CPUCores)
		}
		add("Prozessor", cpu)
	}
	if c.RAMBytes > 0 {
		add("Arbeitsspeicher", fmt.Sprintf("%.0f GB", float64(c.RAMBytes)/(1<<30)))
	}
	if c.BatteryPct > 0 {
		add("Akku", fmt.Sprintf("%.0f %% der Nennkapazität, %d Ladezyklen", c.BatteryPct, c.BatteryCycle))
	}
	return r
}
