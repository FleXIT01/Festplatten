package usb

import (
	"bytes"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// BootReport: was auf einem fertigen Stick zum Starten gefunden wurde.
type BootReport struct {
	Table     string   // gpt, mbr, none
	ISOHybrid bool     // ISO-9660 mit Partitionstabelle (übliche Linux-Installations-ISO)
	BIOSCode  bool     // Startcode im MBR (Start im BIOS/CSM-Modus)
	EFI       []string // gefundene UEFI-Startdateien, z. B. EFI/BOOT/BOOTX64.EFI
	Pi        []string // Startdateien des Raspberry Pi (config.txt, start*.elf, kernel*.img)
	FATParts  int      // gelesene FAT-Partitionen
}

// UEFIFile: Name der UEFI-Startdatei je Architektur.
var UEFIFile = map[string]string{"amd64": "BOOTX64.EFI", "arm64": "BOOTAA64.EFI", "armhf": "BOOTARM.EFI"}

// HasEFI meldet, ob die UEFI-Startdatei für arch vorhanden ist.
func (r *BootReport) HasEFI(arch string) bool {
	for _, f := range r.EFI {
		if strings.EqualFold(f, "EFI/BOOT/"+UEFIFile[arch]) {
			return true
		}
	}
	return false
}

// PiBootable: Pi-Startdateien vollständig (Firmware-Konfiguration + Firmware oder Kernel des Pi 5).
func (r *BootReport) PiBootable() bool {
	cfg, fw := false, false
	for _, f := range r.Pi {
		l := strings.ToLower(f)
		switch {
		case l == "config.txt":
			cfg = true
		case strings.HasPrefix(l, "start") && strings.HasSuffix(l, ".elf"), strings.HasPrefix(l, "kernel") && strings.HasSuffix(l, ".img"), l == "boot.img":
			fw = true
		}
	}
	return cfg && fw
}

// CheckBoot liest den geschriebenen Stick zurück und sucht die Startstrukturen: Partitionstabelle,
// BIOS-Startcode, UEFI-Startdateien in FAT-Partitionen (auch der EFI-Partition in Hybrid-ISOs) und
// die Startdateien des Raspberry Pi.
func CheckBoot(d disk.Device) (*BootReport, error) {
	r := &BootReport{Table: "none"}
	// ganze 4-KiB-Blöcke lesen: Sticks sind oft ohne Seitencache geöffnet (nur ausgerichtete Zugriffe)
	mbr, err := disk.ReadSectors(d, 0, 4096)
	if err != nil {
		return nil, err
	}
	r.BIOSCode = mbr[510] == 0x55 && mbr[511] == 0xAA && !bytes.Equal(mbr[:440], make([]byte, 440))
	if pvd, err := disk.ReadSectors(d, 0x8000, 4096); err == nil && string(pvd[1:6]) == "CD001" {
		r.ISOHybrid = true
	}
	t, err := part.Read(d)
	if err != nil {
		return nil, err
	}
	r.Table = t.Kind
	var offs []int64
	if t.WholeFS != nil {
		offs = append(offs, 0)
	}
	for _, p := range t.Partitions {
		offs = append(offs, int64(p.StartLBA)*int64(t.SectorSize))
		if t.SectorSize != 512 { // Hybrid-ISOs geben Partitionen teils in 512-Byte-Sektoren an
			offs = append(offs, int64(p.StartLBA)*512)
		}
	}
	seen := map[int64]bool{}
	for _, off := range offs {
		if seen[off] || off < 0 || off >= d.Size() {
			continue
		}
		seen[off] = true
		f, err := fsx.OpenFAT(d, off)
		if err != nil {
			continue
		}
		r.FATParts++
		list, err := f.List(false, nil)
		if err != nil {
			continue
		}
		for _, e := range list {
			if e.Dir || e.Deleted {
				continue
			}
			p := strings.TrimPrefix(strings.ReplaceAll(e.Path, "\\", "/"), "/")
			up := strings.ToUpper(p)
			if strings.HasPrefix(up, "EFI/BOOT/BOOT") && strings.HasSuffix(up, ".EFI") {
				r.EFI = append(r.EFI, p)
			}
			if !strings.Contains(p, "/") {
				l := strings.ToLower(p)
				if l == "config.txt" || (strings.HasPrefix(l, "start") && strings.HasSuffix(l, ".elf")) || (strings.HasPrefix(l, "kernel") && strings.HasSuffix(l, ".img")) || l == "boot.img" {
					r.Pi = append(r.Pi, p)
				}
			}
		}
	}
	return r, nil
}

// Summary: lesbare Zusammenfassung für arch und Art (iso, img, tar); ok = startfähig.
func (r *BootReport) Summary(arch, kind string) (lines []string, ok bool) {
	tbl := map[string]string{"gpt": "GPT", "mbr": "MBR", "none": ui.T("keine")}[r.Table]
	if r.ISOHybrid {
		tbl += ", ISO-Hybrid"
	}
	lines = append(lines, ui.T("Partitionstabelle")+": "+tbl)
	if kind == "img" || kind == "tar" {
		if r.PiBootable() {
			lines = append(lines, ui.T("Raspberry-Pi-Startdateien vorhanden")+": "+strings.Join(limit(r.Pi, 6), ", "))
			ok = true
		}
		if r.HasEFI(arch) { // z. B. Alpine/Ubuntu für Pi zusätzlich mit UEFI
			lines = append(lines, ui.T("UEFI-Startdatei vorhanden")+": EFI/BOOT/"+UEFIFile[arch])
			ok = true
		}
		if !ok {
			lines = append(lines, ui.T("keine Raspberry-Pi-Startdateien (config.txt, start*.elf bzw. kernel*.img) gefunden"))
		}
		return lines, ok
	}
	if r.HasEFI(arch) {
		lines = append(lines, ui.Tf("UEFI-Start: EFI/BOOT/%s vorhanden", UEFIFile[arch]))
		ok = true
	} else {
		lines = append(lines, ui.Tf("UEFI-Startdatei EFI/BOOT/%s nicht gefunden", UEFIFile[arch]))
	}
	if arch == "amd64" {
		if r.BIOSCode {
			lines = append(lines, ui.T("BIOS/CSM-Start: Startcode im MBR vorhanden"))
		} else {
			lines = append(lines, ui.T("kein BIOS-Startcode im MBR (nur UEFI-Start)"))
		}
	}
	return lines, ok
}

func limit(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string{}, s[:n]...), "…")
	}
	return s
}
