//go:build !windows

package disk

import (
	"os"
	"path/filepath"
	"testing"
)

// Eine Verknüpfung auf ein Gerät meint das Gerät – sonst greift der Schutz der Systemplatte nicht.
// Verknüpfungen auf gewöhnliche Dateien bleiben, wie sie sind.
func TestResolvePathLink(t *testing.T) {
	dir := t.TempDir()
	dev, file, img := filepath.Join(dir, "geraet"), filepath.Join(dir, "datei"), filepath.Join(dir, "bild")
	if err := os.WriteFile(img, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", dev); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(img, file); err != nil {
		t.Fatal(err)
	}
	if got := ResolvePath(dev); got != "/dev/null" {
		t.Errorf("Gerät: %s", got)
	}
	if got := ResolvePath(file); got != file {
		t.Errorf("Datei: %s", got)
	}
}
