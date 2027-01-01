package part

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/disk"
)

// Blank räumt ein Laufwerk für die neue Tabelle t leer: Anfang, Ende (GPT-Sicherung) und den Beginn jeder Partition aus t.
//
// Aufruf vor dem Formatieren; geschrieben wird die Tabelle danach als Letztes. Stünde sie schon vorher da, hängte Windows
// die Partition sofort ein, sobald an derselben Stelle noch ein altes Dateisystem liegt, und verweigerte fpt dann mitten
// im Formatieren das Schreiben („Zugriff verweigert“, Issue #45).
func Blank(d disk.Device, t *Table) error {
	ss := int64(t.SectorSize)
	size := d.Size() / ss * ss
	zero := func(off int64) error {
		n := int64(Align)
		if off < 0 {
			off = 0
		}
		if off+n > size {
			n = size - off
		}
		if n <= 0 {
			return nil
		}
		if _, err := d.WriteAt(disk.AlignedBuf(int(n)), off); err != nil {
			return fmt.Errorf("Alte Partitionen entfernen: %w", err)
		}
		return nil
	}
	offs := []int64{0, size - Align}
	for _, p := range t.Partitions {
		offs = append(offs, int64(p.StartLBA)*ss)
	}
	for _, off := range offs {
		if err := zero(off); err != nil {
			return err
		}
	}
	if err := d.Sync(); err != nil {
		return err
	}
	_ = disk.RereadPartitions(d)
	return nil
}
