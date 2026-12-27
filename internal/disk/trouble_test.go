package disk

import (
	"os"
	"path/filepath"
	"testing"
)

// Lese-, Schreib- und Speicherfehler eines Laufwerks werden gemerkt, Fehler in Image-Dateien nicht.
func TestTrouble(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	f.Close() // jeder Zugriff schlägt jetzt fehl
	for _, c := range []struct {
		name string
		f    func(d *dev)
	}{
		{"lesen", func(d *dev) { _, _ = d.ReadAt(make([]byte, 1), 0) }},
		{"schreiben", func(d *dev) { _, _ = d.WriteAt(make([]byte, 1), 0) }},
		{"speichern", func(d *dev) { _ = d.Sync() }},
	} {
		NoteTrouble("")
		c.f(&dev{f: f, path: "bild", isFile: true})
		if Trouble() != "" {
			t.Errorf("%s: Datei gemerkt", c.name)
		}
		c.f(&dev{f: f, path: "laufwerk"})
		if Trouble() != "laufwerk" {
			t.Errorf("%s: nicht gemerkt", c.name)
		}
	}
	NoteTrouble("")
}
