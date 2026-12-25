package imaging

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/testutil"
)

// mixedDisk: Zufall, Text und Leeres, die Länge kein Vielfaches der Blockgröße.
func mixedDisk(t *testing.T) *testutil.MemDisk {
	t.Helper()
	d := testutil.NewMemDisk(3<<20 + 512)
	b := make([]byte, 1<<20)
	rand.New(rand.NewSource(3)).Read(b)
	if _, err := d.WriteAt(b, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteAt(bytes.Repeat([]byte("Text für 32 Byte lange Zeilen..\n"), 30000)[:900<<10], 1<<20); err != nil {
		t.Fatal(err)
	}
	return d
}

func content(t *testing.T, d *testutil.MemDisk) []byte {
	t.Helper()
	b := make([]byte, d.Size())
	if _, err := d.ReadAt(b, 0); err != nil && err != io.EOF {
		t.Fatal(err)
	}
	return b
}

func noLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		for i := 0; runtime.NumGoroutine() > before; i++ {
			if i > 500 {
				t.Errorf("%d Goroutinen, vorher %d", runtime.NumGoroutine(), before)
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
}

func readAll(b []byte) ([]byte, error) {
	r, _, err := Decompress(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var out bytes.Buffer
	_, err = copyProgress(&out, r, nil)
	return out.Bytes(), err
}

func packedImage(t *testing.T) (gz, raw []byte) {
	t.Helper()
	d := mixedDisk(t)
	p := filepath.Join(t.TempDir(), "a.img.gz")
	res, err := CreateImage(d, p, Options{Compress: true, Verify: true, BlockSize: 256 << 10}, &Meta{})
	if err != nil || !res.Verified || res.Bytes != d.Size() {
		t.Fatalf("%+v, %v", res, err)
	}
	gz, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := exec.LookPath("gzip"); err == nil { // muss für alle lesbar bleiben
		c := exec.Command(g, "-dc")
		c.Stdin = bytes.NewReader(gz)
		if out, err := c.Output(); err != nil || !bytes.Equal(out, content(t, d)) {
			t.Fatalf("gzip -dc: %d Byte, %v", len(out), err)
		}
	}
	return gz, content(t, d)
}

func TestCompressedImage(t *testing.T) {
	noLeak(t)
	z, raw := packedImage(t)
	var foreign bytes.Buffer // wie von gzip oder pigz: ohne Längenangabe, auch mehrere hintereinander
	for _, part := range [][]byte{raw[:1000], raw[1000:]} {
		w := gzip.NewWriter(&foreign)
		w.Write(part)
		w.Close()
	}
	for _, c := range []struct {
		name    string
		z, want []byte
	}{{"fpt", z, raw}, {"fremd", foreign.Bytes(), raw},
		{"gemischt", append(append([]byte(nil), z...), foreign.Bytes()...), append(append([]byte(nil), raw...), raw...)}} {
		if got, err := readAll(c.z); err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("%s: %d von %d Byte, %v", c.name, len(got), len(c.want), err)
		}
	}
	// vorzeitig zu Ende hören
	r, _, err := Decompress(bytes.NewReader(z))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(r, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	r.Close()
}

// Eine abgeschnittene Datei wurde früher bis zur Schnittstelle zurückgespielt und als Erfolg gemeldet.
func TestTruncatedAndDamaged(t *testing.T) {
	noLeak(t)
	z, raw := packedImage(t)
	var foreign bytes.Buffer
	w := gzip.NewWriter(&foreign)
	w.Write(raw)
	w.Close()
	files := map[string][]byte{"fpt": z, "fremd": foreign.Bytes()}
	if p, err := exec.LookPath("bzip2"); err == nil {
		c := exec.Command(p, "-c")
		c.Stdin = bytes.NewReader(raw[:300000])
		if files["bzip2"], err = c.Output(); err != nil {
			t.Fatal(err)
		}
	}
	for name, b := range files {
		for _, cut := range []int{len(b) / 3, len(b) / 2, len(b) - 9, len(b) - 1} {
			if _, err := readAll(b[:cut]); !errors.Is(err, ErrTruncated) {
				t.Errorf("%s nach %d von %d Byte abgeschnitten: %v", name, cut, len(b), err)
			}
		}
		for _, at := range []int{len(b) / 3, len(b) - 6} {
			c := append([]byte(nil), b...)
			c[at] ^= 0x55
			if got, err := readAll(c); err == nil {
				t.Errorf("%s bei %d beschädigt: %d Byte ohne Fehler", name, at, len(got))
			}
		}
	}
	p := filepath.Join(t.TempDir(), "halb.img.gz")
	if err := os.WriteFile(p, z[:len(z)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(p, testutil.NewMemDisk(8<<20), Options{}); !errors.Is(err, ErrTruncated) && err == nil {
		t.Errorf("Zurückspielen einer halben Datei: %v", err)
	}
	if _, _, err := HashImage(p, nil); !errors.Is(err, ErrTruncated) {
		t.Errorf("Prüfen einer halben Datei: %v", err)
	}
}

func TestCompressedReadErrorsStopUnused(t *testing.T) {
	noLeak(t)
	old := retryDelay
	retryDelay = 0
	defer func() { retryDelay = old }()
	p := filepath.Join(t.TempDir(), "a.gz")
	d := mixedDisk(t)
	d.BadRead = map[int64]bool{3000: true}
	if _, err := CreateImage(d, p, Options{Compress: true, BlockSize: 256 << 10}, nil); err == nil {
		t.Error("Lesefehler nicht gemeldet")
	}
	if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 0 {
		t.Errorf("halbes Abbild liegen geblieben: %v", es)
	}
	res, err := CreateImage(d, p, Options{Compress: true, SkipErrors: true, Verify: true, BlockSize: 256 << 10,
		Unused: [][2]int64{{2 << 20, 1 << 20}}}, nil)
	if err != nil || res.ReadErrors != 1 || res.Skipped != 1<<20 || !res.Verified {
		t.Errorf("%+v, %v", res, err)
	}
	stop := int32(1)
	if _, err := CreateImage(d, p, Options{Compress: true, Stop: &stop}, nil); err == nil {
		t.Error("Anhalten nicht beachtet")
	}
	if _, err := CreateImage(d, p, Options{Compress: true, Level: 77}, nil); err == nil {
		t.Error("ungültige Stufe angenommen")
	}
}
