package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fpt photos dups + sort end to end (ohne EXIF: nach Dateidatum).
func TestPhotosCommand(t *testing.T) {
	src := t.TempDir()
	// zwei gleiche „Fotos“ + ein anderes (echte JPEG-Signatur, damit isPhoto greift über Endung)
	a := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3, 4, 5, 6, 0xFF, 0xD9}
	os.WriteFile(filepath.Join(src, "a.jpg"), a, 0o644)
	os.WriteFile(filepath.Join(src, "b.jpg"), a, 0o644)
	os.WriteFile(filepath.Join(src, "c.jpg"), append(a, 9), 0o644)
	if o := mustOK(t, "photos", "dups", src); !strings.Contains(o, "Gruppen: 1,") && !strings.Contains(o, "Groups: 1,") {
		t.Fatalf("dups: %s", o)
	}
	dst := t.TempDir()
	o := mustOK(t, "photos", "sort", src, dst)
	if !strings.Contains(o, "kopiert") && !strings.Contains(o, "copied") {
		t.Fatalf("sort: %s", o)
	}
	// 2 eindeutige Dateien einsortiert (a==b Duplikat übersprungen)
	n := 0
	filepath.Walk(dst, func(p string, fi os.FileInfo, _ error) error {
		if fi != nil && !fi.IsDir() {
			n++
		}
		return nil
	})
	if n != 2 {
		t.Fatalf("erwartet 2 einsortierte Dateien, %d", n)
	}
}
