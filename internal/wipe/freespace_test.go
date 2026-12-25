package wipe

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
)

// faultyFill ist ein Dateisystem mit Platz für room Byte, das danach mit err antwortet.
type faultyFill struct {
	*os.File
	room    *int64
	err     error
	syncErr error
	onWrite func()
}

func (f *faultyFill) Write(b []byte) (int, error) {
	if f.onWrite != nil {
		f.onWrite()
	}
	n := int64(len(b))
	if n > *f.room {
		n = *f.room
	}
	*f.room -= n
	if n < int64(len(b)) {
		return int(n), f.err
	}
	return int(n), nil
}

func (f *faultyFill) Sync() error { return f.syncErr }

var errIO = errors.New("Ein-/Ausgabefehler")

func fakeFill(t *testing.T, room int64, full, syncErr error, onWrite func()) {
	old := createFill
	t.Cleanup(func() { createFill = old })
	createFill = func(name string) (fillFile, error) {
		if room == 0 {
			return nil, full
		}
		f, err := os.Create(name)
		if err != nil {
			return nil, err
		}
		return &faultyFill{f, &room, full, syncErr, onWrite}, nil
	}
}

func mustBeEmpty(t *testing.T, dir string) {
	t.Helper()
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("Füllung nicht weggeräumt: %v", es)
	}
}

// Nur „Laufwerk voll“ ist das erwartete Ende. Bricht das Laufwerk vorher ab, ist der freie Platz nicht überschrieben –
// das darf nicht als Erfolg gelten (früher stand im Zertifikat „ERFOLGREICH“).
func TestWipeFreeSpaceErrors(t *testing.T) {
	const room = 9<<20 + 5000
	full := fullError()
	for _, c := range []struct {
		name          string
		end, sync     error
		want          error
		passes, bytes int64
	}{
		{"voll", full, nil, nil, 1, room},
		{"Schreibfehler", errIO, nil, errIO, 1, room},
		{"Fehler beim Sichern", full, errIO, errIO, 1, room},
		{"voll beim Sichern", full, full, nil, 1, room},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeFill(t, room, c.end, c.sync, nil)
			dir := t.TempDir()
			n, _, err := WipeFreeSpace(dir, true, int(c.passes), nil)
			if !errors.Is(err, c.want) || c.want == nil && err != nil {
				t.Errorf("Fehler %v, erwartet %v", err, c.want)
			}
			if n != c.bytes {
				t.Errorf("%d Byte gemeldet, erwartet %d", n, c.bytes)
			}
			mustBeEmpty(t, dir)
		})
	}
}

func TestWipeFreeSpaceStop(t *testing.T) {
	var stop int32
	writes := 0
	fakeFill(t, 1<<40, fullError(), nil, func() {
		if writes++; writes == 3 {
			atomic.StoreInt32(&stop, 1)
		}
		if writes > 100 {
			panic("Anhalten wird nicht beachtet")
		}
	})
	dir := t.TempDir()
	n, _, err := WipeFreeSpace(dir, false, 2, &stop)
	if !errors.Is(err, ErrFreeSpaceStopped) || n != 3*4<<20 {
		t.Errorf("%d Byte, Fehler %v", n, err)
	}
	mustBeEmpty(t, dir)
}
