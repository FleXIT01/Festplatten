package backup

import (
	"bytes"
	"compress/flate"
	"math/rand"
	"testing"
)

// altesFormat ist das Packen, wie es bis 2.15 war: die Vorlage, gegen die das Format byteweise verglichen wird.
func altesFormat(b []byte, compressed bool) []byte {
	var out bytes.Buffer
	out.WriteByte(0)
	if compressed {
		var z bytes.Buffer
		z.WriteByte(1)
		w, _ := flate.NewWriter(&z, flate.BestSpeed)
		w.Write(b)
		w.Close()
		if z.Len() < len(b)*15/16 {
			out = z
		}
	}
	if out.Len() > 0 && out.Bytes()[0] == 0 {
		out.Write(b)
	}
	return out.Bytes()
}

// Der wiederverwendete Arbeitsspeicher darf am gespeicherten Block nichts ändern, auch nicht nach anderen Blöcken.
func TestBlockformatUnveraendert(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	zufall := make([]byte, 300<<10)
	rnd.Read(zufall)
	text := bytes.Repeat([]byte("Festplatte 12345\n"), 20000)
	halb := append(append([]byte{}, zufall[:100<<10]...), text[:100<<10]...)
	blocks := [][]byte{zufall, text, halb, text[:1], zufall[:17], make([]byte, 70000), {}, zufall[:128<<10], text}
	for _, compressed := range []bool{true, false} {
		r := &Repo{}
		r.Cfg.Compressed = compressed
		p := new(packBuf)
		for i, b := range blocks {
			got, err := r.encode("x", b, p)
			if err != nil {
				t.Fatal(err)
			}
			if want := altesFormat(b, compressed); !bytes.Equal(got, want) {
				t.Errorf("Block %d, gepackt %v: %d Bytes (Art %v), erwartet %d (Art %v)", i, compressed, len(got), got[:1], len(want), want[:1])
			}
		}
	}
}

func TestAllZero(t *testing.T) {
	for _, n := range []int{0, 1, 2, 7, 8, 9, 4096, 100001} {
		b := make([]byte, n)
		if !allZero(b) {
			t.Errorf("%d Nullen nicht erkannt", n)
		}
		for _, i := range []int{0, 1, n / 2, n - 2, n - 1} {
			if i < 0 || i >= n {
				continue
			}
			b[i] = 1
			if allZero(b) {
				t.Errorf("Länge %d: Byte %d übersehen", n, i)
			}
			b[i] = 0
		}
	}
}
