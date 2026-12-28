package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	for _, s := range []string{"eins", "", "zwei und mehr"} {
		if err := Write(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(p); string(b) != s {
			t.Fatalf("%q statt %q", b, s)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(p, 0o640); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link")
		if err := os.Symlink(p, link); err != nil {
			t.Fatal(err)
		}
		if err := Write(link, []byte("drei"), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := os.Lstat(link)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Error("Verknüpfung ersetzt")
		}
		if st, _ = os.Stat(p); st.Mode().Perm() != 0o640 {
			t.Errorf("Rechte %v", st.Mode())
		}
		_ = os.Remove(link)
	}
	if err := Write(filepath.Join(dir, "gibtsnicht", "x"), nil, 0o600); err == nil {
		t.Error("fehlender Ordner nicht gemeldet")
	}
	leftovers(t, dir, 1)
}

func TestWriteParallel(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		b := make([]byte, 5000)
		for j := range b {
			b[j] = byte('a' + i)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 10; k++ {
				if err := Write(p, b, 0o600); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	b, err := os.ReadFile(p)
	if err != nil || len(b) != 5000 {
		t.Fatal(len(b), err)
	}
	for _, c := range b {
		if c != b[0] {
			t.Fatal("Inhalte vermischt")
		}
	}
	leftovers(t, dir, 1)
}

func leftovers(t *testing.T, dir string, want int) {
	t.Helper()
	if l, _ := os.ReadDir(dir); len(l) != want {
		t.Errorf("übrig: %v", l)
	}
}

// WriteNew legt nur neue Dateien an – auch dort, wo es keine festen Verknüpfungen gibt (FAT, exFAT).
func TestWriteNew(t *testing.T) {
	defer func(f func(string, string) error) { link = f }(link)
	for name, l := range map[string]func(string, string) error{
		"mit Verknüpfung":  os.Link,
		"ohne Verknüpfung": func(string, string) error { return errors.New("operation not permitted") },
	} {
		link = l
		dir := t.TempDir()
		p := filepath.Join(dir, "a.pdf")
		if err := WriteNew(p, []byte("eins"), 0o600); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := WriteNew(p, []byte("zwei"), 0o600); !errors.Is(err, os.ErrExist) {
			t.Errorf("%s: %v", name, err)
		}
		b, err := os.ReadFile(p)
		if e, _ := os.ReadDir(dir); err != nil || string(b) != "eins" || len(e) != 1 {
			t.Errorf("%s: %q %v, Dateien: %d", name, b, err, len(e))
		}
		if err := WriteNew(filepath.Join(dir, "fehlt", "a.pdf"), []byte("x"), 0o600); err == nil {
			t.Errorf("%s: Ordner fehlt, trotzdem gelungen", name)
		}
	}
}

// Ein Fehler beim Schreiben nennt das Ziel, nicht den Zwischennamen.
func TestFehlerNenntDasZiel(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bericht.txt")
	err := Stream(p, 0o644, func(f *os.File) error {
		f.Close()
		_, err := f.Write([]byte("x"))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "bericht.txt") || strings.Contains(err.Error(), TempPrefix) {
		t.Fatal(err)
	}
}

// Fehlt der Ordner, nennt die Meldung das Ziel und nicht den vorläufigen Namen.
func TestFehlenderOrdnerNenntDasZiel(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fehlt", "liste.csv")
	for name, err := range map[string]error{
		"Write":    Write(p, []byte("x"), 0o644),
		"WriteNew": WriteNew(p, []byte("x"), 0o644),
	} {
		if err == nil || !strings.Contains(err.Error(), "liste.csv:") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Ist ein Stapel voll, bekommen seine Dateien schon unterwegs ihren Namen; der Rest beim Warten.
func TestNachlaufStapel(t *testing.T) {
	d, n := t.TempDir(), NewNachlauf()
	for i := 0; i < batch+3; i++ {
		if err := n.Write(filepath.Join(d, fmt.Sprint(i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	names := func() (fertig, unfertig int) {
		e, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range e {
			if strings.HasPrefix(x.Name(), TempPrefix) {
				unfertig++
			} else {
				fertig++
			}
		}
		return
	}
	if f, u := names(); f != batch || u != 3 || n.Taken(filepath.Join(d, "0")) || !n.Taken(filepath.Join(d, fmt.Sprint(batch))) {
		t.Fatalf("unterwegs: %d fertig, %d unfertig", f, u)
	}
	if bad := n.Wait(); len(bad) != 0 {
		t.Fatal(bad)
	}
	if f, u := names(); f != batch+3 || u != 0 {
		t.Fatalf("danach: %d fertig, %d unfertig", f, u)
	}
}

// Fortsetzen nach einem Absturz: Die halbe Datei von vorher wird neu geschrieben und bleibt nicht daneben liegen.
func TestStreamFestRaeumtDenRestAuf(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f000000001.png")
	if err := os.WriteFile(filepath.Join(dir, TempPrefix+"f000000001.png"), []byte("halb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StreamFest(path, 0o644, func(f *os.File) error { _, err := f.Write([]byte("ganz")); return err }); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if list, _ := os.ReadDir(dir); err != nil || string(b) != "ganz" || len(list) != 1 {
		t.Errorf("Inhalt %q, %v, %d Einträge", b, err, len(list))
	}
}
