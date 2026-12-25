package fde

import (
	"bytes"
	"math/rand"
	"sync"
	"testing"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/testutil"
)

// Viele Zugriffe gleichzeitig, auch auf verschiedene Stücke desselben Sektors: Es darf nichts verloren gehen.
func TestVolumeParallel(t *testing.T) {
	const size = 2 << 20
	c, err := crypt.NewXTS(bytes.Repeat([]byte{7, 1, 9, 4}, 16))
	if err != nil {
		t.Fatal(err)
	}
	for _, ss := range []int{512, 4096} { // Sektorgröße des Laufwerks, das Volume rechnet in 512
		d := testutil.NewMemDisk(size + 1<<20)
		d.SS = ss
		v := &Volume{src: d, off: 1 << 20, size: size, sectorSize: 512, c: c, rw: true}
		want := make([]byte, size)
		r := rand.New(rand.NewSource(int64(ss)))
		r.Read(want)
		type piece struct{ off, n int }
		var pieces []piece
		for off := 0; off < size; {
			n := []int{100, 512, 4096, 700, 8192, 200000}[r.Intn(6)]
			if off%4096 != 0 && r.Intn(2) == 0 {
				n = 4096 - off%4096 // wieder auf eine Sektorgrenze
			}
			if n > size-off {
				n = size - off
			}
			pieces = append(pieces, piece{off, n})
			off += n
		}
		r.Shuffle(len(pieces), func(i, j int) { pieces[i], pieces[j] = pieces[j], pieces[i] })
		ch := make(chan piece)
		var wg sync.WaitGroup
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range ch {
					if _, err := v.WriteAt(want[p.off:p.off+p.n], int64(p.off)); err != nil {
						t.Error(err)
					}
					b := make([]byte, p.n)
					if _, err := v.ReadAt(b, int64(p.off)); err != nil || !bytes.Equal(b, want[p.off:p.off+p.n]) {
						t.Errorf("%d+%d nicht wie geschrieben (%v)", p.off, p.n, err)
					}
				}
			}()
		}
		for _, p := range pieces {
			ch <- p
		}
		close(ch)
		wg.Wait()
		got := make([]byte, size)
		if _, err := v.ReadAt(got, 0); err != nil || !bytes.Equal(got, want) {
			t.Errorf("Laufwerk mit %d-Byte-Sektoren: Inhalt falsch (%v)", ss, err)
		}
	}
}
