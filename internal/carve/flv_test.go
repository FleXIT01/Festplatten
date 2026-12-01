package carve

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Echte FLV-Dateien (ffmpeg) zwischen Zufall und Nullen: fpt muss sie byte-genau
// finden – ausgerichtet und an beliebigen Positionen.
func TestFLVRealFiles(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg fehlt")
	}
	dir := t.TempDir()
	mk := func(name string, args ...string) []byte {
		p := filepath.Join(dir, name)
		a := append([]string{"-v", "error", "-y"}, args...)
		a = append(a, "-t", "2", p)
		if out, err := exec.Command("ffmpeg", a...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v\n%s", name, err, out)
		}
		b, _ := os.ReadFile(p)
		return b
	}
	files := map[string][]byte{
		"av.flv":    mk("av.flv", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-f", "lavfi", "-i", "sine=frequency=440", "-c:v", "flv1", "-c:a", "adpcm_swf", "-ar", "22050"),
		"video.flv": mk("video.flv", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=10", "-c:v", "flv1"),
		"audio.flv": mk("audio.flv", "-f", "lavfi", "-i", "sine=frequency=440", "-c:a", "adpcm_swf", "-ar", "22050"),
	}
	f := findFmt("flv")
	for name, want := range files {
		for _, shift := range []int64{0, 3} { // ausgerichtet und versetzt
			var buf bytes.Buffer
			buf.Write(make([]byte, 4096)) // Nullen davor
			buf.Write(bytes.Repeat([]byte{0x55}, int(shift)))
			start := int64(buf.Len())
			buf.Write(want)
			buf.Write(make([]byte, 1<<20)) // Nullen danach (früher lief der Prüfer hinein)
			l, _ := SafeLength(f, memX(buf.Bytes()), start, int64(buf.Len())-start)
			if l != int64(len(want)) {
				t.Errorf("%s (Versatz %d): Länge %d, erwartet %d", name, shift, l, len(want))
			}
		}
	}
}

// Zufallsdaten mit Nullbereichen und eingestreuten „FLV“-Kennungen dürfen keine
// FLV-Fehltreffer liefern (früher: Hunderte MB lange Schein-Videos).
func TestFLVNoFalsePositives(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	d := testutil.NewMemDisk(64 << 20)
	for off := 0; off < len(d.Data); off += 1 << 20 {
		if r.Intn(2) == 0 {
			r.Read(d.Data[off : off+1<<20])
		}
	}
	for i := 0; i < 2000; i++ {
		off := r.Intn(len(d.Data) - 16)
		copy(d.Data[off:], "FLV")
		if i%2 == 0 { // halb gültiger Kopf mit zufälligem Datenbeginn
			d.Data[off+3], d.Data[off+4] = 1, 5
		}
	}
	st, err := Run(d, Options{Formats: []Format{*findFmt("flv")}, DryRun: true, Align: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 0 {
		t.Fatalf("%d FLV-Fehltreffer, z. B. %+v", len(st.Files), st.Files[0])
	}
}
