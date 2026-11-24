package fsx

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"strings"
	"testing"
)

type memR []byte

func (m memR) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, io.EOF
	}
	n := copy(p, m[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func loadImg(t testing.TB, name string) []byte {
	f, err := os.Open("testdata/" + name + ".img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var images = []string{"fat12", "fat16", "ntfs", "ex", "e4", "xfs", "hfs"}

func TestDetectAll(t *testing.T) {
	want := map[string]string{"fat12": "FAT12", "fat16": "FAT16", "ntfs": "NTFS", "ex": "exFAT", "e4": "ext4", "xfs": "XFS"}
	for _, n := range images {
		if want[n] == "" {
			continue
		}
		inf := Detect(memR(loadImg(t, n)), 0)
		if inf == nil || inf.Type != want[n] {
			t.Errorf("%s: erkannt %+v", n, inf)
		}
	}
}

func TestUndeleteFAT(t *testing.T) {
	bbin, _ := os.ReadFile("testdata/b.bin")
	for _, n := range []string{"fat12", "fat16"} {
		img := loadImg(t, n)
		fs, err := OpenAny(memR(img), 0)
		if err != nil {
			t.Fatal(err)
		}
		files, err := fs.List(true, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range files {
			if f.Name == "langer_dateiname.bin" && strings.HasPrefix(f.Path, "/Ordner/") {
				var buf bytes.Buffer
				if err := f.fs.Recover(f, &buf); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(buf.Bytes(), bbin) {
					t.Fatalf("%s: Inhalt falsch", n)
				}
				found = true
			}
		}
		if !found {
			t.Errorf("%s: gelöschte Datei nicht gefunden (%d Einträge)", n, len(files))
		}
	}
}

func TestNTFSList(t *testing.T) {
	bbin, _ := os.ReadFile("testdata/b.bin")
	img := loadImg(t, "ntfs")
	fs, err := OpenNTFS(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "/gross.bin" {
			var buf bytes.Buffer
			fs.Recover(f, &buf)
			if !bytes.Equal(buf.Bytes(), bbin) {
				t.Fatal("Inhalt falsch")
			}
			return
		}
	}
	t.Fatal("/gross.bin fehlt")
}

// FuzzFilesystems verändert echte Dateisystem-Images zufällig und prüft,
// dass weder Erkennung noch Auflisten oder Wiederherstellen abstürzen oder hängen.
func FuzzFilesystems(f *testing.F) {
	var bases [][]byte
	for _, n := range images {
		b := loadImg(f, n)
		if len(b) > 32<<20 {
			continue // große Images (XFS) nur im Funktionstest
		}
		bases = append(bases, b)
		i := len(bases) - 1
		f.Add(uint8(i), uint32(0), []byte{0})
		f.Add(uint8(i), uint32(512), []byte{0xff, 0xff, 0xff, 0xff})
	}
	f.Fuzz(func(t *testing.T, which uint8, off uint32, patch []byte) {
		base := bases[int(which)%len(bases)]
		img := make([]byte, len(base))
		copy(img, base)
		// Patches bevorzugt in die Metadaten am Anfang (erste 256 KiB)
		o := int(off) % 262144
		if o < len(img) {
			copy(img[o:], patch)
		}
		r := memR(img)
		// HFS+ im ISO liegt bei 64 KiB; zusätzlich den Katalogbereich verändern
		for _, base := range []int64{0, 65536} {
			if fs, err := OpenAny(r, base); err == nil {
				files, _ := fs.List(false, nil)
				for i, fe := range files {
					if i > 20 {
						break
					}
					_ = fe.fs.Recover(fe, io.Discard)
				}
			}
		}
		Detect(r, 0)
		ParseBoot(img[:512])
		ParseExtAt(img[1024:])
		fs, err := OpenAny(r, 0)
		if err != nil {
			return
		}
		files, err := fs.List(false, nil)
		if err != nil {
			return
		}
		for i, fe := range files {
			if i > 50 {
				break
			}
			_ = fe.fs.Recover(fe, io.Discard)
		}
	})
}
