package wipe

import "testing"

func TestRandIndex(t *testing.T) {
	seen := map[int64]bool{}
	for i := 0; i < 2000; i++ {
		v := RandIndex(10)
		if v < 0 || v >= 10 {
			t.Fatalf("außerhalb: %d", v)
		}
		seen[v] = true
	}
	if len(seen) != 10 {
		t.Fatalf("nicht alle Werte erreicht: %v", seen)
	}
	if RandIndex(1) != 0 || RandIndex(0) != 0 {
		t.Fatal("Randfälle")
	}
}
