package wipe

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// stopper bricht nach einer bestimmten Menge gelesener+geschriebener Bytes ab (wie Strg+C oder ein
// abgezogenes Kabel mitten im Durchgang oder in der Verifikation).
type stopper struct {
	left int64 // zuerst: 64-Bit-Atomics brauchen auf 32-Bit-Systemen 8-Byte-Ausrichtung
	*testutil.MemDisk
	stop *int32
}

func (s *stopper) tick(n int) {
	if atomic.AddInt64(&s.left, -int64(n)) <= 0 {
		atomic.StoreInt32(s.stop, 1)
	}
}
func (s *stopper) WriteAt(p []byte, off int64) (int, error) {
	s.tick(len(p))
	return s.MemDisk.WriteAt(p, off)
}
func (s *stopper) ReadAt(p []byte, off int64) (int, error) {
	s.tick(len(p))
	return s.MemDisk.ReadAt(p, off)
}

// Abbruch-Test der Fortsetzungs-Logik: Eine 7-Durchgänge-Löschung (BSI VSITR) wird an zufälligen Stellen
// immer wieder unterbrochen – auch in der Verifikation – und fortgesetzt. Manchmal wird der gespeicherte
// Stand zusätzlich zurückgedreht (Stromausfall: nur der letzte periodische Stand ist da). Am Ende muss
// jedes Byte das Muster des letzten Durchgangs tragen, die Verifikation bestanden und der Vorgang als
// fortgesetzt vermerkt sein.
func TestWipeResumeChaos(t *testing.T) {
	for _, mid := range []string{"bsi-vsitr", "dod-3", "dod-7"} {
		for seed := int64(1); seed <= 8; seed++ {
			resumeChaos(t, mid, seed)
		}
	}
}

func resumeChaos(t *testing.T, mid string, seed int64) {
	{
		rng := rand.New(rand.NewSource(seed))
		size := int64(256<<10 + rng.Intn(64)*4096)
		mem := testutil.NewMemDisk(size)
		for i := range mem.Data {
			mem.Data[i] = 0x55 // „alte Daten“
		}
		stateFile := filepath.Join(t.TempDir(), "wipe.state")
		m := Methods[mid]
		var res *Result
		interrupts := 0
		for round := 0; round < 200; round++ {
			var stop int32
			// pro Lauf höchstens einige Durchgänge schaffen, damit viele Abbrüche entstehen
			d := &stopper{MemDisk: mem, left: int64(rng.Intn(int(size) * 3)), stop: &stop}
			res = Run(d, Options{Method: m, Verify: VerifyAll, ChunkSize: 16 << 10, StateFile: stateFile, Stop: &stop})
			if res.Success {
				break
			}
			if res.Error != ErrAborted.Error() {
				t.Fatalf("Seed %d: unerwarteter Fehler %q", seed, res.Error)
			}
			interrupts++
			if rng.Intn(2) == 0 { // Stromausfall: Stand liegt weiter zurück als der tatsächliche Fortschritt
				var st map[string]interface{}
				b, err := os.ReadFile(stateFile)
				if err == nil && json.Unmarshal(b, &st) == nil {
					if off, ok := st["offset"].(float64); ok && off > 0 {
						st["offset"] = float64(int64(off*rng.Float64()) / 4096 * 4096)
						b, _ = json.Marshal(st)
						_ = os.WriteFile(stateFile, b, 0o600)
					}
				}
			}
		}
		if res == nil || !res.Success {
			t.Fatalf("%s Seed %d: nach vielen Fortsetzungen nicht fertig: %+v", mid, seed, res)
		}
		if interrupts > 0 && !res.Resumed {
			t.Errorf("Seed %d: Fortsetzung nicht vermerkt", seed)
		}
		if mid == "bsi-vsitr" && !bytes.Equal(mem.Data, bytes.Repeat([]byte{0xAA}, int(size))) {
			t.Fatalf("Seed %d: Inhalt nach %d Unterbrechungen falsch", seed, interrupts)
		}
		if len(res.Passes) != len(m.Passes) {
			t.Fatalf("Seed %d: %d Durchgänge im Ergebnis", seed, len(res.Passes))
		}
		for _, p := range res.Passes {
			if !p.Verified || p.VerifyFailures != 0 {
				t.Fatalf("Seed %d: Durchgang %d nicht sauber verifiziert", seed, p.Index)
			}
		}
		if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
			t.Fatalf("Seed %d: Fortsetzungsstand nach Erfolg nicht entfernt", seed)
		}
		if bytes.Contains(mem.Data, bytes.Repeat([]byte{0x55}, 512)) {
			t.Fatalf("%s Seed %d: alte Daten überlebt", mid, seed)
		}
		t.Logf("%s Seed %d: %d Unterbrechungen, Ergebnis korrekt", mid, seed, interrupts)
	}
}
