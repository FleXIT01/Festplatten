package rescue

import (
	"bytes"
	"crypto/rand"
	mrand "math/rand"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestMapSetMatchesNaive(t *testing.T) {
	const size = 4096
	m := NewMap(size)
	naive := make([]byte, size)
	for i := range naive {
		naive[i] = NonTried
	}
	r := mrand.New(mrand.NewSource(1))
	states := []byte{NonTried, NonTrimmed, NonScraped, BadSector, Finished}
	for k := 0; k < 3000; k++ {
		p := r.Int63n(size)
		l := r.Int63n(size-p) + 1
		st := states[r.Intn(len(states))]
		m.Set(p, l, st)
		for i := p; i < p+l; i++ {
			naive[i] = st
		}
	}
	var pos int64
	for i, rg := range m.Regions {
		if rg.Pos != pos {
			t.Fatalf("Lücke/Überlappung bei Region %d", i)
		}
		if i > 0 && m.Regions[i-1].Status == rg.Status {
			t.Fatalf("nicht verschmolzen bei %d", i)
		}
		for j := rg.Pos; j < rg.End(); j++ {
			if naive[j] != rg.Status {
				t.Fatalf("Status falsch bei %d", j)
			}
		}
		pos = rg.End()
	}
	if pos != size {
		t.Fatalf("Map deckt %d statt %d ab", pos, size)
	}
}

func TestMapSaveLoad(t *testing.T) {
	m := NewMap(1 << 20)
	m.Set(4096, 512, BadSector)
	m.Set(0, 4096, Finished)
	p := filepath.Join(t.TempDir(), "x.map")
	if err := m.Save(p, "test"); err != nil {
		t.Fatal(err)
	}
	l, err := LoadMap(p, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Regions) != len(m.Regions) {
		t.Fatalf("%v != %v", l.Regions, m.Regions)
	}
}

func TestRescueWithBadSectors(t *testing.T) {
	src := testutil.NewMemDisk(8 << 20)
	rand.Read(src.Data)
	bad := []int64{10, 11, 12, 5000, 16000}
	for _, b := range bad {
		src.BadRead[b] = true
	}
	dst := testutil.NewMemDisk(8 << 20)
	mp := filepath.Join(t.TempDir(), "r.map")
	st, err := Run(src, dst, Options{MapFile: mp, Retries: 1, BlockSize: 64 << 10})
	if err != nil {
		t.Fatal(err)
	}
	if st.Bad != int64(len(bad))*512 {
		t.Fatalf("defekt %d, erwartet %d", st.Bad, len(bad)*512)
	}
	if st.Pending != 0 {
		t.Fatalf("offen: %d", st.Pending)
	}
	for s := int64(0); s < 8<<20/512; s++ {
		isBad := false
		for _, b := range bad {
			if b == s {
				isBad = true
			}
		}
		a, b := src.Data[s*512:s*512+512], dst.Data[s*512:s*512+512]
		if !isBad && !bytes.Equal(a, b) {
			t.Fatalf("Sektor %d nicht korrekt gerettet", s)
		}
	}
	// Fortsetzen: Sektor wird wieder lesbar
	delete(src.BadRead, 5000)
	st, err = Run(src, dst, Options{MapFile: mp, Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if st.Bad != 4*512 {
		t.Fatalf("nach Fortsetzung defekt %d", st.Bad)
	}
	if !bytes.Equal(src.Data[5000*512:5001*512], dst.Data[5000*512:5001*512]) {
		t.Fatal("Sektor 5000 bei Fortsetzung nicht gerettet")
	}
}
