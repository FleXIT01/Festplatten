package resize

import (
	"encoding/binary"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// fixBoot passt nach dem Verschieben die Felder an, in denen NTFS, FAT und exFAT ihren eigenen
// Startsektor auf dem Laufwerk speichern („hidden sectors“ bzw. PartitionOffset). Windows startet
// sonst nicht (BIOS) bzw. meldet das Laufwerk als beschädigt. Ext, XFS, btrfs kennen kein solches Feld.
// Der Aufruf ist wiederholbar: Felder, die schon stimmen, bleiben unverändert.
func fixBoot(d disk.Device, from, to Geom, ss int) error {
	base := int64(to.Start) * int64(ss)
	b := disk.AlignedBuf(4096)
	if _, err := d.ReadAt(b, base); err != nil {
		return err
	}
	if ss > len(b) || ss < 512 {
		return nil
	}
	sec := b[:ss]
	oem := string(sec[3:11])
	switch {
	case oem == "NTFS    ":
		bps := int64(binary.LittleEndian.Uint16(sec[11:]))
		if bps == 0 {
			return nil
		}
		if err := fixHidden(d, base, ss, from, to, bps); err != nil {
			return err
		}
		// Sicherung des Bootsektors im letzten Sektor des Volumes
		tot := int64(binary.LittleEndian.Uint64(sec[0x28:]))
		bak := base + tot*bps
		if bak+int64(ss) <= base+int64(to.Sectors())*int64(ss) {
			return fixHiddenIf(d, bak, ss, from, to, bps, "NTFS    ")
		}
		return nil
	case oem == "EXFAT   ":
		return fixExFAT(d, base, ss, from, to)
	}
	if sec[510] == 0x55 && sec[511] == 0xAA && looksFAT(sec) {
		bps := int64(binary.LittleEndian.Uint16(sec[11:]))
		if err := fixHidden(d, base, ss, from, to, bps); err != nil {
			return err
		}
		if strings.HasPrefix(string(sec[0x52:0x5A]), "FAT32") {
			if bk := int64(binary.LittleEndian.Uint16(sec[0x32:])); bk > 0 && bk < 32 {
				return fixHiddenIf(d, base+bk*bps, ss, from, to, bps, "")
			}
		}
	}
	return nil
}

func looksFAT(b []byte) bool {
	bps := binary.LittleEndian.Uint16(b[11:])
	spc := b[13]
	return (bps == 512 || bps == 1024 || bps == 2048 || bps == 4096) && spc != 0 && spc&(spc-1) == 0 && (b[16] == 1 || b[16] == 2)
}

// fixHidden setzt „hidden sectors“ (0x1C) im Bootsektor an Byte off, wenn es auf den alten Anfang zeigte.
func fixHidden(d disk.Device, off int64, ss int, from, to Geom, bps int64) error {
	return fixHiddenIf(d, off, ss, from, to, bps, "")
}

func fixHiddenIf(d disk.Device, off int64, ss int, from, to Geom, bps int64, oem string) error {
	b := disk.AlignedBuf(4096)[:ss]
	if _, err := d.ReadAt(b, off); err != nil {
		return err
	}
	if oem != "" && string(b[3:11]) != oem {
		return nil
	}
	if b[510] != 0x55 || b[511] != 0xAA {
		return nil
	}
	oldV := uint64(from.Start) * uint64(ss) / uint64(bps)
	newV := uint64(to.Start) * uint64(ss) / uint64(bps)
	cur := uint64(binary.LittleEndian.Uint32(b[0x1C:]))
	if cur == newV&0xFFFFFFFF || cur != oldV&0xFFFFFFFF || newV > 0xFFFFFFFF {
		return nil
	}
	binary.LittleEndian.PutUint32(b[0x1C:], uint32(newV))
	if _, err := d.WriteAt(b, off); err != nil {
		return err
	}
	return d.Sync()
}

// fixExFAT setzt PartitionOffset (0x40) im Haupt- und Sicherungs-Bootbereich und rechnet die
// Prüfsumme (Sektor 11 bzw. 23) neu.
func fixExFAT(d disk.Device, base int64, ss int, from, to Geom) error {
	b := make([]byte, 512)
	if _, err := d.ReadAt(b, base); err != nil {
		return err
	}
	shift := b[108]
	if shift < 9 || shift > 12 {
		return nil
	}
	vs := int64(1) << shift
	oldV := uint64(int64(from.Start) * int64(ss) / vs)
	newV := uint64(int64(to.Start) * int64(ss) / vs)
	for _, region := range []int64{0, 12} {
		start := base + region*vs
		boot := make([]byte, 12*vs)
		if _, err := d.ReadAt(boot, start); err != nil {
			return err
		}
		if string(boot[3:11]) != "EXFAT   " {
			continue
		}
		cur := binary.LittleEndian.Uint64(boot[0x40:])
		if cur == 0 || cur == newV || cur != oldV {
			continue
		}
		binary.LittleEndian.PutUint64(boot[0x40:], newV)
		sum := exfatBootChecksum(boot[:11*vs], vs)
		for i := int64(0); i < vs; i += 4 {
			binary.LittleEndian.PutUint32(boot[11*vs+i:], sum)
		}
		if _, err := d.WriteAt(boot, start); err != nil {
			return err
		}
	}
	return d.Sync()
}

// exfatBootChecksum: Prüfsumme über die Sektoren 0–10, ohne VolumeFlags (106, 107) und PercentInUse (112).
func exfatBootChecksum(b []byte, vs int64) uint32 {
	var sum uint32
	for i := int64(0); i < int64(len(b)); i++ {
		if i == 106 || i == 107 || i == 112 {
			continue
		}
		sum = (sum>>1 | sum<<31) + uint32(b[i])
	}
	return sum
}
