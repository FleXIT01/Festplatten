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
	st, err := Run(src, dst, Options{MapFile: filepath.Join(t.TempDir(), "map")})
	if err == nil || !strings.Contains(err.Error(), "Sync") {
		t.Fatalf("Sync-Fehler nicht gemeldet: %v", err)
	}
	if st == nil || st.Saved != nil {
		t.Fatalf("Rettungsstand trotz fehlgeschlagenem Sync gespeichert: %+v", st)
	}
}

// Die Map darf nichts als gerettet führen, was nicht dauerhaft auf dem Ziel liegt: Schlägt das Sync fehl,
// bleibt die Map auf dem letzten sicheren Stand.
func TestRescueMapNotAheadOfSync(t *testing.T) {
	src := testutil.NewMemDisk(1 << 20)
	dst := testutil.NewMemDisk(1 << 20)
	dst.SyncErr = errors.New("E/A-Fehler")
	mapFile := filepath.Join(t.TempDir(), "map")
	m := NewMap(src.Size())
	m.Set(0, 512, Finished)
	if err := m.Save(mapFile, ""); err != nil {
		t.Fatal(err)
	}
	st, err := Run(src, dst, Options{MapFile: mapFile})
	want := MapCounts{Rescued: 512, Pending: src.Size() - 512}
	if err == nil || st == nil || st.Rescued != src.Size() || st.Saved == nil || *st.Saved != want {
		t.Fatalf("sicherer Rettungsstand nach Sync-Fehler: %+v, Fehler: %v", st, err)
	}
	loaded, err := LoadMap(mapFile, src.Size())
	if err != nil || loaded.counts() != want {
		t.Fatalf("Mapdatei wurde trotz Sync-Fehler verändert: %+v, Fehler: %v", loaded, err)
	}
}
