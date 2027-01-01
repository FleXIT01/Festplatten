package sysrepair

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/pkgrepo"
)

// Auf der EFI-Partition liegen nur Startdateien. Ist ihr Dateisystem zerstört, darf fpt es neu anlegen.

// espDirs: Dort hängen Linux-Systeme die EFI-Partition ein.
var espDirs = []string{"/boot/efi", "/efi"}

// espDir nennt den Ordner für die EFI-Partition. Ohne fstab und mit leergeräumtem /boot ist auch der Ordner weg.
func (m *Mounted) espDir(gone bool) string {
	for _, d := range espDirs {
		if full, err := pkgrepo.Rooted(m.Root, d); err == nil {
			if _, err := os.Stat(full); err == nil {
				return d
			}
		}
	}
	if gone {
		return espDirs[0]
	}
	return ""
}

func (m *Mounted) hasESP() bool {
	return m.Where["/boot/efi"] != nil || m.Where["/efi"] != nil || m.bootIsESP()
}

// lostESP: Das System nutzt eine EFI-Partition, ihr Dateisystem ist aber nicht mehr zu erkennen.
func (m *Mounted) lostESP() bool {
	pi := isRaspberry(m.Root)
	if pi && m.Where[piBoot] != nil || !pi && (m.hasESP() || !m.wantsESP) {
		return false
	}
	_, p, err := m.Vols.unreadableESP(m.Where["/"].Disk, pi)
	return err == nil && p != nil
}

// unreadableESP findet die EFI-Partition eines Laufwerks, wenn es genau eine gibt und sie kein Dateisystem mehr hat. pi: die
// Startpartition eines Raspberry Pi, sie ist als gewöhnliches FAT32 eingetragen.
func (vs Volumes) unreadableESP(dev string, pi bool) (*part.Table, *part.Partition, error) {
	d, err := disk.Open(dev, disk.OpenOptions{})
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return nil, nil, err
	}
	var hit *part.Partition
	for i := range t.Partitions {
		if p := &t.Partitions[i]; isESPPart(p) || pi && (p.Type == 0x0C || p.Type == 0x0B) {
			if hit != nil {
				return t, nil, nil
			}
			hit = p
		}
	}
	if hit == nil || vs.at(dev, hit.Index) != nil {
		return t, nil, nil
	}
	return t, hit, nil
}

// RestoreESP macht die zerstörte EFI-Partition eines Laufwerks wieder lesbar.
// pi ist der Name der Startpartition, wenn es ein Raspberry Pi ist, sonst leer.
func RestoreESP(dev string, vs *Volumes, pi string) error {
	t, p, err := vs.unreadableESP(dev, pi != "")
	if err != nil {
		return err
	}
	if p == nil {
		return errors.New("keine zerstörte EFI-Partition gefunden")
	}
	label := "EFI"
	if pi != "" {
		label = pi
	}
	v, err := restoreESP(dev, t, p, label)
	if err == nil {
		*vs = append(*vs, v)
	}
	return err
}

// restoreESP versucht es zuerst mit der Kopie des ersten Sektors, dann bleibt alles auf der Partition erhalten. Sonst legt
// es das Dateisystem neu an.
func restoreESP(dev string, t *part.Table, p *part.Partition, label string) (*Volume, error) {
	st, err := os.Stat(dev)
	if err != nil {
		return nil, err
	}
	ss := int64(t.SectorSize)
	node, off := PartNode(dev, p.Index), int64(0)
	if st.Mode().IsRegular() {
		node, off = dev, int64(p.StartLBA)*ss
	}
	size := int64(p.Sectors()) * ss
	f, err := os.OpenFile(node, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if b := backupSector(f, off, size, ss); b != nil {
		_, err = f.WriteAt(b, off)
	} else {
		err = fsx.FormatFAT32Exact(f, off, size, int(ss), label, uint32(p.StartLBA)) // #nosec G115 -- nur ein Hinweisfeld im Dateisystem
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	again, err := scanOne(dev, false)
	if err != nil {
		_ = again.Close()
		return nil, err
	}
	v := again.at(dev, p.Index)
	var rest Volumes
	for _, o := range again {
		if o != v {
			rest = append(rest, o)
		}
	}
	if err := rest.Close(); err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("die EFI-Partition ist nach dem Formatieren nicht lesbar")
	}
	return v, nil
}

// backupSector liefert die Kopie des ersten Sektors von FAT32 (Sektor 6), wenn sie zur Partition passt und auch die
// Dateitabelle dahinter noch da ist.
func backupSector(r io.ReaderAt, off, size, ss int64) []byte {
	b := make([]byte, ss)
	if ss < 512 || size < 64*ss {
		return nil
	}
	if _, err := r.ReadAt(b, off+6*ss); err != nil {
		return nil
	}
	reserved := int64(binary.LittleEndian.Uint16(b[14:]))
	if b[510] != 0x55 || b[511] != 0xAA || string(b[82:90]) != "FAT32   " || int64(binary.LittleEndian.Uint16(b[11:])) != ss ||
		reserved < 7 || int64(binary.LittleEndian.Uint32(b[32:]))*ss > size {
		return nil
	}
	fat, second := make([]byte, ss), make([]byte, ss)
	at := off + reserved*ss
	if _, err := r.ReadAt(fat, at); err != nil {
		return nil
	}
	if _, err := r.ReadAt(second, at+int64(binary.LittleEndian.Uint32(b[36:]))*ss); err != nil {
		return nil
	}
	if fat[0] != b[21] || fat[1] != 0xFF || fat[2] != 0xFF || fat[3]&0x0F != 0x0F || !bytes.Equal(fat, second) {
		return nil
	}
	return b
}
