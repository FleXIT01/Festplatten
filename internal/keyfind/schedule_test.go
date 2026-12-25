package keyfind

import (
	"encoding/hex"
	"math/rand"
	"reflect"
	"testing"
)

// slowFind rechnet für jede Stelle den ganzen Schlüsselplan aus: die Messlatte für Find.
func slowFind(buf []byte, base int64, tol, keyLen int) (out []Key) {
	n := 16 * (keyLen/4 + 7)
	for off := 0; off+n <= len(buf); off += 4 {
		bad := 0
		for i, x := range expand(buf[off : off+keyLen]) {
			if x != buf[off+i] {
				bad++
			}
		}
		if bad <= tol {
			out = append(out, Key{Offset: base + int64(off), Bits: keyLen * 8, Hex: hex.EncodeToString(buf[off : off+keyLen])})
		}
	}
	return out
}

func TestFindLikeFullExpansion(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	found := 0
	for round := 0; round < 150; round++ {
		buf := make([]byte, 200+r.Intn(6000))
		if round%3 > 0 {
			r.Read(buf)
		}
		for k := 0; k < 4; k++ {
			key := make([]byte, 16+16*r.Intn(2))
			r.Read(key)
			s := expand(key)
			for d := r.Intn(5); d > 0; d-- { // zerfallene Bytes
				s[r.Intn(len(s))] ^= byte(1 + r.Intn(255))
			}
			if p := len(buf) - len(s); p >= 0 {
				copy(buf[r.Intn(p+1)/4*4:], s)
			}
		}
		tol := r.Intn(5)
		want := append(slowFind(buf, 7<<30, tol, 32), slowFind(buf, 7<<30, tol, 16)...)
		if got := Find(buf, 7<<30, tol, true, true); !reflect.DeepEqual(got, want) {
			t.Fatalf("Runde %d, Toleranz %d: %v statt %v", round, tol, got, want)
		}
		found += len(want)
	}
	if found < 100 {
		t.Errorf("nur %d Schlüssel im Vergleich", found)
	}
}

func BenchmarkFind(b *testing.B) {
	buf := make([]byte, 32<<20)
	rand.New(rand.NewSource(2)).Read(buf)
	b.SetBytes(int64(len(buf)))
	for i := 0; i < b.N; i++ {
		Find(buf, 0, 0, true, true)
	}
}
