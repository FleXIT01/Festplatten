package rescue

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

type badDev struct {
	disk.Device
	bad   [][2]int64 // Anfang, Ende
	phys  int
	fails int
}

func (d *badDev) PhysicalSectorSize() int { return d.phys }

func (d *badDev) ReadAt(p []byte, off int64) (int, error) {
	for _, r := range d.bad {
		if off < r[1] && off+int64(len(p)) > r[0] {
			d.fails++
			return 0, errors.New("input/output error")
		}
	}
	return d.Device.ReadAt(p, off)
}

// Ganze physische Sektoren sparen Fehlversuche; lesbare Bytes gehen dabei nie verloren – auch dann nicht, wenn
// die Angabe des Laufwerks nicht stimmt und nur ein Teil des physischen Sektors defekt ist.
func TestPhysischeSektoren(t *testing.T) {
	const size = 24 << 20
	b := make([]byte, size)
	rand.New(rand.NewSource(3)).Read(b)
	dir := t.TempDir()
	img := filepath.Join(dir, "quelle")
	if err := os.WriteFile(img, b, 0o600); err != nil {
		t.Fatal(err)
	}
	whole := [][2]int64{{2 << 20, 2<<20 + 4096}, {5<<20 + 8192, 5<<20 + 200<<10}, {11 << 20, 12 << 20}, {size - 4096, size}}
	parts := [][2]int64{{2<<20 + 512, 2<<20 + 1024}, {5<<20 + 512, 5<<20 + 100<<10 + 1536}, {size - 512, size}}
	run := func(name string, bad [][2]int64, phys int, o Options) int {
		src, err := disk.Open(img, disk.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		out := filepath.Join(dir, "ziel")
		if err := os.WriteFile(out, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		dst, err := disk.Open(out, disk.OpenOptions{Write: true, Create: true})
		if err != nil {
			t.Fatal(err)
		}
		d := &badDev{Device: src, bad: bad, phys: phys}
		o.TargetNew = true
		st, err := Run(d, dst, o)
		dst.Close()
		if err != nil || !st.Completed {
			t.Fatalf("%s: %+v %v", name, st, err)
		}
		want, lost := append([]byte(nil), b...), int64(0)
		for _, r := range bad {
			lost += r[1] - r[0]
			for i := r[0]; i < r[1]; i++ {
				want[i] = 0
			}
		}
		got, _ := os.ReadFile(out)
		if st.Bad != lost || !bytes.Equal(got, want) {
			t.Errorf("%s: %d Bytes als defekt vermerkt, wirklich defekt sind %d", name, st.Bad, lost)
		}
		return d.fails
	}
	for _, reverse := range []bool{false, true} {
		o := Options{Reverse: reverse, Retries: 2}
		single, unit := run("512", whole, 512, o), run("4096", whole, 4096, o)
		if unit*5 > single {
			t.Errorf("4096-Byte-Sektoren: %d Fehlversuche, einzeln wären es %d", unit, single)
		}
		run("falsche Angabe", parts, 4096, o)
	}
}
