package fsx

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Chaos-Tests: Fuzzing findet Abstürze bei Zufallsdaten. Hier werden dagegen ECHTE, gültige Images
// gezielt so beschädigt, wie es bei defekten Laufwerken vorkommt – abgeschnitten, Nullsektoren mitten in
// den Metadaten, einzelne Bitfehler – und jeder Leser muss damit ohne Absturz, ohne Endlosschleife und
// ohne Speicherexplosion fertig werden. Fehlermeldungen sind erlaubt, Hänger nicht.

const (
	chaosTimeout = 15 * time.Second
	chaosMaxOut  = 256 << 20 // mehr darf beim Wiederherstellen aller Dateien nicht herauskommen
)

type countWriter struct{ n int64 }

func (c *countWriter) Write(b []byte) (int, error) {
	c.n += int64(len(b))
	if c.n > chaosMaxOut {
		return 0, fmt.Errorf("Ausgabe über %d MiB – Speicher-/Größenexplosion", chaosMaxOut>>20)
	}
	return len(b), nil
}

// chaosRun liest ein (beschädigtes) Image vollständig: erkennen, auflisten, jede Datei wiederherstellen.
func chaosRun(img []byte) (err error) {
	_, err = chaosRead(img)
	return err
}

// chaosRead liefert zusätzlich die Zahl der wiederhergestellten Bytes.
func chaosRead(img []byte) (read int64, err error) {
	done := make(chan error, 1)
	var cw countWriter
	go func() {
		defer func() {
			if r := recover(); r != nil {
				buf := make([]byte, 4096)
				buf = buf[:runtime.Stack(buf, false)]
				done <- fmt.Errorf("Absturz: %v\n%s", r, buf)
			}
		}()
		l, err := OpenAny(bytes.NewReader(img), 0)
		if err != nil {
			done <- nil // nicht erkannt ist in Ordnung
			return
		}
		files, _ := l.List(false, nil)
		for i, f := range files {
			if f.Dir || i > 400 {
				continue
			}
			if rec, ok := l.(Recoverer); ok {
				if err := rec.Recover(f, &cw); err != nil && cw.n > chaosMaxOut {
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	select {
	case err = <-done:
		return cw.n, err
	case <-time.After(chaosTimeout):
		return 0, fmt.Errorf("hängt (> %v)", chaosTimeout)
	}
}

func loadGz(t *testing.T, p string) []byte {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestChaosCorruptedImages(t *testing.T) {
	imgs := []string{"fat12.img.gz", "fat16.img.gz", "ex.img.gz", "e4.img.gz", "ntfs.img.gz", "xfs.img.gz", "btrfs.img.gz", "zfs-fuse.img.gz"}
	rounds := 40
	if testing.Short() {
		rounds = 8
	}
	for _, name := range imgs {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			orig := loadGz(t, filepath.Join("testdata", name))
			chaosImage(t, orig, rounds)
		})
	}
}

// Dieselben Beschädigungen auf den echten Images von Digital Corpora (scripts/realdata.sh, als Rohabbild).
func TestChaosRealImages(t *testing.T) {
	dir := os.Getenv("FPT_REALDATA_RAW")
	if dir == "" {
		t.Skip("FPT_REALDATA_RAW nicht gesetzt (Ordner mit entpackten *.raw-Images)")
	}
	raws, _ := filepath.Glob(filepath.Join(dir, "*.raw"))
	for _, p := range raws {
		p := p
		t.Run(filepath.Base(p), func(t *testing.T) {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			chaosImage(t, b, 20)
		})
	}
}

func chaosImage(t *testing.T, orig []byte, rounds int) {
	t.Helper()
	{
		{
			if n, err := chaosRead(orig); err != nil || n == 0 {
				t.Fatalf("schon das unbeschädigte Image: %d Byte gelesen, %v", n, err)
			}
			rng := rand.New(rand.NewSource(int64(len(orig)))) // reproduzierbar
			meta := len(orig)
			if meta > 2<<20 {
				meta = 2 << 20 // Metadaten liegen fast immer am Anfang
			}
			var cases []func([]byte) ([]byte, string)
			for _, frac := range []int{2, 3, 4, 8, 16, 64} {
				frac := frac
				cases = append(cases, func(b []byte) ([]byte, string) {
					return b[:len(b)/frac], fmt.Sprintf("abgeschnitten auf 1/%d", frac)
				})
			}
			for off := 0; off < 128<<10 && off < len(orig); off += 4096 {
				off := off
				cases = append(cases, func(b []byte) ([]byte, string) {
					end := off + 4096
					if end > len(b) {
						end = len(b)
					}
					for i := off; i < end; i++ {
						b[i] = 0
					}
					return b, fmt.Sprintf("Nullsektor bei %d", off)
				})
			}
			for r := 0; r < rounds; r++ {
				n := 1 + rng.Intn(16)
				pos := make([]int, n)
				for i := range pos {
					pos[i] = rng.Intn(meta)
				}
				bit := byte(1 << uint(rng.Intn(8)))
				cases = append(cases, func(b []byte) ([]byte, string) {
					for _, p := range pos {
						b[p] ^= bit
					}
					return b, fmt.Sprintf("%d Bitfehler (Maske %#x) bei %v", n, bit, pos)
				})
				// ganze Blöcke mit Zufall (z. B. Sektor mit Fremddaten)
				o := rng.Intn(meta)
				seed := rng.Int63()
				cases = append(cases, func(b []byte) ([]byte, string) {
					rr := rand.New(rand.NewSource(seed))
					end := o + 512
					if end > len(b) {
						end = len(b)
					}
					rr.Read(b[o:end])
					return b, fmt.Sprintf("Zufallssektor bei %d", o)
				})
			}
			buf := make([]byte, len(orig)) // ein Puffer für alle Fälle: Auf 32 Bit reicht der Speicher sonst nicht
			for _, c := range cases {
				copy(buf, orig)
				img, what := c(buf)
				if err := chaosRun(img); err != nil {
					t.Errorf("%s: %v", what, err)
					buf = make([]byte, len(orig)) // nach einer Zeitüberschreitung liest dort noch jemand
				}
			}
			t.Logf("%d Beschädigungen überstanden", len(cases))
		}
	}
}
