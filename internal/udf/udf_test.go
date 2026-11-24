package udf

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func loadISO(t *testing.T) *bytes.Reader {
	f, err := os.Open("testdata/win.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	b, _ := io.ReadAll(zr)
	return bytes.NewReader(b)
}

func readAll(f *FS, e *Entry) []byte {
	b := make([]byte, e.Size)
	n, _ := f.Open(e).ReadAt(b, 0)
	return b[:n]
}

func TestGenisoimageUDF(t *testing.T) {
	r := loadISO(t)
	if !Is(r) {
		t.Fatal("UDF nicht erkannt")
	}
	f, err := Open(r)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.Files()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]*Entry{}
	for _, e := range files {
		m[e.Path] = e
	}
	var zahlen strings.Builder
	for i := 1; i <= 30000; i++ {
		zahlen.WriteString(strconv.Itoa(i) + "\n")
	}
	want := map[string]string{
		"bootmgr":             "bootmgr-dummy\n",
		"sources/install.wim": zahlen.String(),
		"Ordner mit Leerzeichen/Unterordner/Grün.txt": "äöü€ Prüfung\n",
		"efi/boot/bootx64.efi":                        string(make([]byte, 5000)),
		"leer.txt":                                    "",
	}
	for p, w := range want {
		e := m[p]
		if e == nil {
			t.Fatalf("%s fehlt (%d Einträge)", p, len(files))
		}
		if got := readAll(f, e); string(got) != w {
			t.Fatalf("%s: Inhalt falsch (%d Bytes)", p, len(got))
		}
	}
	if !m["efi/boot"].Dir || m["bootmgr"].Dir {
		t.Fatal("Ordnerkennung falsch")
	}
	// Teil-Lesen über Extent-Grenzen
	e := m["sources/install.wim"]
	b := make([]byte, 100)
	if _, err := f.Open(e).ReadAt(b, 4090); err != nil || string(b) != zahlen.String()[4090:4190] {
		t.Fatal("ReadAt mit Offset falsch")
	}
}

// Großer Test mit frisch erzeugtem ISO (mehrere Extents, viele Dateien), falls genisoimage vorhanden.
func TestManyFiles(t *testing.T) {
	if _, err := exec.LookPath("genisoimage"); err != nil {
		t.Skip("genisoimage fehlt")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	for i := 0; i < 300; i++ {
		p := filepath.Join(src, "d"+strconv.Itoa(i%7), "datei_mit_langem_namen_"+strconv.Itoa(i)+".bin")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, bytes.Repeat([]byte{byte(i)}, i*37), 0o644)
	}
	iso := filepath.Join(dir, "x.iso")
	if out, err := exec.Command("genisoimage", "-quiet", "-udf", "-o", iso, src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	fh, _ := os.Open(iso)
	defer fh.Close()
	f, err := Open(fh)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.Files()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range files {
		if e.Dir {
			continue
		}
		n++
		i, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(e.Path), "datei_mit_langem_namen_"), ".bin"))
		if !bytes.Equal(readAll(f, e), bytes.Repeat([]byte{byte(i)}, i*37)) {
			t.Fatalf("%s falsch", e.Path)
		}
	}
	if n != 300 {
		t.Fatalf("%d Dateien", n)
	}
}

func FuzzUDF(f *testing.F) {
	b, _ := io.ReadAll(func() io.Reader { fh, _ := os.Open("testdata/win.iso.gz"); zr, _ := gzip.NewReader(fh); return zr }())
	f.Add(b[256*2048:])
	f.Fuzz(func(t *testing.T, d []byte) {
		img := make([]byte, 256*2048+len(d))
		copy(img[256*2048:], d)
		copy(img, b[:min(len(b), 256*2048)])
		fs, err := Open(bytes.NewReader(img))
		if err != nil {
			return
		}
		files, _ := fs.Files()
		for _, e := range files {
			if e.Size < 1<<20 {
				readAll(fs, e)
			}
		}
	})
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
