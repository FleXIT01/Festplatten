package diag

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// fakeStick gibt 64 MiB an und hat nur real Byte. kind sagt, wie er sich dahinter benimmt.
type fakeStick struct {
	*testutil.MemDisk
	real int64
	kind string
	dead bool
}

var errIO = errors.New("input/output error")

func (f *fakeStick) ReadAt(p []byte, off int64) (int, error) {
	if f.dead {
		return 0, errIO
	}
	if off+int64(len(p)) > f.real && (f.kind == "lesefehler" || f.kind == "beides" || f.kind == "stirbt-lesen") {
		f.dead = f.kind == "stirbt-lesen"
		return 0, errIO
	}
	n, err := f.MemDisk.ReadAt(p, off)
	for i := 0; i < n; i++ { // ohne Speicher dahinter kommen Nullen
		if off+int64(i) >= f.real {
			p[i] = 0
		}
	}
	return n, err
}

func (f *fakeStick) WriteAt(p []byte, off int64) (int, error) {
	if f.dead {
		return 0, errIO
	}
	if off+int64(len(p)) > f.real && (f.kind == "schreibfehler" || f.kind == "beides" || f.kind == "stirbt-schreiben") {
		f.dead = f.kind == "stirbt-schreiben"
		return 0, errIO
	}
	return f.MemDisk.WriteAt(p, off)
}

// Jede Art von Fälschung ergibt ein Urteil statt eines Abbruchs, und was vorher auf dem echten Teil lag, liegt danach
// noch dort.
func TestProbeRawFakeSticks(t *testing.T) {
	ui.Quiet = true
	defer func(d time.Duration) { reviveWait = d }(reviveWait)
	reviveWait = time.Millisecond
	const real = 8 << 20
	for _, kind := range []string{"lesefehler", "schreibfehler", "beides", "nullen", "stirbt-lesen", "stirbt-schreiben"} {
		d := filled(64 << 20)
		before := append([]byte(nil), d.Data...)
		r, err := ProbeRaw(&fakeStick{MemDisk: d, real: real, kind: kind})
		if err != nil {
			t.Errorf("%s: Abbruch statt Urteil: %v", kind, err)
			continue
		}
		if !r.Fake || r.Lost != 0 || !bytes.Equal(before[:real], d.Data[:real]) {
			t.Errorf("%s: %+v, echter Teil unverändert: %v", kind, r, bytes.Equal(before[:real], d.Data[:real]))
		}
		silent := strings.HasPrefix(kind, "stirbt")
		if r.Silent != silent {
			t.Errorf("%s: verstummt = %v", kind, r.Silent)
		}
		if !silent && (r.Real > real || r.Real < real/2) {
			t.Errorf("%s: echte Größe %d", kind, r.Real)
		}
	}
}

// Eine einzelne kaputte Stelle auf einem sonst echten Laufwerk ist ein Defekt, keine Fälschung – und sie wird nicht
// beschrieben.
func TestProbeRawBadSector(t *testing.T) {
	ui.Quiet = true
	d := filled(64 << 20)
	offs := probePoints(64 << 20)
	bad := offs[len(offs)/2]
	d.BadRead[bad/512] = true
	before := append([]byte(nil), d.Data...)
	r, err := ProbeRaw(d)
	if err != nil || r.Fake || !r.Defect || r.FirstBad != bad || r.Lost != 0 || !bytes.Equal(before, d.Data) {
		t.Fatalf("%+v %v, Daten gleich: %v", r, err, bytes.Equal(before, d.Data))
	}
}

// Liest sich gar nichts, bleibt es eine Fehlermeldung.
func TestProbeRawUnreadable(t *testing.T) {
	ui.Quiet = true
	d := testutil.NewMemDisk(64 << 20)
	for s := int64(0); s < 64<<20/512; s++ {
		d.BadRead[s] = true
	}
	if r, err := ProbeRaw(d); err == nil || !strings.Contains(err.Error(), "Lesen bei 0") {
		t.Fatalf("%+v %v", r, err)
	}
}

// Lässt sich nicht sicherstellen, dass vom Laufwerk gelesen wurde, heißt es nicht „echt“.
func TestFillVerifyUnsure(t *testing.T) {
	ui.Quiet = true
	defer func(f func(string) bool) { dropBacking = f }(dropBacking)
	dropBacking = func(string) bool { return false }
	r, err := (&fillTest{dir: filepath.Join(t.TempDir(), "x"), max: 2 << 20}).run(false)
	if err != nil || !r.Unsure || r.Fake {
		t.Fatalf("%+v %v", r, err)
	}
}
