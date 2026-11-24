package part

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// RepairBoot stellt beschädigte Bootsektoren von NTFS, FAT32 und exFAT aus
// den vom Dateisystem selbst angelegten Sicherungskopien wieder her.
// start und size in Bytes (size 0 = unbekannt, nur FAT32/exFAT möglich).
func RepairBoot(d disk.Device, start, size int64, write bool) (string, error) {
	ss := int64(512)
	cur, err := disk.ReadSectors(d, start, 512)
	if err != nil {
		return "", err
	}
	if inf := fsx.ParseBoot(cur); inf != nil {
		return fmt.Sprintf("Bootsektor ist intakt (%s) – keine Reparatur nötig", inf.Type), nil
	}
	copySectors := func(from, to int64, n int64) error {
		if !write {
			return nil
		}
		b, err := disk.ReadSectors(d, from, int(n*ss))
		if err != nil {
			return err
		}
		if err := disk.WriteSectors(d, to, b); err != nil {
			return err
		}
		return d.Sync()
	}
	// FAT32: Sicherung in Sektor 6 (Boot), 7 (FSInfo), 8
	if b, err := disk.ReadSectors(d, start+6*ss, 512); err == nil {
		if inf := fsx.ParseBoot(b); inf != nil && inf.Type == "FAT32" {
			if err := copySectors(start+6*ss, start, 3); err != nil {
				return "", err
			}
			return "FAT32-Bootsektor aus Sicherungskopie (Sektor 6) wiederhergestellt", nil
		}
	}
	// exFAT: Sicherungs-Bootregion in Sektoren 12–23
	if b, err := disk.ReadSectors(d, start+12*ss, 512); err == nil {
		if inf := fsx.ParseBoot(b); inf != nil && inf.Type == "exFAT" {
			if err := copySectors(start+12*ss, start, 12); err != nil {
				return "", err
			}
			return "exFAT-Bootregion aus Sicherung (Sektoren 12–23) wiederhergestellt", nil
		}
	}
	// NTFS: Sicherung im letzten Sektor der Partition
	if size > 0 {
		for _, cand := range []int64{start + size - ss, start + size - 2*ss, start + size/2*2 - ss} {
			b, err := disk.ReadSectors(d, cand, 512)
			if err != nil {
				continue
			}
			if inf := fsx.ParseBoot(b); inf != nil && inf.Type == "NTFS" {
				if err := copySectors(cand, start, 1); err != nil {
					return "", err
				}
				return fmt.Sprintf("NTFS-Bootsektor aus Sicherung am Partitionsende (Offset %d) wiederhergestellt", cand), nil
			}
		}
	}
	return "", fmt.Errorf("keine gültige Sicherungskopie eines Bootsektors gefunden")
}
