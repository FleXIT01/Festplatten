package wipe

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// badWrite nimmt an einer Stelle keine Daten an und hält nach einer Menge geschriebener Bytes an.
type badWrite struct {
	*testutil.MemDisk
	bad  int64
	left int64
	stop *int32
}

func (d *badWrite) WriteAt(p []byte, off int64) (int, error) {
	if off <= d.bad && d.bad < off+int64(len(p)) {
		return 0, errors.New("E/A-Fehler")
	}
	if d.left -= int64(len(p)); d.left <= 0 {
		atomic.StoreInt32(d.stop, 1)
	}
	return d.MemDisk.WriteAt(p, off)
}

// interrupted löscht ein Laufwerk mit defektem Sektor 8 und hält danach an. Der Stand liegt in state.
func interrupted(t *testing.T, state string, verify VerifyMode) *testutil.MemDisk {
	t.Helper()
	mem := testutil.NewMemDisk(1 << 20)
	var stop int32
	r := Run(&badWrite{MemDisk: mem, bad: 4096, left: 128 << 10, stop: &stop},
		Options{Method: Methods["zero"], Verify: verify, ChunkSize: 64 << 10, StateFile: state, Stop: &stop})
	if r.Error != ErrAborted.Error() || len(r.BadSectors) != 1 {
		t.Fatalf("Abbruch mit einem defekten Sektor erwartet: %q, %v", r.Error, r.BadSectors)
	}
	return mem
}

// Ein Sektor, der sich vor der Unterbrechung nicht überschreiben ließ, zählt auch nach dem Fortsetzen.
func TestResumeKeepsBadSectors(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s")
	mem := interrupted(t, state, VerifyNone)
	r := Run(mem, Options{Method: Methods["zero"], Verify: VerifyNone, ChunkSize: 64 << 10, StateFile: state})
	if !r.Resumed || r.Success || len(r.BadSectors) != 1 || r.BadSectors[0] != 4096 {
		t.Fatalf("fortgesetzt %v, Erfolg %v, defekt %v", r.Resumed, r.Success, r.BadSectors)
	}
	if r.Error != "1 Sektoren konnten nicht überschrieben werden" {
		t.Errorf("Meldung: %q", r.Error)
	}
}

// Nach dem Fortsetzen darf im Ergebnis (und damit im Zertifikat) nicht mehr „abgebrochen“ stehen.
func TestResumeClearsAbort(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s")
	d := testutil.NewMemDisk(1 << 20)
	var stop int32 = 1
	Run(d, Options{Method: Methods["dod-3"], ChunkSize: 64 << 10, StateFile: state, Stop: &stop})
	r := Run(d, Options{Method: Methods["dod-3"], ChunkSize: 64 << 10, StateFile: state})
	if !r.Resumed || !r.Success || r.Error != "" {
		t.Fatalf("fortgesetzt %v, Erfolg %v, Fehler %q", r.Resumed, r.Success, r.Error)
	}
}

// Das Ergebnis nennt die Prüfung, die wirklich stattgefunden hat.
func TestResumeReportsVerifyMode(t *testing.T) {
	for _, c := range []struct{ first, second, want VerifyMode }{
		{VerifyAll, VerifyNone, VerifyNone},
		{VerifyNone, VerifyLast, VerifyLast},
		{VerifyLast, VerifyLast, VerifyLast},
		{VerifyAll, VerifyAll, VerifyAll},
		{VerifyLast, VerifyAll, VerifyLast}, // die ersten Durchgänge sind ungeprüft geblieben
	} {
		state := filepath.Join(t.TempDir(), "s")
		mem := testutil.NewMemDisk(1 << 20)
		var stop int32
		// hält im zweiten von drei Durchgängen an
		d := &badWrite{MemDisk: mem, bad: -1, left: 1<<20 + 256<<10, stop: &stop}
		Run(d, Options{Method: Methods["dod-3"], Verify: c.first, ChunkSize: 64 << 10, StateFile: state, Stop: &stop})
		r := Run(mem, Options{Method: Methods["dod-3"], Verify: c.second, ChunkSize: 64 << 10, StateFile: state})
		if !r.Resumed || !r.Success || r.VerifyMode != string(c.want) {
			t.Errorf("%s, dann %s: Prüfung %q statt %q (fortgesetzt %v, %q)", c.first, c.second, r.VerifyMode, c.want, r.Resumed, r.Error)
		}
	}
}

// Eine fortgesetzte Teillöschung schreibt nie außerhalb ihres Bereichs, auch wenn die erste gleich am Anfang scheiterte.
func TestResumeStaysInRange(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s")
	mem := testutil.NewMemDisk(1 << 20)
	for i := range mem.Data {
		mem.Data[i] = 0x55
	}
	const start = 512 << 10
	var stop int32
	o := Options{Method: Methods["zero"], ChunkSize: 64 << 10, StateFile: state, Start: start, MaxBadSectors: 1}
	r := Run(&allBad{mem}, o)
	if r.Success || r.Error == "" {
		t.Fatalf("Abbruch wegen defekter Sektoren erwartet: %+v", r)
	}
	o.Stop = &stop
	Run(mem, o)
	for i, b := range mem.Data {
		if want := byte(0x55); i < start && b != want {
			t.Fatalf("Byte %d vor dem Bereich überschrieben", i)
		} else if i >= start && b != 0 {
			t.Fatalf("Byte %d im Bereich nicht überschrieben", i)
		}
	}
}

// allBad nimmt nirgends Daten an.
type allBad struct{ *testutil.MemDisk }

func (allBad) WriteAt([]byte, int64) (int, error) { return 0, errors.New("E/A-Fehler") }
