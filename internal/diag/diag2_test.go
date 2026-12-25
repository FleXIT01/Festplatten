package diag

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// failDisk: ab dem n-ten Schreiben (0 = nie) schlägt jedes fehl.
type failDisk struct {
	*testutil.MemDisk
	failFrom, writes int
}

func (d *failDisk) WriteAt(p []byte, off int64) (int, error) {
	if d.writes++; d.failFrom > 0 && d.writes >= d.failFrom {
		return 0, errors.New("schreibgeschützt")
	}
	return d.MemDisk.WriteAt(p, off)
}

func filled(size int64) *testutil.MemDisk {
	d := testutil.NewMemDisk(size)
	rand.New(rand.NewSource(3)).Read(d.Data)
	return d
}

func TestProbeRawKeepsData(t *testing.T) {
	ui.Quiet = true
	d := filled(64 << 20)
	before := append([]byte(nil), d.Data...)
	r, err := ProbeRaw(d)
	if err != nil || r.Fake || r.Lost != 0 || !bytes.Equal(before, d.Data) {
		t.Fatalf("echt: %+v %v, Daten gleich: %v", r, err, bytes.Equal(before, d.Data))
	}
	d = filled(64 << 20)
	d.RealSize = 8 << 20
	before = append([]byte(nil), d.Data[:8<<20]...)
	r, err = ProbeRaw(d)
	if err != nil || !r.Fake || r.Lost != 0 || !strings.Contains(r.Detail, "Wrap-around") || !bytes.Equal(before, d.Data[:8<<20]) {
		t.Fatalf("Wrap-around: %+v %v", r, err)
	}
	// zweite Art der Fälschung: Schreiben hinter der echten Größe verschwindet spurlos
	d = filled(64 << 20)
	for s := int64(20 << 20 / 512); s < 64<<20/512; s++ {
		d.DropWrite[s] = true
	}
	r, err = ProbeRaw(d)
	if err != nil || !r.Fake || r.Lost != 0 || r.Real < 20<<20 || r.Real > 24<<20 {
		t.Fatalf("verschluckt: %+v %v", r, err)
	}
}

func TestProbeRawErrors(t *testing.T) {
	ui.Quiet = true
	if _, err := ProbeRaw(testutil.NewMemDisk(0)); err == nil {
		t.Error("leeres Laufwerk als echt gemeldet")
	}
	r, err := ProbeRaw(&failDisk{MemDisk: filled(64 << 20), failFrom: 1})
	if err == nil || !strings.Contains(err.Error(), "schreibgeschützt") || r.Fake {
		t.Errorf("Schreibschutz: %+v %v", r, err)
	}
	// Muster geschrieben, aber dann geht nichts mehr: Der Verlust muss gemeldet werden
	n := len(probePoints(64 << 20))
	r, err = ProbeRaw(&failDisk{MemDisk: filled(64 << 20), failFrom: n + 1})
	if err != nil || r.Lost != n {
		t.Errorf("Zurückschreiben scheitert: %d von %d gemeldet, %v", r.Lost, n, err)
	}
	d := filled(64 << 20)
	d.SyncErr = errors.New("weg")
	if _, err = ProbeRaw(d); err == nil || !strings.Contains(err.Error(), "nicht wiederherstellen") {
		t.Errorf("Sync: %v", err)
	}
}

func fill(t *testing.T, max int64) *fillTest {
	t.Helper()
	ui.Quiet = true
	f := &fillTest{dir: filepath.Join(t.TempDir(), "x"), max: max, nonce: 42}
	os.MkdirAll(f.dir, 0o755)
	if err := f.write(); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFillVerify(t *testing.T) {
	dir := t.TempDir()
	r, err := (&fillTest{dir: filepath.Join(dir, "x"), max: 5 << 20}).run(false)
	if err != nil || r.Fake || r.Claimed != 5<<20 || r.Real != 5<<20 {
		t.Fatalf("%+v %v", r, err)
	}
	if e, _ := os.ReadDir(dir); len(e) != 0 {
		t.Error("Prüfdateien liegen noch da")
	}
	if _, err := FillVerify(filepath.Join(dir, "datei\x00"), false, nil); err == nil {
		t.Error("unbrauchbarer Ordner nicht gemeldet")
	}

	f := fill(t, 5<<20)
	if good, _, err := f.verify(); err != nil || good != 5<<20 || runtime.GOOS != "linux" && !f.raw { // Linux: tmpfs kann es je nach Kernel nicht
		t.Errorf("gut %d, am Arbeitsspeicher vorbei: %v, %v", good, f.raw, err)
	}
	h, _ := os.OpenFile(f.name(0), os.O_RDWR, 0)
	h.WriteAt([]byte{1, 2, 3}, 2<<20+77)
	h.Close()
	if good, bad, err := f.verify(); err != nil || good != 4<<20 || bad != 2<<20 {
		t.Errorf("verändert: gut %d, erster Fehler %d, %v", good, bad, err)
	}
	os.Truncate(f.name(0), 1<<20+5)
	if good, bad, _ := f.verify(); good != 1<<20 || bad != 1<<20 {
		t.Errorf("abgeschnitten: gut %d, erster Fehler %d", good, bad)
	}
	os.Remove(f.name(0))
	if good, bad, _ := f.verify(); good != 0 || bad != 0 {
		t.Errorf("Datei weg: gut %d, erster Fehler %d", good, bad)
	}
}

func TestFillVerifyStop(t *testing.T) {
	ui.Quiet = true
	dir, stop := t.TempDir(), int32(1)
	if _, err := FillVerify(dir, false, &stop); err == nil || err.Error() != "abgebrochen" {
		t.Errorf("%v", err)
	}
	if e, _ := os.ReadDir(dir); len(e) != 0 {
		t.Error("Prüfdateien liegen noch da")
	}
}

// onceDisk liefert beim ersten Zugriff auf einen Bereich einen Fehler, danach nicht mehr.
type onceDisk struct {
	*testutil.MemDisk
	off  int64
	done bool
}

func (d *onceDisk) ReadAt(p []byte, off int64) (int, error) {
	if !d.done && off <= d.off && d.off < off+int64(len(p)) {
		d.done = true
		return 0, testutil.ErrIO
	}
	return d.MemDisk.ReadAt(p, off)
}

func TestSurfaceModes(t *testing.T) {
	ui.Quiet = true
	run := func(d interface {
		ReadAt([]byte, int64) (int, error)
	}, mode string) *SurfaceResult {
		t.Helper()
		var r *SurfaceResult
		var err error
		switch x := d.(type) {
		case *testutil.MemDisk:
			r, err = Surface(x, SurfaceOptions{Mode: mode})
		case *onceDisk:
			r, err = Surface(x, SurfaceOptions{Mode: mode})
		}
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		return r
	}
	for _, mode := range []string{"read", "verify", "refresh"} {
		d := filled(8 << 20)
		before := append([]byte(nil), d.Data...)
		if r := run(d, mode); !strings.HasPrefix(r.Verdict, "GUT") || !bytes.Equal(before, d.Data) {
			t.Errorf("%s: %s, Daten gleich: %v", mode, r.Verdict, bytes.Equal(before, d.Data))
		}
	}
	d := filled(8 << 20)
	d.DropWrite[5000] = true
	if r := run(d, "write"); len(r.Mismatch) != 1 || !strings.Contains(r.Verdict, "falsche Daten") {
		t.Errorf("write: %+v", r)
	}
	if r := run(&onceDisk{MemDisk: filled(8 << 20), off: 3 << 20}, "read"); len(r.Flaky) != 1 || !strings.HasPrefix(r.Verdict, "VORSICHT") {
		t.Errorf("erst beim zweiten Versuch lesbar: %s", r.Verdict)
	}
	d = filled(8 << 20)
	d.SyncErr = errors.New("weg")
	if _, err := Surface(d, SurfaceOptions{Mode: "refresh"}); err == nil {
		t.Error("Sync-Fehler nicht gemeldet")
	}
	if _, err := Surface(testutil.NewMemDisk(0), SurfaceOptions{}); err == nil {
		t.Error("leeres Laufwerk als gut gemeldet")
	}
	stop := int32(1)
	if r, err := Surface(filled(8<<20), SurfaceOptions{Stop: &stop}); err != nil || !strings.HasPrefix(r.Verdict, "UNVOLLSTÄNDIG") {
		t.Errorf("angehalten: %+v %v", r, err)
	}
}

func TestBench(t *testing.T) {
	ui.Quiet = true
	o := BenchOptions{Duration: 20 * time.Millisecond, FileSize: 64 << 20}
	d := filled(64 << 20)
	before := append([]byte(nil), d.Data...)
	r, err := Bench(d, o)
	if err != nil || r.SeqReadMB <= 0 || r.Rnd4kRIOPS <= 0 || r.SeqWriteMB != 0 || !bytes.Equal(before, d.Data) {
		t.Errorf("lesen: %+v %v", r, err)
	}
	dir := t.TempDir()
	if r, err = BenchDir(dir, o); err != nil || r.SeqWriteMB <= 0 || r.Rnd4kWIOPS <= 0 || r.Target != dir {
		t.Errorf("Ordner: %+v %v", r, err)
	}
	if e, _ := os.ReadDir(dir); len(e) != 0 {
		t.Error("Testdatei liegt noch da")
	}
	if _, err := Bench(filled(1<<20), o); err == nil {
		t.Error("zu kleines Ziel angenommen")
	}
}
