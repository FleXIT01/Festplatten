package part

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// Umwandlung MBR ↔ GPT ohne Datenverlust: Lage und Größe jeder Partition bleiben gleich,
// nur die Tabelle wird neu geschrieben (Typen werden übersetzt). Die Daten der Partitionen
// werden nicht berührt.

// mbrToGPT ordnet MBR-Typen den GPT-Typen zu.
var mbrToGPT = map[byte]string{
	0x01: "windows", 0x04: "windows", 0x06: "windows", 0x07: "windows", 0x0B: "windows", 0x0C: "windows", 0x0E: "windows",
	0x11: "windows", 0x14: "windows", 0x16: "windows", 0x17: "windows", 0x1B: "windows", 0x1C: "windows", 0x1E: "windows",
	0x27: "winre", 0x42: "ldm-data", 0x82: "swap", 0x83: "linux", 0x8E: "lvm", 0xFD: "raid", 0xEF: "efi",
	0xAF: "hfs", 0xA5: "freebsd", 0xBF: "zfs",
}

// gptToMBR ordnet GPT-Typen den MBR-Typen zu (Windows-Daten je nach Dateisystem).
var gptToMBR = map[string]byte{
	"windows": 0x07, "winre": 0x27, "ldm-data": 0x42, "swap": 0x82, "linux": 0x83, "linux-root-x86-64": 0x83,
	"linux-home": 0x83, "xbootldr": 0x83, "lvm": 0x8E, "raid": 0xFD, "efi": 0xEF, "hfs": 0xAF, "freebsd": 0xA5,
	"luks": 0x83,
}

// ohne Daten: dürfen bei GPT → MBR entfallen
var gptDroppable = map[string]string{
	"msr":       "Microsoft-reserviert (enthält keine Daten)",
	"bios-boot": "BIOS-Boot (nur für GRUB auf GPT nötig)",
}

func gptAlias(g GUID) string {
	s := g.String()
	for _, t := range gptTypes {
		if t.guid == s {
			return t.alias
		}
	}
	return ""
}

// Convert baut aus der Tabelle von d eine gleichwertige Tabelle der Art to ("gpt" oder "mbr").
// Geschrieben wird nichts. Hinweise beschreiben Folgen (z. B. Startart), Fehler verhindern
// die Umwandlung (Partitionen kollidieren mit dem Platz der neuen Tabelle, zu viele, zu groß).
func Convert(d disk.Device, to string) (*Table, []string, error) {
	to = strings.ToLower(to)
	if to != "gpt" && to != "mbr" {
		return nil, nil, errors.New("Tabellentyp gpt oder mbr")
	}
	old, err := Read(d)
	if err != nil {
		return nil, nil, err
	}
	if old.Kind == to {
		return nil, nil, fmt.Errorf("das Laufwerk hat bereits eine %s-Tabelle", strings.ToUpper(to))
	}
	if old.Kind != "gpt" && old.Kind != "mbr" {
		return nil, nil, fmt.Errorf("Auf dem Laufwerk ist keine Partitionstabelle (gefunden: %s)", old.Kind)
	}
	if old.Hybrid {
		return nil, nil, errors.New("Hybrid-MBR (GPT mit zusätzlichen MBR-Einträgen) wird nicht umgewandelt")
	}
	nt := NewTable(d, to)
	var notes []string
	parts := append([]Partition(nil), old.Partitions...)
	sort.Slice(parts, func(i, j int) bool { return parts[i].StartLBA < parts[j].StartLBA })
	first, last := nt.usableRange()
	for _, p := range parts {
		if p.Type == 0x05 || p.Type == 0x0F || p.Type == 0x85 { // erweiterter Container
			continue
		}
		np := Partition{StartLBA: p.StartLBA, EndLBA: p.EndLBA, Name: p.Name, Bootable: p.Bootable}
		label := fmt.Sprintf("Partition %d (LBA %d–%d)", p.Index, p.StartLBA, p.EndLBA)
		if to == "gpt" {
			alias, ok := mbrToGPT[p.Type]
			if !ok {
				return nil, nil, fmt.Errorf("%s: MBR-Typ 0x%02X hat keine GPT-Entsprechung", label, p.Type)
			}
			np.TypeGUID, _ = GPTType(alias)
			np.GUID = NewGUID()
			if np.Name == "" && p.FS != nil {
				np.Name = p.FS.Label
			}
			if p.Bootable {
				np.Attrs |= 1 << 2 // „Legacy BIOS bootable“
			}
		} else {
			alias := gptAlias(p.TypeGUID)
			if why, ok := gptDroppable[alias]; ok {
				notes = append(notes, fmt.Sprintf("%s entfällt: %s", label, why))
				continue
			}
			t, ok := gptToMBR[alias]
			if !ok {
				return nil, nil, fmt.Errorf("%s: GPT-Typ %s hat keine MBR-Entsprechung", label, GPTTypeName(p.TypeGUID))
			}
			if alias == "windows" && p.FS != nil {
				switch strings.ToUpper(p.FS.Type) {
				case "FAT32":
					t = 0x0C
				case "FAT16", "FAT12":
					t = 0x0E
				}
			}
			np.Type = t
			if p.Attrs&(1<<2) != 0 {
				np.Bootable = true
			}
		}
		if np.StartLBA < first || np.EndLBA > last {
			return nil, nil, fmt.Errorf("%s liegt im Bereich, den die %s-Tabelle selbst braucht (nutzbar %d–%d) – vorher verkleinern bzw. verschieben", label, strings.ToUpper(to), first, last)
		}
		nt.Partitions = append(nt.Partitions, np)
	}
	if to == "mbr" {
		for _, p := range nt.Partitions {
			if p.EndLBA > 0xFFFFFFFF {
				return nil, nil, errors.New("MBR unterstützt nur 2 TiB (bei 512-Byte-Sektoren) – GPT verwenden")
			}
		}
		if len(nt.Partitions) > 4 {
			// ab der vierten als logische Partitionen – braucht je einen freien Sektor davor (EBR)
			for i := 3; i < len(nt.Partitions); i++ {
				nt.Partitions[i].Logical = true
				if nt.Partitions[i].StartLBA-1 <= nt.Partitions[i-1].EndLBA {
					return nil, nil, fmt.Errorf("mehr als 4 Partitionen und kein freier Sektor vor Partition %d für eine logische Partition", i+1)
				}
			}
			notes = append(notes, fmt.Sprintf("%d Partitionen: ab der vierten als logische Partitionen", len(nt.Partitions)))
		}
		notes = append(notes, "Start danach nur noch per BIOS/CSM (oder UEFI mit MBR-Unterstützung); Windows-Startdateien ggf. mit „bcdboot“ neu einrichten")
	} else {
		notes = append(notes, "Start danach per UEFI: dafür braucht es eine EFI-Systempartition mit Bootloader (Windows: „bcdboot C:\\Windows /f UEFI“; Linux: grub-install); im BIOS UEFI-Start wählen")
		if !hasEFI(nt) {
			notes = append(notes, "Keine EFI-Systempartition vorhanden – Datenlaufwerke sind davon nicht betroffen, Systemlaufwerke schon")
		}
		if b, err := disk.ReadSectors(d, int64(old.SectorSize), int(first-1)*old.SectorSize); err == nil && !allZero(b) {
			notes = append(notes, "Bereich zwischen MBR und erster Partition enthält Daten (z. B. GRUB-Bootcode) – wird durch die GPT ersetzt")
		}
	}
	for i := range nt.Partitions {
		nt.Partitions[i].Index = i + 1
	}
	return nt, notes, nil
}

func hasEFI(t *Table) bool {
	efi, _ := GPTType("efi")
	for _, p := range t.Partitions {
		if p.TypeGUID == efi {
			return true
		}
	}
	return false
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// ClearBackupGPT entfernt nach einer Umwandlung zu MBR die Sicherungs-GPT am Laufwerksende,
// damit Systeme nicht die alte Tabelle „reparieren“.
func ClearBackupGPT(d disk.Device) error {
	ss := d.SectorSize()
	n := d.Size() / int64(ss)
	b, err := disk.ReadSectors(d, (n-1)*int64(ss), ss)
	if err != nil || string(b[:8]) != "EFI PART" {
		return err
	}
	es := int64((128*128 + ss - 1) / ss)
	z := make([]byte, (es+1)*int64(ss))
	_, err = d.WriteAt(z, (n-1-es)*int64(ss))
	return err
}
