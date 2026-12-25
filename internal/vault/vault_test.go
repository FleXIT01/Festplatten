package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/fde"
)

func init() {
	SetFastKDF(&fde.CreateOptions{Time: 1, Memory: 8 << 10, CPUs: 1, PBKDF2: 1000})
}

func TestVaultRoundtrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(filepath.Join(src, "unterordner"), 0o755)
	os.WriteFile(filepath.Join(src, "brief.txt"), []byte("Vertraulich ÄÖÜ"), 0o644)
	os.WriteFile(filepath.Join(src, "unterordner", "zahlen.csv"), []byte("1,2,3\n"), 0o644)
	vault := filepath.Join(dir, "tresor.luks")
	if err := Create(vault, src, []byte("Tresor-Kennwort"), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	n, hidden, err := Open(vault, []byte("Tresor-Kennwort"), out, nil)
	if err != nil || hidden || n != 2 {
		t.Fatalf("Open: %v hidden=%v n=%d", err, hidden, n)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "brief.txt")); string(b) != "Vertraulich ÄÖÜ" {
		t.Fatalf("Inhalt falsch: %q", b)
	}
	if _, _, err := Open(vault, []byte("falsch"), t.TempDir(), nil); err == nil {
		t.Fatal("falsches Kennwort öffnete den Tresor")
	}
}

func TestVaultHidden(t *testing.T) {
	dir := t.TempDir()
	vis := filepath.Join(dir, "vis")
	hid := filepath.Join(dir, "hid")
	os.MkdirAll(vis, 0o755)
	os.MkdirAll(hid, 0o755)
	os.WriteFile(filepath.Join(vis, "harmlos.txt"), []byte("Urlaubsfotos-Liste"), 0o644)
	os.WriteFile(filepath.Join(hid, "geheim.txt"), []byte("DIE WAHREN DATEN"), 0o644)
	vault := filepath.Join(dir, "t.luks")
	if err := Create(vault, vis, []byte("offen123"), hid, []byte("versteckt456"), nil); err != nil {
		t.Fatal(err)
	}
	// offenes Kennwort → harmlose Daten
	out1 := filepath.Join(dir, "o1")
	_, hidden, err := Open(vault, []byte("offen123"), out1, nil)
	if err != nil || hidden {
		t.Fatalf("offen: %v hidden=%v", err, hidden)
	}
	if _, err := os.Stat(filepath.Join(out1, "harmlos.txt")); err != nil {
		t.Fatal("harmlose Datei fehlt")
	}
	// verstecktes Kennwort → geheime Daten
	out2 := filepath.Join(dir, "o2")
	_, hidden, err = Open(vault, []byte("versteckt456"), out2, nil)
	if err != nil || !hidden {
		t.Fatalf("versteckt: %v hidden=%v", err, hidden)
	}
	if b, _ := os.ReadFile(filepath.Join(out2, "geheim.txt")); string(b) != "DIE WAHREN DATEN" {
		t.Fatalf("geheime Daten falsch: %q", b)
	}
}

// Abbruch an jeder Stelle: kein halber Tresor, keine Zwischendatei, und ein vorhandener bleibt, wie er war.
func TestVaultStop(t *testing.T) {
	dir := t.TempDir()
	src, path := filepath.Join(dir, "src"), filepath.Join(dir, "t.luks")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(src, n), bytes.Repeat([]byte(n), 3<<20), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	after := func(n int) func() bool { return func() bool { n--; return n < 0 } }
	if err := os.WriteFile(path, []byte("alter Tresor"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := 0
	for ; ; n++ {
		err := Create(path, src, []byte("sichtbar"), src, []byte("verborgen"), after(n))
		if es, _ := os.ReadDir(dir); len(es) != 2 {
			t.Fatalf("Abbruch nach %d: übrig %v", n, es)
		}
		if err == nil {
			break
		}
		if b, _ := os.ReadFile(path); !errors.Is(err, ErrStopped) || string(b) != "alter Tresor" {
			t.Fatalf("Abbruch nach %d: %v, Tresor %d Bytes", n, err, len(b))
		}
	}
	if n < 20 {
		t.Errorf("nur %d Abbruchstellen", n)
	}
	for n = 0; ; n++ {
		dest := filepath.Join(t.TempDir(), "ziel")
		got, _, err := Open(path, []byte("verborgen"), dest, after(n))
		es, _ := os.ReadDir(dest)
		if len(es) != got {
			t.Fatalf("Abbruch nach %d: %d Dateien, gemeldet %d", n, len(es), got)
		}
		for _, e := range es {
			if fi, _ := e.Info(); fi.Size() != 3<<20 {
				t.Fatalf("Abbruch nach %d: %s ist halb (%d)", n, e.Name(), fi.Size())
			}
		}
		if err == nil {
			break
		}
	}
	if n < 5 {
		t.Errorf("nur %d Abbruchstellen beim Öffnen", n)
	}
}

// Entsteht der Tresor im gepackten Ordner, darf er sich nicht selbst einpacken.
func TestVaultInsideFolder(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hallo"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(src, "t.luks")
	if err := Create(path, src, []byte("kennwort"), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if n, _, err := Open(path, []byte("kennwort"), dest, nil); err != nil || n != 1 {
		t.Fatalf("%d Dateien, %v", n, err)
	}
}
