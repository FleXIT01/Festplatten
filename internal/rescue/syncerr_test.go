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

// Die Map darf nichts als gerettet führen, was nicht dauerhaft auf dem Ziel liegt: Schlägt das Sync fehl,
// bleibt die Map auf dem letzten sicheren Stand.
func TestRescueMapNotAheadOfSync(t *testing.T) {
	src := testutil.NewMemDisk(1 << 20)
	dst := testutil.NewMemDisk(1 << 20)
	dst.SyncErr = errors.New("E/A-Fehler")
	mapFile := filepath.Join(t.TempDir(), "map")
	Run(src, dst, Options{MapFile: mapFile})
	if m, err := LoadMap(mapFile, src.Size()); err == nil {
		if tot := m.Totals(); tot[Finished] > 0 {
			t.Fatalf("Map führt %d Byte als gerettet, obwohl das Ziel nie synchronisiert wurde", tot[Finished])
		}
	}
}
