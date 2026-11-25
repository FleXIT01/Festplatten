package rescue

import (
	"bytes"
	"crypto/rand"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// flakyDisk hängt (blockiert) oder meldet „no such device“, sobald trip erreicht ist –
// bis zur Wiederbelebung (neues Handle).
type flakyDisk struct {
	*testutil.MemDisk
	reads *int64
	trip  int64
	mode  string // "hang" oder "gone"
	block chan struct{}
}

func (f *flakyDisk) ReadAt(p []byte, off int64) (int, error) {
	if atomic.AddInt64(f.reads, 1) == f.trip {
		if f.mode == "hang" {
			<-f.block // hängt, bis das „Gerät“ ausgeschaltet wird
			return 0, errors.New("E/A-Fehler nach Stromabschaltung")
		}
	}
	if f.mode == "gone" && atomic.LoadInt64(f.reads) >= f.trip {
		return 0, errors.New("read /dev/sdz: no such device")
	}
	return f.MemDisk.ReadAt(p, off)
}

func (f *flakyDisk) IsFile() bool { return false }
func (f *flakyDisk) Direct() bool { return false }
func (f *flakyDisk) Fd() uintptr  { return 0 }
func (f *flakyDisk) Path() string { return "/dev/sdz" }
func (f *flakyDisk) Close() error { return nil }
func (f *flakyDisk) Sync() error  { return nil }

func TestReviveHangingAndVanishingDrive(t *testing.T) {
	for _, mode := range []string{"hang", "gone"} {
		t.Run(mode, func(t *testing.T) {
			mem := testutil.NewMemDisk(8 << 20)
			rand.Read(mem.Data)
			var reads int64
			block := make(chan struct{})
			src := &flakyDisk{MemDisk: mem, reads: &reads, trip: 20, mode: mode, block: block}
			dst := testutil.NewMemDisk(8 << 20)
			cycles := 0
			st, err := Run(src, dst, Options{MapFile: filepath.Join(t.TempDir(), "r.map"), HangTimeout: 200 * time.Millisecond,
				Recover: func() (disk.Device, error) {
					cycles++
					if mode == "hang" {
						close(block) // Strom aus: hängender Aufruf kehrt mit Fehler zurück
					}
					var r int64
					return &flakyDisk{MemDisk: mem, reads: &r, trip: -1, mode: "ok"}, nil // wieder da
				}})
			if err != nil {
				t.Fatal(err)
			}
			if cycles != 1 || !st.Completed || st.Bad != 0 || !bytes.Equal(dst.Data, mem.Data) {
				t.Fatalf("Zyklen %d, vollständig %v, defekt %d, gleich %v", cycles, st.Completed, st.Bad, bytes.Equal(dst.Data, mem.Data))
			}
		})
	}
}

func TestDeviceLostSavesMapAndResumes(t *testing.T) {
	mem := testutil.NewMemDisk(4 << 20)
	rand.Read(mem.Data)
	var reads int64
	src := &flakyDisk{MemDisk: mem, reads: &reads, trip: 10, mode: "gone"}
	dst := testutil.NewMemDisk(4 << 20)
	mf := filepath.Join(t.TempDir(), "r.map")
	_, err := Run(src, dst, Options{MapFile: mf, MaxCycles: 2, Recover: func() (disk.Device, error) {
		return nil, errors.New("Laufwerk nicht wieder aufgetaucht")
	}})
	if !errors.Is(err, ErrDeviceLost) {
		t.Fatalf("erwartet ErrDeviceLost, bekam %v", err)
	}
	// später fortsetzen, Laufwerk wieder in Ordnung
	var r int64
	st, err := Run(&flakyDisk{MemDisk: mem, reads: &r, trip: -1, mode: "ok"}, dst, Options{MapFile: mf})
	if err != nil || !st.Completed || !bytes.Equal(dst.Data, mem.Data) {
		t.Fatalf("Fortsetzen: %v %+v", err, st)
	}
}
