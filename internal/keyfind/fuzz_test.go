package keyfind

import "testing"

// FuzzFind: RAM-Abbilder und Ruhezustandsdateien sind beliebige Bytes – kein Absturz, Treffer
// liegen immer im durchsuchten Bereich und haben die gemeldete Länge.
func FuzzFind(f *testing.F) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	mem := make([]byte, 600)
	copy(mem[17:], expand(key))
	f.Add(mem, int64(4096), 0)
	f.Add(mem[:250], int64(-1), 3)
	f.Add([]byte{}, int64(0), 100)
	f.Fuzz(func(t *testing.T, buf []byte, base int64, tol int) {
		if tol < 0 || tol > 64 || base < 0 || base > 1<<50 {
			return
		}
		for _, k := range Find(buf, base, tol, true, true) {
			if k.Bits != 128 && k.Bits != 256 || len(k.Hex) != k.Bits/4 {
				t.Fatalf("Treffer mit falscher Länge: %+v", k)
			}
			if k.Offset < base || k.Offset-base+int64(k.Bits/8) > int64(len(buf)) {
				t.Fatalf("Treffer außerhalb des Puffers: %+v (Puffer %d ab %d)", k, len(buf), base)
			}
		}
	})
}
