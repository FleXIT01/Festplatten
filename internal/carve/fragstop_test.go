package carve

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// stopAt hält die Suche an, sobald ein Treffer ab der Stelle off untersucht wird. Der Auslöser hängt an der
// Stelle auf dem Laufwerk und nicht an der Fundmeldung: Die kommt aus dem Hintergrund, auf schnellen Rechnern
// erst nach dem letzten Block.
func stopAt(formats []Format, off int64, stop *int32) []Format {
	formats = append([]Format(nil), formats...)
	for i := range formats {
		length := formats[i].Length
		formats[i].Length = func(r Reader, at, max int64) (int64, string) {
			if at >= off {
				atomic.StoreInt32(stop, 1)
			}
			return length(r, at, max)
		}
	}
	return formats
}

// noisyJPEG: unruhiges Bild, damit sein Datenstrom viele Blöcke füllt.
func noisyJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 256, 192))
	rand.New(rand.NewSource(3)).Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// sorted: Heile Funde werden im Hintergrund geprüft, ihre Reihenfolge neben zusammengesetzten schwankt.
func sorted(s string) string {
	lines := strings.Split(s, "\n")
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// resumeSame prüft: Der angehaltene Lauf gilt als unfertig, und Fortsetzen liefert genau dasselbe wie ein
// Lauf ohne Unterbrechung – nichts fehlt, nichts ist doppelt.
func resumeSame(t *testing.T, m *testutil.MemDisk, base Options, stopped func(o Options) (*Stats, error)) {
	t.Helper()
	opts := func(dir string) Options { o := base; o.OutDir = dir; return o }
	refDir, dir := t.TempDir(), t.TempDir()
	ref, err := Run(m, opts(refDir))
	if err != nil {
		t.Fatal(err)
	}
	want, wantReport := sorted(summary(ref)), sorted(reportBody(t, refDir))
	if !strings.Contains(wantReport, ClassReconstructed) {
		t.Fatalf("nichts zusammengesetzt – der Test prüft nichts:\n%s", wantReport)
	}
	st, err := stopped(opts(dir))
	if err != nil || !st.Unfinished {
		t.Fatalf("err %v, unfertig %v", err, st.Unfinished)
	}
	if sorted(summary(st)) == want {
		t.Fatal("schon vollständig – der Test hält zu spät an")
	}
	if _, _, ok := Unfinished(dir); !ok {
		t.Fatal("kein Stand zum Fortsetzen")
	}
	o := opts(dir)
	o.Resume = true
	st2, err := Run(m, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := sorted(summary(st2)); got != want {
		t.Fatalf("Funde nach Fortsetzen weichen ab:\n%s\nerwartet:\n%s", got, want)
	}
	if got := sorted(reportBody(t, dir)); got != wantReport {
		t.Fatalf("Bericht weicht ab:\n%s\nerwartet:\n%s", got, wantReport)
	}
	if st2.Rejected != ref.Rejected || st2.ZeroBytes != ref.ZeroBytes {
		t.Errorf("verworfen %d/%d, Nullbytes %d/%d", st2.Rejected, ref.Rejected, st2.ZeroBytes, ref.ZeroBytes)
	}
}

// Anhalten, während am Ende die zerstückelten Dateien zusammengesetzt werden.
func TestCarveStopWhileJoining(t *testing.T) {
	m, _ := fragRunDisk(t)
	resumeSame(t, m, Options{Formats: FormatByExt([]string{"jpg", "mp4", "zip"}), Fragments: true}, func(o Options) (*Stats, error) {
		var stop int32
		o.Stop, o.OnFound = &stop, func(f Found) {
			if f.Class == ClassReconstructed && f.Ext != "jpg" {
				atomic.StoreInt32(&stop, 1)
			}
		}
		return Run(m, o)
	})
}

// Anhalten mitten beim Zusammensetzen eines Fotos während der Suche. Vor dem Foto liegt im selben Block ein
// heiles (darf nach dem Fortsetzen nicht doppelt sein), dahinter noch eines.
func TestCarveStopInsidePhoto(t *testing.T) {
	jpg := noisyJPEG(t)
	for _, noSkip := range []bool{false, true} {
		m := testutil.NewMemDisk(40 << 20)
		copy(m.Data[1<<20:], jpg)
		const cut = 4096
		copy(m.Data[4<<20:], jpg[:cut])
		for i := 4<<20 + cut; i < 4<<20+cut+3*4096; i++ {
			m.Data[i] = 0xFF // Rest einer anderen Datei zwischen den Bruchstücken
		}
		copy(m.Data[4<<20+cut+3*4096:], jpg[cut:])
		copy(m.Data[8<<20:], jpg)
		resumeSame(t, m, Options{Formats: FormatByExt([]string{"jpg"}), Bifragment: true, NoSkip: noSkip}, func(o Options) (*Stats, error) {
			var stop int32
			o.Stop = &stop
			o.Formats = stopAt(o.Formats, 4<<20, &stop) // sobald das zerstückelte Foto an der Reihe ist
			return Run(m, o)
		})
	}
}
