package disk

import (
	"os"
	"path/filepath"
	"testing"
)

// Eine Abbild-Datei, deren Größe kein Vielfaches von 4096 ist, lässt sich auch mit Direktzugriff bis zum Ende lesen.
func TestKrummeDateiBisZumEnde(t *testing.T) {
	p := filepath.Join(t.TempDir(), "krumm.img")
	if err := os.WriteFile(p, make([]byte, 3<<20+777), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p, OpenOptions{Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	b := AlignedBuf(1<<20 + 777)
	if err := ReadFull(d, b, 2<<20); err != nil {
		t.Fatal(err)
	}
}
