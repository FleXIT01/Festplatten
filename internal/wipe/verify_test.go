package wipe

import (
	"errors"
	"math/rand"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
)

// countDisk zählt, was gelesen und geschrieben wird, und hält nach einer Menge gelesener Bytes an.
type countDisk struct {
	*testutil.MemDisk
	mu            sync.Mutex
	wrote, read   int64
	stopAfterRead int64
	stop          *int32
}

func (d *countDisk) WriteAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wrote += int64(len(p))
	return d.MemDisk.WriteAt(p, off)
}

func (d *countDisk) ReadAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.read += int64(len(p)); d.stop != nil && d.read >= d.stopAfterRead {
		atomic.StoreInt32(d.stop, 1)
	}
	return d.MemDisk.ReadAt(p, off)
}

// Ein Abbruch während der Prüfung darf weder das Schreiben noch das schon Geprüfte wiederholen.
func TestResumeDuringVerify(t *testing.T) {
	const size = 8 << 20
	for _, id := range []string{"random", "fpt-secure"} {
		state := filepath.Join(t.TempDir(), "s")
		mem := testutil.NewMemDisk(size)
		var stop int32
		first := &countDisk{MemDisk: mem, stopAfterRead: 6 << 20, stop: &stop}
		o := Options{Method: Methods[id], ChunkSize: 64 << 10, StateFile: state, Stop: &stop}
		if r := Run(first, o); r.Error != ErrAborted.Error() {
			t.Fatalf("%s: Abbruch erwartet: %q", id, r.Error)
		}
		again := &countDisk{MemDisk: mem}
		o.Stop = nil
		r := Run(again, o)
		pr := r.Passes[len(r.Passes)-1]
		if !r.Success || !r.Resumed || !pr.Verified || pr.VerifiedBytes != size {
			t.Fatalf("%s: Erfolg %v, geprüft %d von %d, %q", id, r.Success, pr.VerifiedBytes, size, r.Error)
		}
		if again.wrote != 0 || again.read > 5<<20 {
			t.Errorf("%s: nach dem Fortsetzen %d Byte noch einmal geschrieben, %d gelesen", id, again.wrote, again.read)
		}
	}
}

// Was vor der Unterbrechung falsch zurückkam, zählt auch danach; eine andere Prüfart beginnt neu.
func TestResumeVerifyKeepsFailures(t *testing.T) {
	const size = 8 << 20
	for _, second := range []VerifyMode{VerifyLast, VerifySample, VerifyNone} {
		state := filepath.Join(t.TempDir(), "s")
		mem := testutil.NewMemDisk(size)
		var stop int32
		d := &flipDisk{countDisk: countDisk{MemDisk: mem, stopAfterRead: 6 << 20, stop: &stop}, at: 1 << 20}
		o := Options{Method: Methods["zero"], ChunkSize: 64 << 10, StateFile: state, Stop: &stop}
		Run(d, o)
		o.Stop, o.Verify, o.SamplePct = nil, second, 10
		r := Run(mem, o) // das Laufwerk liest jetzt richtig
		pr := r.Passes[0]
		if !r.Resumed || r.Success != (second != VerifyLast) || pr.Verified != (second != VerifyNone) {
			t.Errorf("%s: fortgesetzt %v, Erfolg %v, geprüft %v, Abweichungen %d", second, r.Resumed, r.Success, pr.Verified, pr.VerifyFailures)
		}
		if second != VerifyLast && (pr.VerifyFailures != 0 || pr.VerifiedBytes >= size) {
			t.Errorf("%s: Reste der alten Prüfung: %d Abweichungen, %d Byte", second, pr.VerifyFailures, pr.VerifiedBytes)
		}
	}
}

type flipDisk struct {
	countDisk
	at int64
}

func (d *flipDisk) ReadAt(p []byte, off int64) (int, error) {
	n, err := d.countDisk.ReadAt(p, off)
	if off <= d.at && d.at < off+int64(n) {
		p[d.at-off] ^= 1
	}
	return n, err
}

// advDisk ist eine Festplatte mit 512-Byte-Sektoren nach außen und 4096 innen. Schwebende Sektoren lassen sich nicht
// lesen und deshalb nur ganz überschreiben; dead geht gar nicht mehr.
type advDisk struct {
	*testutil.MemDisk
	mu       sync.Mutex
	pending  map[int64]bool
	dead     map[int64]bool
	failures int
}

func (d *advDisk) PhysicalSectorSize() int { return 4096 }

func (d *advDisk) WriteAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	end := off + int64(len(p))
	healed := []int64{}
	for s := off / 4096; s*4096 < end; s++ {
		whole := s*4096 >= off && (s+1)*4096 <= end
		// Große Schreibzugriffe brechen am schwebenden Sektor ab, erst der einzelne wird ersetzt.
		if d.dead[s] || d.pending[s] && (!whole || len(p) > 4096) {
			d.failures++
			return 0, errors.New("E/A-Fehler")
		}
		healed = append(healed, s)
	}
	for _, s := range healed {
		delete(d.pending, s)
	}
	return d.MemDisk.WriteAt(p, off)
}

func (d *advDisk) ReadAt(p []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for s := off / 4096; s*4096 < off+int64(len(p)); s++ {
		if d.dead[s] || d.pending[s] {
			d.failures++
			return 0, errors.New("E/A-Fehler")
		}
	}
	return d.MemDisk.ReadAt(p, off)
}

// Schwebende Sektoren alter Festplatten werden beim Löschen ersetzt statt als „nicht überschreibbar“ gemeldet.
func TestWipePhysicalSectors(t *testing.T) {
	mem := testutil.NewMemDisk(4 << 20)
	d := &advDisk{MemDisk: mem, pending: map[int64]bool{5: true, 6: true, 300: true}, dead: map[int64]bool{}}
	r := Run(d, Options{Method: Methods["fpt-secure"], ChunkSize: 64 << 10})
	if !r.Success || len(r.BadSectors) != 0 {
		t.Fatalf("Erfolg %v, defekt %v, %q", r.Success, r.BadSectors, r.Error)
	}
	// Ein wirklich kaputter Sektor bleibt gemeldet – mit allen acht logischen Sektoren und wenigen Versuchen.
	d = &advDisk{MemDisk: mem, pending: map[int64]bool{}, dead: map[int64]bool{}}
	for s := int64(100); s < 116; s++ {
		d.dead[s] = true
	}
	r = Run(d, Options{Method: Methods["zero"], ChunkSize: 64 << 10, Verify: VerifyNone})
	if r.Success || len(r.BadSectors) != 16*8 || r.BadSectors[0] != 100*4096 {
		t.Fatalf("Erfolg %v, defekt %d", r.Success, len(r.BadSectors))
	}
	if d.failures > 80 { // 512 Byte weise wären es über 128
		t.Errorf("Fehlversuche: %d", d.failures)
	}
}

// Die Angabe 4096 kann falsch sein: Dann bleibt trotzdem nur der defekte logische Sektor übrig.
func TestFailingWrongPhysicalSize(t *testing.T) {
	d := &advDisk{MemDisk: testutil.NewMemDisk(1 << 20)}
	rnd := rand.New(rand.NewSource(7))
	want := map[int64]bool{}
	for i := 0; i < 9; i++ {
		want[rnd.Int63n(256)*512] = true
	}
	got, _, err := failing(d, 0, 128<<10, 1000, func(at, n int64) error {
		for s := at; s < at+n; s += 512 {
			if want[s] {
				return errors.New("E/A-Fehler")
			}
		}
		return nil
	})
	if err != nil || len(got) != len(want) {
		t.Fatalf("%v statt %v (%v)", got, want, err)
	}
	for _, s := range got {
		if !want[s] {
			t.Errorf("Sektor %d fälschlich defekt", s)
		}
	}
}

// slowDisk antwortet mit fester Geschwindigkeit wie ein Laufwerk hinter einem Kabel.
type slowDisk struct {
	*testutil.MemDisk
	perMiB time.Duration
}

func (d slowDisk) ReadAt(p []byte, off int64) (int, error) {
	time.Sleep(d.perMiB * time.Duration(len(p)) >> 20)
	return d.MemDisk.ReadAt(p, off)
}

func BenchmarkWipe(b *testing.B) {
	for _, id := range []string{"zero", "random"} {
		for _, v := range []VerifyMode{VerifyNone, VerifyLast} {
			b.Run(id+"/"+string(v), func(b *testing.B) {
				d := testutil.NewMemDisk(256 << 20)
				b.SetBytes(d.Size())
				for i := 0; i < b.N; i++ {
					if r := Run(d, Options{Method: Methods[id], Verify: v}); !r.Success {
						b.Fatal(r.Error)
					}
				}
			})
		}
	}
	b.Run("SATA-SSD/last", func(b *testing.B) {
		d := slowDisk{testutil.NewMemDisk(256 << 20), 1800 * time.Microsecond}
		b.SetBytes(d.Size())
		for i := 0; i < b.N; i++ {
			Run(d, Options{Method: Methods["random"], Verify: VerifyLast})
		}
	})
}
