package usb

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
	"github.com/flexit01/festplatten/internal/part"
)

// Der Bereich FPT-DATEN liegt auf dem fpt-Live-Stick hinter dem Live-System: eine FAT32-Partition, die Windows, macOS und
// Linux lesen. Dorthin sichert das Live-System Zertifikate, Nachweise und Berichte. Er beginnt immer an derselben Stelle,
// damit beim Aktualisieren auch ein größeres Live-System davor Platz hat.
const (
	DataLabel = "FPT-DATEN"
	DataStart = int64(1) << 30
	minData   = int64(300) << 20 // darunter gibt es kein gültiges FAT32
)

// DataArea meldet, ob auf d ein eingetragener Bereich FPT-DATEN liegt.
func DataArea(d disk.Device) bool {
	mbr, err := disk.ReadSectors(d, 0, 4096)
	return err == nil && dataEntry(mbr) != nil && dataFormatted(d)
}

// dataEntry ist der Eintrag des Bereichs in der Partitionstabelle, nil, wenn es keinen gibt.
func dataEntry(mbr []byte) []byte {
	if len(mbr) < 512 || mbr[510] != 0x55 || mbr[511] != 0xAA {
		return nil
	}
	for i := 446; i < 510; i += 16 {
		if e := mbr[i : i+16]; e[4] == 0x0C && int64(binary.LittleEndian.Uint32(e[8:]))*512 == DataStart {
			return e
		}
	}
	return nil
}

func dataFormatted(d disk.Device) bool {
	if d.Size() < DataStart+minData {
		return false
	}
	b, err := disk.ReadSectors(d, DataStart, 4096)
	return err == nil && b[510] == 0x55 && b[511] == 0xAA && strings.HasPrefix(string(b[82:90]), "FAT32") &&
		strings.TrimRight(string(b[71:82]), " ") == DataLabel
}

// AddData legt FPT-DATEN hinter dem frisch geschriebenen Live-System an und liefert die Größe; 0 heißt: Der Stick ist zu
// klein dafür (das ist kein Fehler, er startet trotzdem).
func AddData(d disk.Device, isoSize int64) (int64, error) {
	if d.SectorSize() != 512 || isoSize > DataStart {
		return 0, fmt.Errorf("Der Bereich %s geht auf diesem Stick nicht", DataLabel)
	}
	end := (d.Size() - part.Align) / part.Align * part.Align
	if limit := int64(2) << 40; end > limit {
		end = limit
	}
	size := end - DataStart
	if size < minData {
		return 0, nil
	}
	// Erst formatieren, dann eintragen: Bricht es ab, gibt es keinen halben Bereich.
	if err := fsx.FormatFAT32(sectorRW{d}, DataStart, size, 512, DataLabel, uint32(DataStart/512)); err != nil {
		return 0, err
	}
	if err := d.Sync(); err != nil {
		return 0, err
	}
	if err := addAfterISO(d, DataStart, size, "fat32"); err != nil {
		return 0, err
	}
	if err := d.Sync(); err != nil {
		return 0, err
	}
	if !DataArea(d) {
		return 0, fmt.Errorf("Der Bereich %s ließ sich nicht zurücklesen (Stick defekt?)", DataLabel)
	}
	_ = disk.RereadPartitions(d)
	return size, nil
}

// KeepData liefert das neue Live-System so, dass der vorhandene Eintrag für FPT-DATEN beim Aktualisieren stehen bleibt:
// Er steckt im selben Sektor wie der Startcode und wäre sonst nach jedem Aktualisieren weg.
func KeepData(iso io.ReaderAt, isoSize int64, d disk.Device) (io.ReaderAt, error) {
	old, err := disk.ReadSectors(d, 0, 4096)
	if err != nil {
		return nil, err
	}
	e := dataEntry(old)
	if e == nil {
		return iso, nil
	}
	if isoSize > DataStart {
		return nil, fmt.Errorf("Das neue Live-System ist zu groß für den Platz vor %s – bitte die Dateien von dort sichern und den Stick neu erstellen", DataLabel)
	}
	mbr := make([]byte, 512)
	if _, err := iso.ReadAt(mbr, 0); err != nil {
		return nil, err
	}
	for i := 446; i < 510; i += 16 {
		if mbr[i+4] == 0xEE {
			break
		}
		if mbr[i+4] == 0 && binary.LittleEndian.Uint32(mbr[i+12:]) == 0 {
			copy(mbr[i:i+16], e)
			return patched{iso, mbr}, nil
		}
	}
	return nil, fmt.Errorf("In der Partitionstabelle des Abbilds ist kein Platz mehr")
}

// patched ist r mit anderem Anfang.
type patched struct {
	r    io.ReaderAt
	head []byte
}

func (p patched) ReadAt(b []byte, off int64) (int, error) {
	n, err := p.r.ReadAt(b, off)
	if off < int64(len(p.head)) {
		copy(b[:n], p.head[off:])
	}
	return n, err
}
