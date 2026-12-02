package wipe

import (
	"errors"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Schlägt Sync fehl, ist nicht sicher, dass die Daten auf dem Laufwerk sind – dann darf die Löschung
// nicht als erfolgreich gelten (früher nur ein Hinweis im Protokoll, das Zertifikat sagte „erfolgreich“).
func TestWipeSyncErrorFails(t *testing.T) {
	d := testutil.NewMemDisk(1 << 20)
	d.SyncErr = errors.New("E/A-Fehler beim Schreiben")
	r := Run(d, Options{Method: Methods["zero"], Verify: VerifyLast})
	if r.Success {
		t.Fatal("Löschung trotz fehlgeschlagenem Sync als erfolgreich gemeldet")
	}
	if !strings.Contains(r.Error, "Sync") {
		t.Fatalf("Fehlermeldung ohne Ursache: %q", r.Error)
	}
	ok := testutil.NewMemDisk(1 << 20)
	if r := Run(ok, Options{Method: Methods["zero"], Verify: VerifyLast}); !r.Success || len(r.Warnings) != 0 {
		t.Fatalf("Normalfall: Erfolg %v, Hinweise %v, Fehler %q", r.Success, r.Warnings, r.Error)
	}
}
