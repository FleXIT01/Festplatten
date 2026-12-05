package disk_test

import (
	"runtime"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Ein Offset weit hinter dem Laufwerksende (z. B. aus einer beschädigten EBR-Kette) muss sofort
// abgelehnt werden. Vorher wurde end-off auf 32-Bit-Systemen nach int abgeschnitten, konnte positiv
// werden und führte zu einer Speicheranforderung von über einem Gigabyte (Fund des 32-Bit-Fuzzings).
func TestReadSectorsFarBeyondEnd(t *testing.T) {
	d := testutil.NewMemDisk(8 << 20)
	size := d.Size()
	for _, off := range []int64{size, size + 512, size + 1<<32 - 1<<20, size + 1<<32 - 1746927616, 1 << 41, -512} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := disk.ReadSectors(d, off, 512)
		runtime.ReadMemStats(&after)
		if err == nil {
			t.Errorf("Offset %d: kein Fehler", off)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
			t.Errorf("Offset %d: %d Byte angefordert", off, got)
		}
	}
	// Normalfall und Lesen bis knapp ans Ende funktionieren weiter
	if b, err := disk.ReadSectors(d, size-512, 512); err != nil || len(b) != 512 {
		t.Fatalf("letzter Sektor: %v, %d Byte", err, len(b))
	}
	if b, err := disk.ReadSectors(d, size-512, 4096); err != nil || len(b) != 512 {
		t.Fatalf("über das Ende: %v, %d Byte (erwartet gekürzt auf 512)", err, len(b))
	}
}
