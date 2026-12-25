package zipaes

import (
	"archive/zip"
	"bytes"
	"errors"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func tree(t *testing.T) (dir string, want map[string][]byte) {
	dir = filepath.Join(t.TempDir(), "Belege Österreich")
	big := make([]byte, 3<<20+17)
	rand.New(rand.NewSource(1)).Read(big)
	want = map[string][]byte{"a.txt": []byte("Hallo"), "leer.bin": {}, "Unter/groß.bin": big, "Unter/text.txt": bytes.Repeat([]byte("abc "), 50000)}
	for n, b := range want {
		p := filepath.Join(dir, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(dir, "leerer Ordner"), 0o755)
	return
}

func check(t *testing.T, root string, want map[string][]byte) {
	t.Helper()
	for n, b := range want {
		if got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(n))); err != nil || !bytes.Equal(got, b) {
			t.Errorf("%s: %d Bytes, %v", n, len(got), err)
		}
	}
	if fi, err := os.Stat(filepath.Join(root, "leerer Ordner")); err != nil || !fi.IsDir() {
		t.Error("leerer Ordner fehlt")
	}
}

const pass = "Geheim-Wort 1" // nur ASCII: 7-Zip legt ZIP-Dateien mit Umlaut-Kennwort gar nicht an

func TestRoundtrip(t *testing.T) {
	dir, want := tree(t)
	out := filepath.Join(dir, "in-sich-selbst.zip") // liegt im gepackten Ordner
	for i := 0; i < 2; i++ {                        // zweites Mal: alte Fassung nicht mit einpacken
		n, err := Create(out, []string{dir}, []byte(pass), Options{})
		if err != nil || n != len(want) {
			t.Fatal(n, err)
		}
	}
	if !Encrypted(out) {
		t.Error("nicht als verschlüsselt erkannt")
	}
	raw, _ := os.ReadFile(out)
	if bytes.Contains(raw, []byte("Hallo")) || bytes.Contains(raw, []byte("abc abc")) {
		t.Fatal("Klartext in der ZIP-Datei")
	}
	to := t.TempDir()
	if n, err := Extract(out, to, []byte(pass), Options{}); err != nil || n != len(want) {
		t.Fatal(n, err)
	}
	check(t, filepath.Join(to, "Belege Österreich"), want)
	if _, err := Extract(out, to, []byte(pass), Options{}); !errors.Is(err, os.ErrExist) {
		t.Errorf("vorhandene Datei überschrieben: %v", err)
	}
	if _, err := Extract(out, t.TempDir(), []byte("falsch!!"), Options{}); !errors.Is(err, ErrPassword) {
		t.Errorf("falsches Kennwort: %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".fpt-zip-*"))
	if len(left) > 0 {
		t.Errorf("Reste: %v", left)
	}
	// ein gekipptes Bit in den Daten fällt auf
	r, _ := zip.OpenReader(out)
	off, _ := r.File[len(r.File)-1].DataOffset()
	r.Close()
	raw[off+30] ^= 1
	bad := filepath.Join(t.TempDir(), "kaputt.zip")
	os.WriteFile(bad, raw, 0o644)
	if _, err := Extract(bad, t.TempDir(), []byte(pass), Options{}); err == nil {
		t.Error("Veränderung nicht bemerkt")
	}
}

// Gegenprobe mit 7-Zip in beide Richtungen.
func Test7Zip(t *testing.T) {
	testutil.Need(t, "7z")
	const z = "7z"
	dir, want := tree(t)
	out := filepath.Join(t.TempDir(), "a.zip")
	if _, err := Create(out, []string{dir}, []byte(pass), Options{}); err != nil {
		t.Fatal(err)
	}
	to := t.TempDir()
	if b, err := exec.Command(z, "x", "-y", "-p"+pass, "-o"+to, out).CombinedOutput(); err != nil {
		t.Fatalf("7z: %v\n%s", err, b)
	}
	check(t, filepath.Join(to, filepath.Base(dir)), want)
	if b, err := exec.Command(z, "t", "-pfalsch", out).CombinedOutput(); err == nil {
		t.Errorf("7z nimmt falsches Kennwort:\n%s", b)
	}
	for _, m := range []string{"AES128", "AES192", "AES256"} {
		theirs := filepath.Join(t.TempDir(), m+".zip")
		if b, err := exec.Command(z, "a", "-tzip", "-mem="+m, "-p"+pass, theirs, dir).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		to := t.TempDir()
		if _, err := Extract(theirs, to, []byte(pass), Options{}); err != nil {
			t.Fatal(m, err)
		}
		check(t, filepath.Join(to, filepath.Base(dir)), want)
	}
}

func TestExtractUnsafe(t *testing.T) {
	for _, n := range []string{"../raus.txt", "/abs.txt", `..\raus.txt`, "a/../../raus.txt"} {
		p := filepath.Join(t.TempDir(), "x.zip")
		f, _ := os.Create(p)
		zw := zip.NewWriter(f)
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
		zw.Close()
		f.Close()
		root := t.TempDir()
		to := filepath.Join(root, "ziel")
		if _, err := Extract(p, to, nil, Options{}); err == nil {
			t.Errorf("%q angenommen", n)
		}
		if l, _ := os.ReadDir(root); len(l) > 1 {
			t.Errorf("%q: außerhalb geschrieben", n)
		}
	}
}

// Archive aus Windows: Umlaute in DOS-Kodierung ohne Kennzeichen, von Linux/macOS UTF-8 ohne Kennzeichen.
func TestExtractDOSNames(t *testing.T) {
	if len(cp850) != 128 {
		t.Fatal(len(cp850))
	}
	p := filepath.Join(t.TempDir(), "x.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for _, n := range []string{"Belege \x99sterreich/gro\xe1.txt", "\x84\x94\x81\x8e\x9a.txt", "schön.txt"} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, NonUTF8: true})
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("x"))
	}
	zw.Close()
	f.Close()
	to := t.TempDir()
	if n, err := Extract(p, to, nil, Options{}); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	for _, n := range []string{"Belege Österreich/groß.txt", "äöüÄÜ.txt", "schön.txt"} {
		if _, err := os.Stat(filepath.Join(to, filepath.FromSlash(n))); err != nil {
			t.Error(err)
		}
	}
}
