package imaging

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memDev: Laufwerk im Speicher mit einstellbaren Fehlern, Verzögerung und Schreibprotokoll.
type memDev struct {
	mu       sync.Mutex
	b        []byte
	file     bool
	delay    time.Duration
	readFail func(off int64) error // nil = ok
	wrFail   func(off int64) error
	writes   []int64
	reads    atomic.Int64
	inFlight atomic.Int32
	maxPar   atomic.Int32
}

func (m *memDev) io() func() {
	n := m.inFlight.Add(1)
	for {
		mx := m.maxPar.Load()
		if n <= mx || m.maxPar.CompareAndSwap(mx, n) {
			break
		}
	}
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	return func() { m.inFlight.Add(-1) }
}

func (m *memDev) ReadAt(p []byte, off int64) (int, error) {
	defer m.io()()
	m.reads.Add(1)
	if m.readFail != nil {
		if err := m.readFail(off); err != nil {
			return 0, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return copy(p, m.b[off:]), nil
}

func (m *memDev) WriteAt(p []byte, off int64) (int, error) {
	defer m.io()()
	if m.wrFail != nil {
		if err := m.wrFail(off); err != nil {
			return 0, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writes = append(m.writes, off)
	return copy(m.b[off:], p), nil
}

func (m *memDev) Size() int64             { return int64(len(m.b)) }
func (m *memDev) SectorSize() int         { return 512 }
func (m *memDev) PhysicalSectorSize() int { return 512 }
func (m *memDev) Sync() error             { return nil }
func (m *memDev) Close() error            { return nil }
func (m *memDev) Path() string            { return "mem" }
func (m *memDev) IsFile() bool            { return m.file }
func (m *memDev) Direct() bool            { return false }
func (m *memDev) Fd() uintptr             { return 0 }

func randDev(t *testing.T, n int) *memDev {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return &memDev{b: b}
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func init() { retryDelay = time.Millisecond }

func TestCloneParallelKorrekt(t *testing.T) {
	for _, w := range []int{1, 2, 4, 8} {
		for _, bs := range []int{4096, 64 << 10} {
			src := randDev(t, 3<<20+12345) // nicht durch die Blockgröße teilbar
			dst := &memDev{b: make([]byte, len(src.b)+8192)}
			r, err := Clone(src, dst, Options{Workers: w, BlockSize: bs, Verify: true, TableLast: true})
			if err != nil {
				t.Fatalf("w=%d bs=%d: %v", w, bs, err)
			}
			if !r.Verified || r.SHA256 != sum(src.b) || !bytes.Equal(dst.b[:len(src.b)], src.b) {
				t.Fatalf("w=%d bs=%d: Kopie falsch (verified=%v)", w, bs, r.Verified)
			}
		}
	}
}

func TestCloneParallelSchneller(t *testing.T) {
	// Laufwerk mit 3 ms Latenz je Auftrag: mehrere gleichzeitige Aufträge müssen deutlich schneller sein
	run := func(w int) (time.Duration, int32) {
		src := randDev(t, 64*64<<10)
		src.delay = 3 * time.Millisecond
		dst := &memDev{b: make([]byte, len(src.b)), delay: 3 * time.Millisecond}
		t0 := time.Now()
		if _, err := Clone(src, dst, Options{Workers: w, BlockSize: 64 << 10}); err != nil {
			t.Fatal(err)
		}
		return time.Since(t0), src.maxPar.Load()
	}
	// Auf einem ausgelasteten Rechner kann ein einzelner Lauf ausgebremst werden. Ohne Parallelität gelingt keiner.
	for try := 1; ; try++ {
		d1, _ := run(1)
		d4, par := run(4)
		t.Logf("1 Auftrag: %v, 4 Aufträge: %v (gleichzeitig gelesen: %d)", d1, d4, par)
		if par >= 3 && d4*2 <= d1 {
			return
		}
		if try == 5 {
			t.Fatalf("keine Parallelität: 1=%v 4=%v par=%d", d1, d4, par)
		}
	}
}

func TestCloneTabelleZuletzt(t *testing.T) {
	src := randDev(t, 4<<20)
	dst := randDev(t, 4<<20)
	if _, err := Clone(src, dst, Options{BlockSize: 256 << 10, TableLast: true, Workers: 4}); err != nil {
		t.Fatal(err)
	}
	w := dst.writes
	if w[0] != 0 || w[len(w)-1] != 0 {
		t.Fatalf("Anfang nicht zuerst gelöscht bzw. Tabelle nicht zuletzt geschrieben: %v", w)
	}
	for _, o := range w[1 : len(w)-1] {
		if o == 0 {
			t.Fatalf("Block 0 zwischendurch geschrieben: %v", w)
		}
	}
	if !bytes.Equal(src.b, dst.b) {
		t.Fatal("Inhalt falsch")
	}
}

func TestCloneLesefehlerWiederholt(t *testing.T) {
	src := randDev(t, 1<<20)
	var n atomic.Int32
	src.readFail = func(off int64) error {
		if off == 512<<10 && n.Add(1) <= 2 { // zwei Aussetzer, dann geht es
			return errors.New("input/output error")
		}
		return nil
	}
	dst := &memDev{b: make([]byte, len(src.b))}
	r, err := Clone(src, dst, Options{BlockSize: 64 << 10, Verify: true})
	if err != nil || r.ReadErrors != 0 || !bytes.Equal(src.b, dst.b) {
		t.Fatalf("err=%v errs=%v", err, r)
	}
	// dauerhaft defekt ohne --skip-errors: verständlicher Fehler
	src.readFail = func(off int64) error {
		if off == 512<<10 {
			return errors.New("input/output error")
		}
		return nil
	}
	if _, err := Clone(src, &memDev{b: make([]byte, len(src.b))}, Options{BlockSize: 64 << 10}); err == nil || !bytes.Contains([]byte(err.Error()), []byte("Lesefehler bei 524288")) {
		t.Fatalf("erwartet Lesefehler: %v", err)
	}
}

func TestCloneSchreibaussetzerWiederholt(t *testing.T) {
	src := randDev(t, 1<<20)
	var n atomic.Int32
	dst := &memDev{b: make([]byte, len(src.b))}
	dst.wrFail = func(off int64) error {
		if off == 256<<10 && n.Add(1) <= 2 {
			return errors.New("input/output error")
		}
		return nil
	}
	if _, err := Clone(src, dst, Options{BlockSize: 64 << 10, Verify: true}); err != nil || !bytes.Equal(src.b, dst.b) {
		t.Fatal(err)
	}
}

func TestCloneFortsetzen(t *testing.T) {
	old := CheckpointEvery
	CheckpointEvery = 256 << 10
	defer func() { CheckpointEvery = old }()
	dir := t.TempDir()
	state := filepath.Join(dir, "klon.state")
	key := []byte("schluessel")
	src := randDev(t, 4<<20)
	dst := randDev(t, 4<<20)
	gone := errors.New("no such device")
	dst.wrFail = func(off int64) error {
		if off >= 3<<20 {
			return gone // Ziel abgesteckt
		}
		return nil
	}
	o := Options{BlockSize: 64 << 10, Workers: 4, TableLast: true, StateFile: state, StateKey: key, SrcID: "A", DstID: "B"}
	if _, err := Clone(src, dst, o); err == nil {
		t.Fatal("Abbruch erwartet")
	}
	st := loadCloneState(state, key)
	if st == nil || st.Offset < 2<<20 || st.Offset > 3<<20 {
		t.Fatalf("Fortsetzungsstand fehlt oder falsch: %+v", st)
	}
	// andere Quelle/Ziel → nicht fortsetzen
	if s := loadCloneState(state, []byte("anders")); s != nil {
		t.Fatal("Stand mit falschem Schlüssel akzeptiert")
	}
	dst.wrFail = nil
	src.reads.Store(0)
	o.Verify = true
	r, err := Clone(src, dst, o)
	if err != nil {
		t.Fatal(err)
	}
	if r.SHA256 != sum(src.b) || !r.Verified || !bytes.Equal(src.b, dst.b) {
		t.Fatal("fortgesetzte Kopie falsch")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("Statusdatei nach Erfolg nicht entfernt")
	}
	// Fortsetzung hat den Anfang nicht erneut kopiert (nur Block 0 + Rest + Verifikation)
	maxReads := int64(1 + (4<<20-st.Offset)/(64<<10) + (4<<20)/(64<<10))
	if got := src.reads.Load(); got > maxReads {
		t.Fatalf("zu viele Lesezugriffe: %d > %d", got, maxReads)
	}
}

func TestCloneFortsetzenQuelleVeraendert(t *testing.T) {
	old := CheckpointEvery
	CheckpointEvery = 256 << 10
	defer func() { CheckpointEvery = old }()
	state := filepath.Join(t.TempDir(), "k.state")
	src := randDev(t, 2<<20)
	dst := randDev(t, 2<<20)
	dst.wrFail = func(off int64) error {
		if off >= 1<<20 {
			return errors.New("no such device")
		}
		return nil
	}
	o := Options{BlockSize: 64 << 10, TableLast: true, StateFile: state, SrcID: "A", DstID: "B"}
	if _, err := Clone(src, dst, o); err == nil {
		t.Fatal("Abbruch erwartet")
	}
	dst.wrFail = nil
	src.b[100] ^= 0xff // Partitionstabelle der Quelle inzwischen geändert
	if _, err := Clone(src, dst, o); err == nil {
		t.Fatal("veränderte Quelle nicht bemerkt")
	}
}

func TestCloneAbbrechen(t *testing.T) {
	src := randDev(t, 8<<20)
	src.delay = time.Millisecond
	var stop int32
	go func() { time.Sleep(20 * time.Millisecond); atomic.StoreInt32(&stop, 1) }()
	_, err := Clone(src, &memDev{b: make([]byte, len(src.b))}, Options{BlockSize: 64 << 10, Stop: &stop})
	if !errors.Is(err, ErrStopped) {
		t.Fatalf("erwartet abgebrochen: %v", err)
	}
}

func TestCloneUnbenutzt(t *testing.T) {
	src := randDev(t, 1<<20)
	unused := [][2]int64{{256 << 10, 512 << 10}}
	for _, zf := range []bool{false, true} {
		dst := randDev(t, 1<<20)
		before := append([]byte(nil), dst.b...)
		r, err := Clone(src, dst, Options{BlockSize: 64 << 10, Unused: unused, ZeroFill: zf, Verify: zf})
		if err != nil || r.Skipped != 512<<10 {
			t.Fatalf("zf=%v: %v %+v", zf, err, r)
		}
		mid := dst.b[256<<10 : 768<<10]
		if zf && !isZero(mid) || !zf && !bytes.Equal(mid, before[256<<10:768<<10]) {
			t.Fatalf("zf=%v: freier Bereich falsch behandelt", zf)
		}
		if !bytes.Equal(dst.b[:256<<10], src.b[:256<<10]) || !bytes.Equal(dst.b[768<<10:], src.b[768<<10:]) {
			t.Fatal("belegte Bereiche falsch")
		}
	}
}
