package rescue

import (
	"bytes"
	"math/rand"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// stopSrc bricht die Rettung nach einer zufälligen Menge gelesener Bytes ab.
type stopSrc struct {
	left int64 // zuerst: 64-Bit-Atomics brauchen auf 32-Bit-Systemen 8-Byte-Ausrichtung
	*testutil.MemDisk
	stop *int32
}

func (s *stopSrc) ReadAt(p []byte, off int64) (int, error) {
	if atomic.AddInt64(&s.left, -int64(len(p))) <= 0 {
		atomic.StoreInt32(s.stop, 1)
	}
	return s.MemDisk.ReadAt(p, off)
}

// Abbruch-Test: Rettung einer Platte mit defekten Sektoren wird an zufälligen Stellen unterbrochen und mit
// der Mapdatei fortgesetzt. Am Ende muss das Abbild in allen lesbaren Sektoren der Quelle entsprechen und
// die Mapdatei genau die defekten Sektoren als defekt führen.
func TestRescueResumeChaos(t *testing.T) {
	for seed := int64(1); seed <= 10; seed++ {
		rng := rand.New(rand.NewSource(seed))
		size := int64(512<<10 + rng.Intn(128)*512)
		src := testutil.NewMemDisk(size)
		rng.Read(src.Data)
		for i := 0; i < 1+rng.Intn(12); i++ {
			src.BadRead[rng.Int63n(size/512)] = true
		}
		dst := testutil.NewMemDisk(size)
		mapFile := filepath.Join(t.TempDir(), "rettung.map")
		interrupts := 0
		var st *Stats
		var err error
		for round := 0; round < 300; round++ {
			var stop int32
			s := &stopSrc{MemDisk: src, left: int64(1 + rng.Intn(int(size)/10)), stop: &stop}
			st, err = Run(s, dst, Options{MapFile: mapFile, Stop: &stop, BlockSize: 16 << 10, Retries: 1})
			if err == nil && stop == 0 {
				break
			}
			interrupts++
		}
		if err != nil {
			t.Fatalf("Seed %d: %v", seed, err)
		}
		_ = st
		m, lerr := LoadMap(mapFile, size)
		if lerr != nil {
			t.Fatalf("Seed %d: Mapdatei: %v", seed, lerr)
		}
		for sec := int64(0); sec < size/512; sec++ {
			o := sec * 512
			if src.BadRead[sec] {
				continue
			}
			if !bytes.Equal(dst.Data[o:o+512], src.Data[o:o+512]) {
				t.Fatalf("Seed %d: lesbarer Sektor %d nach %d Unterbrechungen falsch im Abbild", seed, sec, interrupts)
			}
		}
		tot := m.Totals()
		if want := int64(len(src.BadRead)) * 512; tot[BadSector] != want {
			t.Fatalf("Seed %d: Mapdatei führt %d Byte als defekt, erwartet %d", seed, tot[BadSector], want)
		}
		if tot[Finished]+tot[BadSector] != size {
			t.Fatalf("Seed %d: Mapdatei unvollständig (%v)", seed, tot)
		}
		t.Logf("Seed %d: %d Unterbrechungen, %d defekte Sektoren, Abbild korrekt", seed, interrupts, len(src.BadRead))
	}
}
