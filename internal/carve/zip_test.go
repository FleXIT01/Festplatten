package carve

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func goZip(t *testing.T, method uint16, files map[string][]byte) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, c := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(c)
	}
	zw.Close()
	return b.Bytes()
}

// ZIP-Länge aus der Struktur – mit echten Werkzeugen erzeugte Archive (Datenbeschreibung,
// ZIP64, gespeichert, verschachtelt), dahinter Daten mit einem fremden Verzeichnis-Ende.
func TestZIPExactLength(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	rnd := func(n int) []byte { b := make([]byte, n); r.Read(b); return b }
	text := bytes.Repeat([]byte("<w:p>Hallo Welt</w:p>"), 3000)
	cases := map[string][]byte{
		"Go deflate (Datenbeschreibung)": goZip(t, zip.Deflate, map[string][]byte{"word/document.xml": text, "leer.txt": nil, "bild.bin": rnd(70000)}),
		"Go gespeichert":                 goZip(t, zip.Store, map[string][]byte{"a.txt": text, "b.bin": rnd(5000)}),
	}
	inner := goZip(t, zip.Deflate, map[string][]byte{"innen.txt": text})
	cases["verschachtelt (ZIP in ZIP, gespeichert)"] = goZip(t, zip.Store, map[string][]byte{"innen.zip": inner, "x.txt": text})
	if _, err := exec.LookPath("zip"); err == nil {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.txt"), text, 0o644)
		os.WriteFile(filepath.Join(dir, "b.bin"), rnd(90000), 0o644)
		for name, args := range map[string][]string{"zip": {"-q", "-r"}, "zip -fz (ZIP64)": {"-q", "-fz"}} {
			out := filepath.Join(dir, "out.zip")
			os.Remove(out)
			cmd := exec.Command("zip", append(args, out, "a.txt", "b.bin")...)
			cmd.Dir = dir
			if o, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", name, err, o)
			}
			cases[name], _ = os.ReadFile(out)
		}
		// Datenstrom (Größen erst hinter den Daten): zip liest von stdin
		cmd := exec.Command("sh", "-c", "cat a.txt | zip -q - -")
		cmd.Dir = dir
		if o, err := cmd.Output(); err == nil {
			cases["zip - (Datenstrom)"] = o
		}
	}
	f := findFmt("zip")
	fakeEnd := append(rnd(100000), []byte("PK\x05\x06\x00\x00\x00\x00\x01\x00\x01\x00\x10\x00\x00\x00\x20\x00\x00\x00\x00\x00")...)
	for name, z := range cases {
		buf := append(append(append([]byte{}, z...), fakeEnd...), rnd(1000)...)
		if l, _ := SafeLength(f, memX(buf), 0, f.Max); l != int64(len(z)) {
			t.Errorf("%s: Länge %d statt %d", name, l, len(z))
		}
	}
}

// Beschädigtes Archiv (Rest überschrieben): früher bis zum nächsten Verzeichnis-Ende irgendwo
// dahinter (bis 4 GiB). Jetzt endet es nach dem letzten vollständigen Eintrag.
func TestZIPDamagedStopsEarly(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	big := make([]byte, 300000)
	r.Read(big)
	z := goZip(t, zip.Deflate, map[string][]byte{"1.bin": big, "2.bin": big, "3.bin": big})
	cut := len(z) / 2
	m := testutil.NewMemDisk(512 << 20)
	r.Read(m.Data[1<<20:])
	copy(m.Data[1<<20:], z[:cut])
	copy(m.Data[400<<20:], []byte("PK\x05\x06\x00\x00\x00\x00\x01\x00\x01\x00\x10\x00\x00\x00\x20\x00\x00\x00\x00\x00"))
	d := &countDev{MemDisk: m}
	f := findFmt("zip")
	l, _ := SafeLength(f, newCacheReader(d), 1<<20, f.Max)
	if l <= 0 || l > int64(cut) {
		t.Fatalf("Länge %d (abgeschnitten bei %d)", l, cut)
	}
	if d.bytes > 8<<20 {
		t.Fatalf("%d MiB gelesen", d.bytes>>20)
	}
}
