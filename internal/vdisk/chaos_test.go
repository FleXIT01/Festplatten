package vdisk

import (
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Chaos-Test für Containerformate: echte E01-Dateien (Digital Corpora, scripts/realdata.sh) abgeschnitten
// und mit Bitfehlern – Öffnen und vollständiges Lesen darf weder abstürzen noch hängen.
func TestChaosE01(t *testing.T) {
	dir := os.Getenv("FPT_REALDATA")
	if dir == "" {
		t.Skip("FPT_REALDATA nicht gesetzt")
	}
	src := filepath.Join(dir, "nps-2009-ntfs1/ntfs1-gen1.E01")
	orig, err := os.ReadFile(src)
	if err != nil {
		t.Skip(err)
	}
	rng := rand.New(rand.NewSource(1))
	type mut struct {
		what string
		b    []byte
	}
	var muts []mut
	for _, frac := range []int{2, 3, 5, 10, 50} {
		muts = append(muts, mut{fmt.Sprintf("abgeschnitten auf 1/%d", frac), orig[:len(orig)/frac]})
	}
	for i := 0; i < 30; i++ {
		b := append([]byte(nil), orig...)
		var pos []int
		for k := 0; k < 1+rng.Intn(8); k++ {
			p := rng.Intn(len(b))
			if i%2 == 0 {
				p = rng.Intn(64 << 10) // Kopf- und Tabellenbereiche
			}
			b[p] ^= byte(1 << uint(rng.Intn(8)))
			pos = append(pos, p)
		}
		muts = append(muts, mut{fmt.Sprintf("Bitfehler bei %v", pos), b})
	}
	tmp := t.TempDir()
	for i, m := range muts {
		p := filepath.Join(tmp, fmt.Sprintf("m%d.E01", i))
		if err := os.WriteFile(p, m.b, 0o644); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					buf := make([]byte, 4096)
					done <- fmt.Errorf("Absturz: %v\n%s", r, buf[:runtime.Stack(buf, false)])
				}
			}()
			d, _, err := Open(p)
			if err != nil {
				done <- nil
				return
			}
			defer d.Close()
			buf := make([]byte, 1<<20)
			for off := int64(0); off < d.Size(); off += int64(len(buf)) {
				if _, err := d.ReadAt(buf, off); err != nil && err != io.EOF {
					break // Lesefehler sind erlaubt
				}
			}
			done <- nil
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", m.what, err)
			}
		case <-time.After(30 * time.Second):
			t.Errorf("%s: hängt", m.what)
		}
		os.Remove(p)
	}
	t.Logf("%d beschädigte E01-Dateien überstanden", len(muts))
}
