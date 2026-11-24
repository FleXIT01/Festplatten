//go:build linux

package disk

import (
	"strings"
	"testing"
)

// Prüft nur die Schutzlogik (öffnet nichts zum Schreiben): Partitionen des
// Systemlaufwerks müssen genauso gesperrt sein wie das Laufwerk selbst.
func TestSystemPartitionProtected(t *testing.T) {
	list, err := List()
	if err != nil {
		t.Skip(err)
	}
	for _, d := range list {
		if !d.System {
			continue
		}
		if _, err := CheckWritable(d.Path, false); err == nil {
			t.Fatalf("Systemlaufwerk %s nicht gesperrt", d.Path)
		}
		for _, p := range d.Partitions {
			_, err := CheckWritable(p.Path, false)
			if err == nil || !strings.Contains(err.Error(), "Systemlaufwerk") {
				t.Fatalf("Partition %s des Systemlaufwerks nicht gesperrt: %v", p.Path, err)
			}
			t.Logf("gesperrt: %s (%v)", p.Path, err)
		}
		return
	}
	t.Skip("kein Systemlaufwerk erkannt")
}
