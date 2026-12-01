package carve

import (
	"bytes"
	"math/rand"
	"testing"
)

// lastIndex muss sich exakt wie bytes.LastIndex verhalten (auch bei Überlappung).
func TestLastIndexMatchesStdlib(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	seps := [][]byte{[]byte("%%EOF"), []byte("aa"), []byte("a"), []byte("xyz")}
	for n := 0; n < 3000; n++ {
		b := make([]byte, r.Intn(200))
		for i := range b {
			b[i] = "a%EOFxyz"[r.Intn(8)]
		}
		for _, s := range seps {
			if got, want := lastIndex(b, s), bytes.LastIndex(b, s); got != want {
				t.Fatalf("lastIndex(%q,%q)=%d, erwartet %d", b, s, got, want)
			}
		}
	}
}
