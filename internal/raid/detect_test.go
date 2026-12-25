package raid

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

// filled legt ein echtes Dateisystem mit vielen Ordnern an (ohne Partitionstabelle).
func filled(t *testing.T, fs string, size int64) []byte {
	t.Helper()
	dir := t.TempDir()
	tree := filepath.Join(dir, "baum")
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 120; i++ {
		p := filepath.Join(tree, fmt.Sprintf("o%d", i%8), fmt.Sprintf("u%d", i))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 1000+rnd.Intn(60000))
		rnd.Read(b)
		os.WriteFile(filepath.Join(p, "datei.bin"), b, 0o644)
	}
	img := filepath.Join(dir, "fs.img")
	os.WriteFile(img, nil, 0o644)
	if err := os.Truncate(img, size); err != nil {
		t.Fatal(err)
	}
	run := func(a ...string) {
		if out, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", a, err, out)
		}
	}
	switch fs {
	case "ext4", "ext3":
		testutil.Need(t, "mkfs."+fs)
		run("mkfs."+fs, "-q", "-d", tree, img)
	case "fat32":
		testutil.Need(t, "mkfs.fat", "mcopy")
		run("mkfs.fat", "-F32", img)
		sub, _ := filepath.Glob(tree + "/*")
		run(append(append([]string{"mcopy", "-s", "-i", img}, sub...), "::/")...)
	}
	b, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type countDev struct {
	disk.Device
	jumps *atomic.Int64
	next  atomic.Int64
}

func (c *countDev) ReadAt(p []byte, off int64) (int, error) {
	if c.next.Swap(off+int64(len(p))) != off {
		c.jumps.Add(1)
	}
	return c.Device.ReadAt(p, off)
}

// Mit echten, gefüllten Dateisystemen muss die richtige Zusammenstellung allein vorne stehen, auch wenn ein Mitglied
// fehlt – selbst dann, wenn es genau das mit dem Anfang des Laufwerks ist.
func TestDetectRealFilesystems(t *testing.T) {
	const size = 120 << 20 // durch 2, 3, 4 und 5 Datenplatten teilbar
	for _, fs := range []string{"ext4", "ext3", "fat32"} {
		fs := fs
		t.Run(fs, func(t *testing.T) {
			data := filled(t, fs, size)
			for _, tc := range []struct {
				level, n, layout int
				chunk            int64
				missing          []int
			}{
				{0, 3, 0, 128 << 10, nil},
				{0, 4, 0, 64 << 10, nil},
				{10, 4, 0x102, 64 << 10, nil},
				{5, 3, LeftSymmetric, 64 << 10, nil},
				{5, 4, RightAsymmetric, 32 << 10, nil},
				{5, 4, LeftSymmetric, 64 << 10, []int{0}},
				{5, 4, LeftSymmetric, 64 << 10, []int{2}},
				{6, 5, LeftSymmetric, 64 << 10, nil},
				{6, 5, LeftSymmetric, 64 << 10, []int{0, 3}},
			} {
				c := &Config{Level: tc.level, Chunk: tc.chunk, Layout: tc.layout}
				dataDisks := tc.n - c.parity()
				if tc.level == 10 {
					dataDisks = tc.n / 2
				}
				ms := stripe(t, c, data, tc.n, size/int64(dataDisks))
				var jumps atomic.Int64
				devs, names := make([]disk.Device, tc.n), make([]string, tc.n)
				for i, m := range ms { // rückwärts, damit die Reihenfolge nicht zufällig stimmt
					devs[tc.n-1-i], names[tc.n-1-i] = &countDev{Device: m, jumps: &jumps}, fmt.Sprint(i)
				}
				gone := map[int]bool{}
				for _, i := range tc.missing {
					devs[tc.n-1-i], gone[i] = nil, true
				}
				cands, notes, err := Detect(devs, names, DetectOptions{})
				if err != nil {
					t.Errorf("%+v: %v %v", tc, err, notes)
					continue
				}
				best := cands[0]
				ok := best.Config.Level == tc.level && best.Config.Chunk == tc.chunk && best.Config.Layout == tc.layout
				for pos, nm := range best.Config.Names {
					switch {
					case gone[pos]:
						ok = ok && nm == "missing"
					case tc.level == 10: // die Hälften eines Paars sind gleichwertig
						ok = ok && (nm == fmt.Sprint(pos) || nm == fmt.Sprint(pos^1))
					default:
						ok = ok && nm == fmt.Sprint(pos)
					}
				}
				if !ok || len(cands) > 1 && cands[1].Score >= best.Score {
					t.Errorf("%+v: erkannt %s %v Layout %d (%d Punkte, %v)", tc, best.Config, best.Config.Names, best.Config.Layout, best.Score, notes)
				}
				if jumps.Load() > 20000*int64(tc.n) {
					t.Errorf("%+v: %d Kopfbewegungen", tc, jumps.Load())
				}
			}
		})
	}
}

// Defekte Sektoren kosten nicht das Ergebnis, und Anhalten liefert den Hinweis, dass nicht alles geprüft ist.
func TestDetectBadSectorsAndStop(t *testing.T) {
	data := filled(t, "ext4", 120<<20)
	c := &Config{Level: 5, Chunk: 64 << 10, Layout: LeftSymmetric}
	ms := stripe(t, c, data, 4, 40<<20)
	for i, m := range ms {
		for k := int64(0); k < 200; k++ {
			m.BadRead[3000+int64(i)*97+k*389] = true
		}
	}
	names := []string{"0", "1", "2", "3"}
	cands, _, err := Detect(devsOf(ms), names, DetectOptions{})
	if err != nil || cands[0].Config.Chunk != c.Chunk || strings.Join(cands[0].Config.Names, "") != "0123" {
		t.Fatalf("%v %+v", err, cands)
	}
	stop := int32(1)
	_, notes, _ := Detect(devsOf(ms), names, DetectOptions{Stop: &stop})
	if !strings.Contains(strings.Join(notes, " "), "angehalten") {
		t.Errorf("kein Hinweis auf die abgebrochene Suche: %v", notes)
	}
}
