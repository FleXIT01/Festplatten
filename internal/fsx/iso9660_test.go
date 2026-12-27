package fsx

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// isoBaum legt Testdateien an: Name → Inhalt ("/" trennt Ordner).
func isoBaum(t *testing.T, dateien map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, inhalt := range dateien {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, inhalt, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// isoBild erzeugt mit xorriso ein Abbild des Ordners.
func isoBild(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	testutil.Need(t, "xorriso")
	iso := filepath.Join(t.TempDir(), "t.iso")
	a := append(append([]string{"-as", "mkisofs", "-quiet", "-o", iso}, args...), dir)
	if out, err := exec.Command("xorriso", a...).CombinedOutput(); err != nil {
		t.Fatalf("xorriso: %v\n%s", err, out)
	}
	b, err := os.ReadFile(iso)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// isoLesen öffnet das Abbild und holt jede Datei: Pfad → Inhalt.
func isoLesen(t *testing.T, img []byte) map[string][]byte {
	t.Helper()
	l, err := OpenAny(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	if l.Kind() != "ISO9660" {
		t.Fatalf("Art: %s", l.Kind())
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]byte{}
	for _, f := range files {
		if f.Dir {
			continue
		}
		var b bytes.Buffer
		if err := l.(Recoverer).Recover(f, &b); err != nil {
			t.Fatalf("%s: %v", f.Path, err)
		}
		if int64(b.Len()) != f.Size {
			t.Fatalf("%s: %d statt %d Bytes", f.Path, b.Len(), f.Size)
		}
		got[strings.TrimPrefix(f.Path, "/")] = b.Bytes()
	}
	return got
}

func muster(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

func isoVergleich(t *testing.T, want, got map[string][]byte) {
	t.Helper()
	for name, inhalt := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s fehlt", name)
		} else if !bytes.Equal(g, inhalt) {
			t.Errorf("%s: Inhalt anders (%d statt %d Bytes)", name, len(g), len(inhalt))
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("zu viel: %s", name)
		}
	}
}

func TestISO9660Grundform(t *testing.T) {
	want := map[string][]byte{"A.TXT": []byte("hallo"), "LEER.DAT": {}, "GROSS.BIN": muster(300001), "OHNE": []byte("x"),
		"EINS/ZWEI/DREI/TIEF.TXT": []byte("tief")}
	for i := 0; i < 120; i++ { // Verzeichnis über mehrere Sektoren
		want["VIELE/DATEI"+string(rune('A'+i/26))+string(rune('A'+i%26))+".TXT"] = muster(i)
	}
	isoVergleich(t, want, isoLesen(t, isoBild(t, isoBaum(t, want))))
}

// isoDefekt liefert für einen Bereich Lesefehler.
type isoDefekt struct {
	r        ReaderAt
	von, bis int64
}

func (d isoDefekt) ReadAt(p []byte, off int64) (int, error) {
	if off < d.bis && off+int64(len(p)) > d.von {
		n := 0
		if off < d.von {
			n, _ = d.r.ReadAt(p[:d.von-off], off)
		}
		return n, errors.New("Lesefehler")
	}
	return d.r.ReadAt(p, off)
}

// Unlesbare Ordner werden genannt, unlesbare Stellen in Dateien als Lücke gemeldet.
func TestISO9660Unlesbar(t *testing.T) {
	want := map[string][]byte{"A.BIN": muster(10000), "ORDNER/B.TXT": []byte("b")}
	img := isoBild(t, isoBaum(t, want))
	f, err := OpenISO9660(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	var ordner, datei *FileEntry
	files, err := f.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range files {
		switch e.Path {
		case "/ORDNER":
			ordner = e
		case "/A.BIN":
			datei = e
		}
	}
	at := int64(ordner.ID) * isoSector
	f, _ = OpenISO9660(isoDefekt{bytes.NewReader(img), at, at + isoSector}, 0)
	files, err = f.List(false, nil)
	if err != nil || len(files) != 2 || len(f.Unlesbar) != 1 || f.Unlesbar[0] != "/ORDNER" {
		t.Fatalf("unlesbarer Ordner: %d Einträge, %q, %v", len(files), f.Unlesbar, err)
	}
	at = int64(datei.ID)*isoSector + 4096
	f, _ = OpenISO9660(isoDefekt{bytes.NewReader(img), at, at + 100}, 0)
	var b bytes.Buffer
	var gap *GapError
	if err := f.Recover(datei, &b); !errors.As(err, &gap) || gap.Missing == 0 || gap.Missing > 4096 || b.Len() != 10000 {
		t.Fatalf("Lücke: %v, %d Bytes", err, b.Len())
	}
}

// Beschädigte Abbilder dürfen weder abstürzen noch hängen.
func FuzzISO9660(f *testing.F) {
	img := make([]byte, 22*isoSector)
	pvd := img[16*isoSector:]
	copy(pvd, "\x01CD001\x01")
	pvd[129] = 8 // Blockgröße 2048
	rec := func(name string, lba, size int, flags byte) []byte {
		r := make([]byte, 33+len(name)+(len(name)+1)%2)
		r[0], r[25], r[32] = byte(len(r)), flags, byte(len(name))
		r[2], r[10], r[11] = byte(lba), byte(size), byte(size>>8)
		copy(r[33:], name)
		return r
	}
	copy(pvd[156:], rec("\x00", 18, isoSector, 2))
	copy(img[18*isoSector:], append(append(rec("\x00", 18, isoSector, 2), rec("A.TXT;1", 20, 5, 0)...), rec("D", 19, isoSector, 2)...))
	copy(img[19*isoSector:], rec("SCHLEIFE", 18, isoSector, 2))
	f.Add(img)
	f.Fuzz(func(t *testing.T, b []byte) {
		fs, err := OpenISO9660(bytes.NewReader(b), 0)
		if err != nil {
			return
		}
		files, err := fs.List(false, nil)
		if err != nil {
			return
		}
		for i, e := range files {
			if i < 20 && !e.Dir && e.Size < 1<<20 {
				fs.Recover(e, io.Discard)
			}
		}
	})
}
