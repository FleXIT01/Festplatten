package imaging

import "testing"

// Volles Ziellaufwerk: Fehler melden und nichts im Hintergrund weiterlaufen lassen.
func TestCompressedDiskFull(t *testing.T) {
	noLeak(t)
	d := mixedDisk(t)
	for i := 0; i < 20; i++ {
		if _, err := createCompressed(d, "/dev/full", Options{Compress: true, BlockSize: 16 << 10}); err == nil {
			t.Fatal("kein Fehler bei vollem Laufwerk")
		}
	}
}
