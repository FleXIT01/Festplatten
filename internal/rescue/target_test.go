package rescue

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// full nimmt ab einer Stelle nichts mehr an (Ziel voll oder abgesteckt).
type full struct {
	*testutil.MemDisk
	from int64
}

func (f *full) WriteAt(b []byte, off int64) (int, error) {
	if f.from >= 0 && off >= f.from {
		return 0, errors.New("no space left on device")
	}
	return f.MemDisk.WriteAt(b, off)
}

// yanked ist eine Quelle, die nach left gelesenen Bytes abgezogen wird.
type yanked struct {
	*testutil.MemDisk
	left int64
}

func (y *yanked) ReadAt(b []byte, off int64) (int, error) {
	if y.left -= int64(len(b)); y.left < 0 {
		return 0, errors.New("no such device")
	}
	return y.MemDisk.ReadAt(b, off)
}
func (y *yanked) Lost() bool { return y.left < 0 }

func source() *testutil.MemDisk {
	src := testutil.NewMemDisk(1 << 20)
	for i := range src.Data {
		src.Data[i] = byte(i*7 + i>>9)
	}
	return src
}

// Nimmt das Ziel beim Nachlesen einzelner Sektoren nichts an, sind diese Sektoren der Quelle nicht defekt.
func TestZielfehlerIstKeinDefekterSektor(t *testing.T) {
	src := source()
	src.BadRead = map[int64]bool{1030: true}
	mf := filepath.Join(t.TempDir(), "r.map")
	dst := &full{MemDisk: testutil.NewMemDisk(1 << 20), from: -1}
	// Phase 1 läuft durch, danach ist das Ziel voll
	if _, err := Run(src, dst, Options{MapFile: mf, NoTrim: true, NoScrape: true}); err != nil {
		t.Fatal(err)
	}
	dst.from = 0
	st, err := Run(src, dst, Options{MapFile: mf})
	if err == nil || !strings.Contains(err.Error(), "Schreibfehler am Ziel") {
		t.Fatalf("Zielfehler nicht gemeldet: %v", err)
	}
	if st.Bad != 0 {
		t.Fatalf("%d Bytes der Quelle fälschlich als defekt vermerkt", st.Bad)
	}
	dst.from = -1
	if st, err = Run(src, dst, Options{MapFile: mf}); err != nil || st.Bad != 512 {
		t.Fatalf("fortgesetzt: %+v %v", st, err)
	}
	src.Data = append([]byte(nil), src.Data...)
	copy(src.Data[1030*512:1031*512], dst.Data[1030*512:1031*512]) // nur dieser Sektor darf abweichen
	if !bytes.Equal(src.Data, dst.Data) {
		t.Fatal("Inhalt nach dem Fortsetzen falsch")
	}
}

// Wird die Quelle abgezogen, bleibt der Rest offen statt als defekt zu gelten.
func TestQuelleAbgesteckt(t *testing.T) {
	src, dst := source(), testutil.NewMemDisk(1<<20)
	mf := filepath.Join(t.TempDir(), "r.map")
	st, err := Run(&yanked{MemDisk: src, left: 300 << 10}, dst, Options{MapFile: mf})
	if !errors.Is(err, ErrDeviceLost) || st.Bad != 0 || st.Rescued == 0 {
		t.Fatalf("%v %+v", err, st)
	}
	if st, err = Run(src, dst, Options{MapFile: mf}); err != nil || st.Bad != 0 || !bytes.Equal(src.Data, dst.Data) {
		t.Fatalf("fortgesetzt: %v %+v", err, st)
	}
}
