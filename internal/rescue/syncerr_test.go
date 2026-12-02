package rescue

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Schlägt das abschließende Sync des Ziels fehl, darf die Rettung nicht als vollständig gelten.
func TestRescueSyncErrorReported(t *testing.T) {
	src := testutil.NewMemDisk(1 << 20)
	dst := testutil.NewMemDisk(1 << 20)
	dst.SyncErr = errors.New("E/A-Fehler")
	_, err := Run(src, dst, Options{MapFile: filepath.Join(t.TempDir(), "map")})
	if err == nil || !strings.Contains(err.Error(), "Sync") {
		t.Fatalf("Sync-Fehler nicht gemeldet: %v", err)
	}
}
