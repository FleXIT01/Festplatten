package carve

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Die Tabellen-Suche (ein Blick je Sektor) muss exakt dieselben Funde liefern wie
// die frühere Suche je Format über den ganzen Block – auf Zufallsdaten mit vielen
// echten und angeschnittenen Signaturen, an Block- und Sektorgrenzen.
func TestAlignedScanMatchesIndexScan(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for round := 0; round < 4; round++ {
		size := int64(40 << 20)
		d := testutil.NewMemDisk(size)
		r.Read(d.Data)
		for i := 0; i < 400; i++ {
			f := Formats[r.Intn(len(Formats))]
			off := int64(r.Intn(int(size-1<<20))) &^ 511
			if r.Intn(3) == 0 {
				off += int64(r.Intn(512)) // auch nicht ausgerichtet
			}
			copy(d.Data[off+int64(f.MagicAt):], f.Magic)
		}
		// Signatur genau über einer 16-MiB-Blockgrenze
		copy(d.Data[16<<20-2:], []byte("%PDF-"))
		run := func(slow bool) []Found {
			forceIndexScan = slow
			defer func() { forceIndexScan = false }()
			st, err := Run(d, Options{Formats: Formats, DryRun: true, MinSize: 1})
			if err != nil {
				t.Fatal(err)
			}
			return st.Files
		}
		fast, slow := run(false), run(true)
		if !reflect.DeepEqual(fast, slow) {
			t.Fatalf("Runde %d: Tabellen-Suche %d Funde, Index-Suche %d Funde – nicht identisch", round, len(fast), len(slow))
		}
		t.Logf("Runde %d: %d identische Funde", round, len(fast))
	}
}

// BenchmarkCarveDryRun misst den Suchdurchsatz (go test -bench Carve ./internal/carve).
func BenchmarkCarveDryRun(b *testing.B) {
	r := rand.New(rand.NewSource(1))
	d := testutil.NewMemDisk(64 << 20)
	r.Read(d.Data)
	b.SetBytes(int64(len(d.Data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Run(d, Options{Formats: Formats, DryRun: true, MinSize: 512}); err != nil {
			b.Fatal(err)
		}
	}
}

// Die Anker-Suche bei --unaligned muss exakt dieselben Funde liefern wie die
// Suche nach der ganzen Signatur – auch in Null- und FF-Bereichen.
func TestAnchoredScanMatchesPlain(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	for round := 0; round < 3; round++ {
		size := int64(24 << 20)
		d := testutil.NewMemDisk(size)
		for off := int64(0); off < size; off += 1 << 20 {
			switch r.Intn(3) {
			case 0:
				r.Read(d.Data[off : off+1<<20])
			case 1:
				for i := off; i < off+1<<20; i++ {
					d.Data[i] = 0xFF
				}
			} // sonst Nullen
		}
		for i := 0; i < 600; i++ {
			f := Formats[r.Intn(len(Formats))]
			off := int64(r.Intn(int(size - 4096)))
			copy(d.Data[off+int64(f.MagicAt):], f.Magic)
		}
		run := func(plain bool) []Found {
			noAnchor = plain
			defer func() { noAnchor = false }()
			st, err := Run(d, Options{Formats: Formats, DryRun: true, MinSize: 1, Align: 1})
			if err != nil {
				t.Fatal(err)
			}
			return st.Files
		}
		a, p := run(false), run(true)
		if !reflect.DeepEqual(a, p) {
			t.Fatalf("Runde %d: mit Anker %d, ohne %d Funde – nicht identisch", round, len(a), len(p))
		}
		t.Logf("Runde %d: %d identische Funde", round, len(a))
	}
}
