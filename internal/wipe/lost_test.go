package wipe

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
)

// plug ist ein Laufwerk, das nach left geschriebenen Bytes abgezogen wird.
type plug struct {
	*testutil.MemDisk
	left int64
	out  bool
	late time.Time // erst ab hier meldet das Betriebssystem, dass es weg ist
}

var errPlug = errors.New("input/output error")

func (p *plug) WriteAt(b []byte, off int64) (int, error) {
	if p.left -= int64(len(b)); p.left < 0 && !p.out {
		p.out, p.late = true, time.Now().Add(150*time.Millisecond)
	}
	if p.out {
		return 0, errPlug
	}
	return p.MemDisk.WriteAt(b, off)
}
func (p *plug) ReadAt(b []byte, off int64) (int, error) {
	if p.out {
		return 0, errPlug
	}
	return p.MemDisk.ReadAt(b, off)
}
func (p *plug) Lost() bool { return p.out && time.Now().After(p.late) }

func unplugged(t *testing.T, mem *testutil.MemDisk, state string) *Result {
	t.Helper()
	r := Run(&plug{MemDisk: mem, left: 600 << 10}, Options{Method: Methods["random"], ChunkSize: 64 << 10, StateFile: state, DriveID: "SN1|Stick"})
	if r.Success || r.Error != ErrLost.Error() {
		t.Fatalf("abgesteckt: Erfolg=%v Fehler=%q", r.Success, r.Error)
	}
	if len(r.BadSectors) != 0 {
		t.Fatalf("Abstecken als %d defekte Sektoren gewertet", len(r.BadSectors))
	}
	return r
}

// setOffset stellt den gemerkten Stand so ein, als wäre bei off zuletzt gesichert worden.
func setOffset(t *testing.T, state string, off int64) {
	t.Helper()
	st := loadState(state, nil)
	if st == nil {
		t.Fatal("kein Stand gespeichert")
	}
	st.Offset = off
	if err := saveState(state, st, nil); err != nil {
		t.Fatal(err)
	}
}

// Abziehen mitten im Löschen ist kein Defekt; nach dem Anstecken geht es weiter und wird vollständig gelöscht.
func TestAbgestecktUndFortgesetzt(t *testing.T) {
	mem := testutil.NewMemDisk(1 << 20)
	state := filepath.Join(t.TempDir(), "s")
	unplugged(t, mem, state)
	setOffset(t, state, 512<<10)
	r := Run(mem, Options{Method: Methods["random"], ChunkSize: 64 << 10, StateFile: state, DriveID: "SN1|Stick"})
	if !r.Success || !r.Resumed {
		t.Fatalf("nicht fortgesetzt: %+v", r)
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("Stand nach dem Erfolg nicht weggeräumt")
	}
}

// Ein anderes Laufwerk mit gleichem Namen, gleicher Größe und gleicher (nutzloser) Seriennummer: Der gemerkte
// Stand darf nicht gelten – sonst bliebe sein vorderer Teil ungelöscht.
func TestFortsetzenErkenntAnderesLaufwerk(t *testing.T) {
	mem := testutil.NewMemDisk(1 << 20)
	state := filepath.Join(t.TempDir(), "s")
	unplugged(t, mem, state)
	setOffset(t, state, 512<<10)
	other := testutil.NewMemDisk(1 << 20)
	secret := []byte("Brief an die Bank ")
	copy(other.Data, bytes.Repeat(secret, len(other.Data)/len(secret)))
	r := Run(other, Options{Method: Methods["random"], Verify: VerifyNone, ChunkSize: 64 << 10, StateFile: state, DriveID: "SN1|Stick"})
	if !r.Success || r.Resumed {
		t.Fatalf("fremder Stand übernommen: %+v", r)
	}
	if bytes.Contains(other.Data, secret) {
		t.Fatal("auf dem zweiten Laufwerk sind noch alte Daten")
	}
}

// Wirklich defekte Sektoren zählen weiter als defekt.
func TestDefekteSektorenBleibenDefekt(t *testing.T) {
	d := &badEnd{MemDisk: testutil.NewMemDisk(1 << 20)}
	r := Run(d, Options{Method: Methods["zero"], ChunkSize: 64 << 10})
	if r.Success || len(r.BadSectors) != 2 || strings.Contains(r.Error, "erreichbar") {
		t.Fatalf("%q, %d defekte Sektoren", r.Error, len(r.BadSectors))
	}
}

// badEnd: die letzten zwei Sektoren des vierten Blocks lassen sich weder schreiben noch lesen.
type badEnd struct{ *testutil.MemDisk }

func (d *badEnd) hit(off int64, n int) bool { return off < 256<<10 && off+int64(n) > 255<<10 }
func (d *badEnd) WriteAt(b []byte, off int64) (int, error) {
	if d.hit(off, len(b)) {
		return 0, errPlug
	}
	return d.MemDisk.WriteAt(b, off)
}
func (d *badEnd) ReadAt(b []byte, off int64) (int, error) {
	if d.hit(off, len(b)) {
		return 0, errPlug
	}
	return d.MemDisk.ReadAt(b, off)
}
