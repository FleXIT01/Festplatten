package cert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Kann der Kettenstand nicht gespeichert werden, muss das gemeldet werden – sonst bricht die Prüfkette
// beim nächsten Zertifikat unbemerkt.
func TestChainStateWriteError(t *testing.T) {
	t.Setenv("FPT_KEY_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".fpt-chain-state"), 0o755); err != nil { // Platz belegt
		t.Fatal(err)
	}
	files, err := WriteChained(dir, NewPayload("disk-wipe", "t", "t"))
	if err == nil || !strings.Contains(err.Error(), "Kettenstand") {
		t.Fatalf("Fehler nicht gemeldet: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("das Zertifikat selbst wurde nicht geschrieben")
	}
}
