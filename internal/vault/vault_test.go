package vault

import (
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
	if err := Create(vault, src, []byte("Tresor-Kennwort"), "", nil); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	n, hidden, err := Open(vault, []byte("Tresor-Kennwort"), out)
	if err != nil || hidden || n != 2 {
		t.Fatalf("Open: %v hidden=%v n=%d", err, hidden, n)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "brief.txt")); string(b) != "Vertraulich ÄÖÜ" {
		t.Fatalf("Inhalt falsch: %q", b)
	}
	if _, _, err := Open(vault, []byte("falsch"), t.TempDir()); err == nil {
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
	if err := Create(vault, vis, []byte("offen123"), hid, []byte("versteckt456")); err != nil {
		t.Fatal(err)
	}
	// offenes Kennwort → harmlose Daten
	out1 := filepath.Join(dir, "o1")
	_, hidden, err := Open(vault, []byte("offen123"), out1)
	if err != nil || hidden {
		t.Fatalf("offen: %v hidden=%v", err, hidden)
	}
	if _, err := os.Stat(filepath.Join(out1, "harmlos.txt")); err != nil {
		t.Fatal("harmlose Datei fehlt")
	}
	// verstecktes Kennwort → geheime Daten
	out2 := filepath.Join(dir, "o2")
	_, hidden, err = Open(vault, []byte("versteckt456"), out2)
	if err != nil || !hidden {
		t.Fatalf("versteckt: %v hidden=%v", err, hidden)
	}
	if b, _ := os.ReadFile(filepath.Join(out2, "geheim.txt")); string(b) != "DIE WAHREN DATEN" {
		t.Fatalf("geheime Daten falsch: %q", b)
	}
}
