package carve

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// ffmpegDatei erzeugt mit ffmpeg zwei Sekunden Bild und Ton.
func ffmpegDatei(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	testutil.Need(t, "ffmpeg")
	p := filepath.Join(t.TempDir(), name)
	a := append([]string{"-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440"}, args...)
	a = append(a, "-t", "2", p)
	if out, err := exec.Command("ffmpeg", a...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %s: %v\n%s", name, err, out)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// funde legt die Dateien sektorgenau zwischen Zufallsdaten und Nullen und sucht mit allen Formaten.
func funde(t *testing.T, align int64, dateien ...[]byte) []Found {
	t.Helper()
	var img bytes.Buffer
	noise := make([]byte, 64<<10)
	rand.New(rand.NewSource(9)).Read(noise)
	img.Write(noise)
	var starts []int
	for _, d := range dateien {
		starts = append(starts, img.Len())
		img.Write(d)
		img.Write(make([]byte, (512-img.Len()%512)%512)) // bis zum nächsten Sektor, dann gleich die nächste Datei
	}
	img.Write(noise)
	disk := testutil.NewMemDisk(int64(img.Len() + 512 - img.Len()%512))
	copy(disk.Data, img.Bytes())
	st, err := Run(disk, Options{Formats: Formats, DryRun: true, MinSize: 1, Align: align})
	if err != nil {
		t.Fatal(err)
	}
	var out []Found
	for _, f := range st.Files {
		for _, s := range starts {
			if f.Offset == int64(s) {
				out = append(out, f)
			}
		}
	}
	if len(out) != len(st.Files) {
		t.Errorf("Funde an falschen Stellen: %+v", st.Files)
	}
	return out
}

// exaktGefunden prüft, dass jede Datei mit genau ihrer Länge und Endung gefunden wird.
func exaktGefunden(t *testing.T, ext []string, dateien ...[]byte) {
	t.Helper()
	for _, align := range []int64{0, 1} {
		got := funde(t, align, dateien...)
		if len(got) != len(dateien) {
			t.Fatalf("Ausrichtung %d: %d statt %d Funde: %+v", align, len(got), len(dateien), got)
		}
		for i, f := range got {
			if f.Size != int64(len(dateien[i])) || f.Ext != ext[i] {
				t.Errorf("Ausrichtung %d, Datei %d: %d Bytes als %s, erwartet %d als %s", align, i, f.Size, f.Ext, len(dateien[i]), ext[i])
			}
		}
	}
}

// 200 MB Zufallsdaten dürfen bei den neuen Typen keinen Fund ergeben, auch nicht Byte für Byte gesucht.
func keineFehltreffer(t *testing.T, ext ...string) {
	t.Helper()
	var fs []Format
	for _, e := range ext {
		f := findFmt(e)
		if f == nil {
			t.Fatalf("kein Format %s", e)
		}
		fs = append(fs, *f)
	}
	d := testutil.NewMemDisk(200 << 20)
	rand.New(rand.NewSource(12)).Read(d.Data)
	st, err := Run(d, Options{Formats: fs, DryRun: true, MinSize: 1, Align: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 0 {
		t.Fatalf("%d Fehltreffer, z. B. %+v", len(st.Files), st.Files[0])
	}
}

func TestMPEGTSEchteDateien(t *testing.T) {
	video := []string{"-c:v", "mpeg2video", "-c:a", "mp2", "-f", "mpegts"}
	ts := ffmpegDatei(t, "a.ts", video...)
	mts := ffmpegDatei(t, "a.mts", append(video, "-mpegts_m2ts_mode", "1")...)
	if len(ts)%188 != 0 || len(mts)%192 != 0 {
		t.Fatalf("ffmpeg: %d, %d", len(ts), len(mts))
	}
	exaktGefunden(t, []string{"ts", "mts"}, ts, mts)
	// Zwei Camcorder-Aufnahmen (beginnen mit der Programmliste, saubere Zeitstempel) direkt hintereinander
	// bleiben zwei Dateien: die erste endet genau auf einer Sektorgrenze.
	a, b := camcorder(mts, 500000000), camcorder(mts, 0)
	exaktGefunden(t, []string{"mts", "mts"}, a[:len(a)/(192*8)*192*8], b)
}

// camcorder macht aus der ffmpeg-Datei eine wie vom Camcorder: ohne das Info-Paket davor, mit gleichmäßiger Zeit.
func camcorder(mts []byte, start uint32) []byte {
	b := append([]byte(nil), mts[192:]...)
	for i := 0; i*192 < len(b); i++ {
		binary.BigEndian.PutUint32(b[i*192:], start+uint32(i)*3000)
	}
	return b
}

func TestMPEGTSKeineFehltreffer(t *testing.T) { keineFehltreffer(t, "ts", "mts") }
