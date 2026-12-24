package resize

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/flexit01/festplatten/internal/fsx"
)

// fatFiles liest alle Dateien eines FAT/exFAT-Volumes mit dem unabhängigen Leser aus fsx.
func fatFiles(t *testing.T, f *os.File, off int64) map[string][32]byte {
	t.Helper()
	v, err := fsx.OpenFAT(f, off)
	if err != nil {
		t.Fatal(err)
	}
	list, err := v.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][32]byte{}
	for _, fe := range list {
		if fe.Dir || fe.Deleted {
			continue
		}
		var b bytes.Buffer
		if err := v.Recover(fe, &b); err != nil {
			t.Fatalf("%s: %v", fe.Path, err)
		}
		out[fe.Path] = sha256.Sum256(b.Bytes())
	}
	return out
}

func sameFiles(t *testing.T, want, got map[string][32]byte) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%d Dateien statt %d", len(got), len(want))
	}
	for p, h := range want {
		if got[p] != h {
			t.Fatalf("%s: Inhalt verändert", p)
		}
	}
}

// deleteFile löscht eine Datei im Wurzelverzeichnis direkt im Volume (Eintrag 0xE5, Kette frei).
func deleteFile(t *testing.T, f *os.File, off int64, short string) {
	t.Helper()
	v, err := openFATVol(f, off)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := v.walk()
	if err != nil {
		t.Fatal(err)
	}
	root := tr.objs[tr.root]
	for _, s := range tr.sites {
		if s.dir != tr.root || s.obj < 0 {
			continue
		}
		pos := v.clusOff(root.chain[s.off/v.csz]) + s.off%v.csz
		e := make([]byte, 32)
		f.ReadAt(e, pos)
		if string(e[:11]) != short {
			continue
		}
		e[0] = 0xE5
		f.WriteAt(e, pos)
		raw := make([]byte, v.fatLen*v.bps)
		f.ReadAt(raw, off+v.fatStart*v.bps)
		for _, c := range tr.objs[s.obj].chain {
			copy(raw[c*4:], []byte{0, 0, 0, 0})
		}
		for i := int64(0); i < v.nfats; i++ {
			f.WriteAt(raw, off+(v.fatStart+i*v.fatLen)*v.bps)
		}
		return
	}
	t.Fatalf("%q nicht gefunden", short)
}

// TestFATResizeNative: FAT32 ohne fremde Werkzeuge anlegen, füllen, Daten nach hinten bringen, verkleinern
// (Cluster müssen umziehen), stark vergrößern (FAT wächst, Datenbereich rückt) und wieder verkleinern –
// nach jedem Schritt eigene Prüfung und alle Dateien über den unabhängigen Leser vergleichen.
func TestFATResizeNative(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "fat.img")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const off = 1 << 20 // Volume beginnt nicht bei 0
	size := int64(80 << 20)
	f.Truncate(off + size)
	if err := fsx.FormatFAT32(f, off, size, 512, "TEST", off/512); err != nil {
		t.Fatal(err)
	}
	w, err := fsx.NewFATWriter(f, off)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(3))
	if err := w.WriteFile("/FUELLER.BIN", bytes.NewReader(make([]byte, 45<<20)), 45<<20); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		p := fmt.Sprintf("/Ordner %d/Unter %d/Datei mit langem Namen %02d.bin", i%4, i%3, i)
		if err := w.Mkdir(filepath.Dir(p)); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, r.Intn(300<<10))
		r.Read(b)
		if err := w.WriteFile(p, bytes.NewReader(b), int64(len(b))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	deleteFile(t, f, off, "FUELLER BIN")
	want := fatFiles(t, f, off)
	if len(want) != 40 {
		t.Fatalf("%d Testdateien statt 40", len(want))
	}
	if err := FATCheck(f, off); err != nil {
		t.Fatal("vorher:", err)
	}
	min, err := FATMinSize(f, off)
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	logf := func(s string) { logs = append(logs, s) }
	for _, step := range []int64{min, 600 << 20, 300 << 20} {
		if off+step > size+off {
			f.Truncate(off + step)
		}
		if err := FATResize(f, off, step, logf); err != nil {
			t.Fatalf("auf %d MiB: %v", step>>20, err)
		}
		if err := FATCheck(f, off); err != nil {
			t.Fatalf("nach %d MiB: %v", step>>20, err)
		}
		sameFiles(t, want, fatFiles(t, f, off))
		v, _ := openFATVol(f, off)
		if got := v.totSec * v.bps; got > step || got < step-v.csz {
			t.Fatalf("Volume ist %d Byte statt %d", got, step)
		}
	}
	moved := 0
	for _, l := range logs {
		var n int
		if _, err := fmt.Sscanf(l, "FAT32: %d Cluster", &n); err == nil {
			moved += n
		}
	}
	if moved == 0 {
		t.Fatalf("kein Cluster umgesetzt – der Test prüft das Umsetzen nicht: %v", logs)
	}
	// zu klein wird abgelehnt, ohne etwas zu verändern
	before := sha256File(t, img)
	if err := FATResize(f, off, 20<<20, nil); err == nil {
		t.Fatal("zu kleine Größe angenommen")
	}
	if sha256File(t, img) != before {
		t.Fatal("abgelehnter Umbau hat das Image verändert")
	}
}

func sha256File(t *testing.T, p string) [32]byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

// TestFATBrokenRefused: Querverweis (zwei Dateien auf demselben Cluster) wird erkannt, nichts geschrieben.
func TestFATBrokenRefused(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "fat.img")
	f, _ := os.Create(img)
	defer f.Close()
	size := int64(40 << 20)
	f.Truncate(size)
	if err := fsx.FormatFAT32(f, 0, size, 512, "X", 0); err != nil {
		t.Fatal(err)
	}
	w, _ := fsx.NewFATWriter(f, 0)
	w.WriteFile("/A.BIN", bytes.NewReader(make([]byte, 5000)), 5000)
	w.WriteFile("/B.BIN", bytes.NewReader(make([]byte, 5000)), 5000)
	w.Close()
	v, _ := openFATVol(f, 0)
	tr, err := v.walk()
	if err != nil {
		t.Fatal(err)
	}
	// B auf den ersten Cluster von A zeigen lassen
	var sites []fsite
	for _, s := range tr.sites {
		if s.dir == tr.root && s.obj >= 0 {
			sites = append(sites, s)
		}
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].off < sites[j].off })
	a := tr.objs[sites[0].obj].chain[0]
	pos := v.clusOff(tr.objs[tr.root].chain[0]) + sites[1].off
	e := make([]byte, 32)
	f.ReadAt(e, pos)
	e[26], e[27], e[20], e[21] = byte(a), byte(a>>8), byte(a>>16), byte(a>>24)
	f.WriteAt(e, pos)
	before := sha256File(t, img)
	if err := FATResize(f, 0, 38<<20, nil); err == nil {
		t.Fatal("fehlerhaftes Dateisystem umgebaut")
	}
	if FATCheck(f, 0) == nil {
		t.Fatal("Prüfung meldet den Querverweis nicht")
	}
	if sha256File(t, img) != before {
		t.Fatal("bei Fehler wurde geschrieben")
	}
}

// TestFATHoles: Der freigegebene Platz ist gesperrt, die Dateien sind unverändert, und ein Umbau danach behält die Sperre.
func TestFATHoles(t *testing.T) {
	for _, ex := range []bool{false, true} {
		f, err := os.Create(filepath.Join(t.TempDir(), "fat.img"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		const off, size = 1 << 20, 80 << 20
		f.Truncate(off + size)
		before := map[string][32]byte{}
		if ex {
			err = fsx.FormatExFAT(f, off, size, 512, "TEST", off/512)
		} else if err = fsx.FormatFAT32(f, off, size, 512, "TEST", off/512); err == nil {
			var w *fsx.FATWriter
			if w, err = fsx.NewFATWriter(f, off); err == nil {
				r := rand.New(rand.NewSource(3))
				for i := 0; i < 30 && err == nil; i++ {
					b := make([]byte, r.Intn(900<<10))
					r.Read(b)
					err = w.WriteFile(fmt.Sprintf("/Datei %02d.bin", i), bytes.NewReader(b), int64(len(b)))
				}
				if e := w.Close(); err == nil {
					err = e
				}
			}
			before = fatFiles(t, f, off)
		}
		if err != nil {
			t.Fatal(err)
		}
		sizes := []int64{200 << 10, 64 << 10, 64 << 10}
		holes, err := FATHoles(f, off, sizes)
		if err != nil {
			t.Fatal(err)
		}
		for i, h := range holes {
			if h%(64<<10) != 0 || h < 0 || h+sizes[i] > size {
				t.Errorf("Lage %d", h)
			}
			f.WriteAt(bytes.Repeat([]byte{0xAA}, int(sizes[i])), off+h) // gehört jetzt nicht mehr dem Dateisystem
		}
		check := func(what string) {
			if err := FATCheck(f, off); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if !ex {
				sameFiles(t, before, fatFiles(t, f, off))
			}
			v, err := openFATVol(f, off)
			if err != nil {
				t.Fatal(err)
			}
			n := int64(0)
			for _, x := range v.fat[2:] {
				if x == v.bad() {
					n++
				}
			}
			if n*v.csz < 328<<10 {
				t.Fatalf("%s: nur %d Bytes gesperrt", what, n*v.csz)
			}
		}
		check("gesperrt")
		if err := FATResize(f, off, 72<<20, nil); err != nil {
			t.Fatal(err)
		}
		check("verkleinert")
	}
}
