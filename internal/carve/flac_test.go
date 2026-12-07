package carve

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// FLAC-Dateien (mit ffmpeg erzeugt: Stereo 16 Bit, Mono 24 Bit, 5.1) müssen aufs Byte genau
// erkannt werden – gleich, was danach kommt; abgeschnittene enden nach dem letzten heilen Frame.
func TestFLACExactLength(t *testing.T) {
	files, _ := filepath.Glob("testdata/flac/*.flac")
	if len(files) < 3 {
		t.Fatal("Testdateien fehlen")
	}
	f := findFmt("flac")
	r := rand.New(rand.NewSource(4))
	for _, p := range files {
		b, _ := os.ReadFile(p)
		noise := make([]byte, 200000)
		r.Read(noise)
		other, _ := os.ReadFile(files[0])
		for name, after := range map[string][]byte{"Zufall": noise, "Nullen": make([]byte, 200000), "andere FLAC": other} {
			buf := append(append([]byte{}, b...), after...)
			if l, _ := SafeLength(f, memX(buf), 0, f.Max); l != int64(len(b)) {
				t.Errorf("%s + %s: Länge %d statt %d", filepath.Base(p), name, l, len(b))
			}
		}
		// abgeschnitten: Rest überschrieben → Ende nach dem letzten vollständigen Frame
		cut := len(b) - 1500 // Metadaten enthalten 8 KiB Füllblock: nur das Ende abschneiden
		buf := append(append([]byte{}, b[:cut]...), noise...)
		l, _ := SafeLength(f, memX(buf), 0, f.Max)
		if l <= 0 || l > int64(cut) || l < int64(cut)-70000 {
			t.Errorf("%s abgeschnitten bei %d: Länge %d", filepath.Base(p), cut, l)
		}
		if !bytes.Equal(buf[:l], b[:l]) {
			t.Errorf("%s: abgeschnittene Länge enthält fremde Daten", filepath.Base(p))
		}
	}
}

// Die letzte FLAC-Datei auf dem Laufwerk wurde früher verworfen (keine folgende Signatur), und
// jede andere las bis zur nächsten FLAC – bis 2 GiB.
func TestFLACLastFileFoundCheaply(t *testing.T) {
	b, _ := os.ReadFile("testdata/flac/sine-stereo16.flac")
	m := testutil.NewMemDisk(256 << 20)
	copy(m.Data[1<<20:], b)
	d := &countDev{MemDisk: m}
	st, err := Run(d, Options{OutDir: t.TempDir(), Formats: FormatByExt([]string{"flac"})})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 1 || st.Files[0].Size != int64(len(b)) {
		t.Fatalf("Funde: %+v", st.Files)
	}
	if d.bytes > int64(len(m.Data))*11/10 {
		t.Fatalf("%d MiB gelesen für %d MiB", d.bytes>>20, len(m.Data)>>20)
	}
}
