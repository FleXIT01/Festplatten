package vdisk

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

func e01Sample(t *testing.T, level int) (path string, raw []byte) {
	t.Helper()
	raw = make([]byte, 3<<20+512)
	rand.New(rand.NewSource(9)).Read(raw[:1<<20])
	copy(raw[1<<20:], bytes.Repeat([]byte("Akt 17, Seite 4. "), 60000))
	d := testutil.NewMemDisk(int64(len(raw)))
	if _, err := d.WriteAt(raw, 0); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "x.E01")
	if _, err := CreateE01(d, path, E01Options{Level: level}); err != nil {
		t.Fatal(err)
	}
	return path, raw
}

func openSample(t *testing.T, path string) disk.Device {
	t.Helper()
	d, ok, err := Open(path)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// Ein beschädigter Chunk muss auffallen. Früher wurde der Rest still mit Nullen gefüllt.
func TestE01DamagedChunk(t *testing.T) {
	for _, level := range []int{0, 6} {
		path, raw := e01Sample(t, level)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		chunks := openSample(t, path).(*Device).r.(*ewf).chunks
		for _, k := range []int{3, 40} { // Zufall (unkomprimiert) und Text
			at := int(chunks[k].off) + 30
			if chunks[k].compressed != (level > 0 && k == 40) {
				t.Fatalf("Testaufbau: Chunk %d", k)
			}
			c := append([]byte(nil), b...)
			c[at] ^= 0x40
			if err := os.WriteFile(path, c, 0o600); err != nil {
				t.Fatal(err)
			}
			d := openSample(t, path)
			bad := 0
			got := make([]byte, 32<<10)
			for off := 0; off < len(raw); off += len(got) {
				n := len(raw) - off
				if n > len(got) {
					n = len(got)
				}
				if err := disk.ReadFull(d, got[:n], int64(off)); err != nil {
					bad++
					if !strings.Contains(err.Error(), "beschädigter Chunk") {
						t.Errorf("%v", err)
					}
				} else if !bytes.Equal(got[:n], raw[off:off+n]) {
					t.Errorf("Stufe %d, Chunk %d: falscher Inhalt ohne Fehler bei %d", level, k, off)
				}
			}
			if bad != 1 {
				t.Errorf("Stufe %d, Chunk %d: %d Fehler gemeldet, erwartet 1", level, k, bad)
			}
		}
	}
}

func TestE01ParallelReads(t *testing.T) {
	path, raw := e01Sample(t, 6)
	d := openSample(t, path)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		r := rand.New(rand.NewSource(int64(g)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				off, n := r.Intn(len(raw)-1), r.Intn(90000)+1
				if off+n > len(raw) {
					n = len(raw) - off
				}
				b := make([]byte, n)
				if err := disk.ReadFull(d, b, int64(off)); err != nil || !bytes.Equal(b, raw[off:off+n]) {
					t.Errorf("%d+%d: %v", off, n, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
