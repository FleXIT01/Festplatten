package fleet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Volle Platte: Ein Zertifikat, das nicht im Verzeichnis steht, darf nicht als angenommen gelten, sonst ist es nach
// der nächsten Zustellung verloren.
func TestStoreDiskFull(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := fuzzSigned(t, "0badc0de-0000-4000-8000-000000000001", "Modell", "S1", "")
	index := filepath.Join(s.Dir, "index.jsonl")
	if err := os.Symlink("/dev/full", index); err != nil {
		t.Skip(err)
	}
	if _, err := s.Store(b, "test", "x"); err == nil {
		t.Fatal("Erfolg gemeldet, obwohl das Verzeichnis nicht geschrieben wurde")
	}
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store(b, "test", "x"); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Records()); n != 1 {
		t.Errorf("%d Einträge nach erneuter Zustellung, erwartet 1", n)
	}
	got, err := os.ReadFile(filepath.Join(s.Dir, "zertifikate", "0badc0de-0000-4000-8000-000000000001.json"))
	if err != nil || !bytes.Equal(got, b) {
		t.Errorf("Zertifikat: %v", err)
	}
}
