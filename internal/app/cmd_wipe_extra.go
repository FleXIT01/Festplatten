package app

import (
	"fmt"

	"github.com/flexit01/festplatten/internal/carve"
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/ui"
)

// partitionRange liefert den Byte-Bereich einer Partition (für „wipe --part N“).
func partitionRange(path string, n int) (int64, int64, error) {
	d, err := openRead(path, false)
	if err != nil {
		return 0, 0, err
	}
	defer d.Close()
	t, err := part.Read(d)
	if err != nil {
		return 0, 0, err
	}
	for _, p := range t.Partitions {
		if p.Index == n {
			ss := int64(t.SectorSize)
			return int64(p.StartLBA) * ss, int64(p.EndLBA+1) * ss, nil
		}
	}
	return 0, 0, fmt.Errorf("Partition %d nicht gefunden", n)
}

// recoveryProof durchsucht den gelöschten Bereich per Carving (Trockenlauf) und meldet, ob noch
// Dateien auffindbar sind. 0 Funde = Löschung bewiesen wirksam.
func recoveryProof(d disk.Device, start, end int64) (int, string) {
	if end <= 0 || end > d.Size() {
		end = d.Size()
	}
	st, err := carve.Run(d, carve.Options{Formats: carve.Formats, DryRun: true, Start: start, End: end, MinSize: 512, Stop: &Stop})
	if err != nil {
		return -1, "nicht durchführbar: " + err.Error()
	}
	if st.Unfinished { // angehalten: nichts gefunden heißt dann nicht „nichts mehr da“
		return -1, fmt.Sprintf("abgebrochen – kein Ergebnis (nur %s durchsucht)", ui.SI(st.Scanned))
	}
	if len(st.Files) == 0 {
		return 0, fmt.Sprintf("bestanden – keine Datei mehr auffindbar (%s durchsucht)", ui.SI(st.Scanned))
	}
	return len(st.Files), fmt.Sprintf("%d mögliche Dateireste gefunden – Löschung prüfen (%s durchsucht)", len(st.Files), ui.SI(st.Scanned))
}
