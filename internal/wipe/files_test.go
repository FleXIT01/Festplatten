package wipe

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Der Inhalt muss wirklich überschrieben sein, nicht nur der Name weg: Ein zweiter Name (Hardlink)
// zeigt nach dem Schreddern auf dieselben Blöcke.
func TestShredFile(t *testing.T) {
	m, _ := Get("zero")
	secret := bytes.Repeat([]byte("GEHEIM! "), 1250) // 10000 Byte, nicht auf Clustergrenze
	dir := t.TempDir()
	for _, keep := range []bool{false, true} {
		p, other := filepath.Join(dir, "brief.txt"), filepath.Join(dir, "zweitname")
		if err := os.WriteFile(p, secret, 0o444); err != nil { // schreibgeschützt
			t.Fatal(err)
		}
		if err := os.Link(p, other); err != nil {
			t.Skipf("keine Hardlinks: %v", err)
		}
		if keep { // nur überschreiben, Datei behalten
			if r := ShredFile(p, m, true, true, nil); r.Error != "" || r.Size != 10000 {
				t.Fatalf("%+v", r)
			}
			if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, make([]byte, 10000)) {
				t.Errorf("behaltene Datei: %d Byte statt 10000 Nullen, %v", len(b), err)
			}
			continue
		}
		if r := ShredFile(p, m, true, false, nil); r.Error != "" || r.Size != 10000 {
			t.Fatalf("%+v", r)
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Error("Datei noch da")
		}
		if b, _ := os.ReadFile(other); bytes.Contains(b, []byte("GEHEIM")) {
			t.Error("Inhalt nicht überschrieben")
		}
		os.Remove(other)
	}
	if r := ShredFile(dir, m, false, false, nil); r.Error == "" {
		t.Error("Ordner als Datei geschreddert")
	}
	if r := ShredFile(filepath.Join(dir, "fehlt"), m, false, false, nil); r.Error == "" {
		t.Error("fehlende Datei ohne Fehler")
	}
}

func TestShredTree(t *testing.T) {
	m, _ := Get("zero")
	base := t.TempDir()
	root, out := filepath.Join(base, "weg"), filepath.Join(base, "bleibt.txt")
	os.MkdirAll(filepath.Join(root, "a", "b"), 0o755)
	os.WriteFile(out, []byte("wichtig"), 0o644)
	for _, f := range []string{"1.txt", "a/2.txt", "a/b/3.txt", "a/b/leer"} {
		b := []byte("Inhalt " + f)
		if f == "a/b/leer" {
			b = nil
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	links := 0
	if runtime.GOOS != "windows" { // Verknüpfungen nach außen: nur der Link verschwindet
		os.Symlink(out, filepath.Join(root, "link"))
		os.Symlink(base, filepath.Join(root, "ordnerlink"))
		links = 2
	}
	var log []FileResult
	ok, fail := ShredTree([]string{root, filepath.Join(base, "fehlt")}, m, true, nil, func(r FileResult) { log = append(log, r) })
	if ok != 4+links || fail != 1 || len(log) != ok+fail {
		t.Errorf("ok %d, fehlgeschlagen %d, gemeldet %d: %+v", ok, fail, len(log), log)
	}
	if es, _ := os.ReadDir(base); len(es) != 1 || es[0].Name() != "bleibt.txt" {
		t.Errorf("übrig: %v", es)
	}
	if b, _ := os.ReadFile(out); string(b) != "wichtig" {
		t.Error("Datei außerhalb verändert")
	}
}
