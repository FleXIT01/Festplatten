//go:build !windows

package sysrepair

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, s string, m os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, m); err != nil {
		t.Fatal(err)
	}
}

// short kürzt große Dateien auf die Prüfsumme: Ein ganzes System passt sonst nicht in den Speicher.
func short(b []byte) string {
	if len(b) > 100 {
		return fmt.Sprintf("%x", sha256.Sum256(b))
	}
	return fmt.Sprintf("%q", b)
}

// snapshot beschreibt alles unter root außer der Sicherung.
func snapshot(t *testing.T, root string) string {
	t.Helper()
	var out []string
	filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		if "/"+rel == BackupDir {
			return filepath.SkipDir
		}
		switch {
		case i.IsDir():
			out = append(out, rel+"/")
		case i.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			out = append(out, rel+" -> "+l)
		case !i.Mode().IsRegular(): // Gerätedateien: Lesen fände oft kein Ende
			out = append(out, fmt.Sprintf("%s %v", rel, i.Mode()))
		default:
			b, _ := os.ReadFile(p)
			out = append(out, fmt.Sprintf("%s %v %s", rel, i.Mode(), short(b)))
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func testSystem(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	put(t, r+"/usr/lib/a.so", "alt", 0o644)
	put(t, r+"/usr/bin/su", "alt", 0o755|os.ModeSetuid)
	put(t, r+"/boot/vmlinuz-1", "kaputt", 0o600)
	put(t, r+"/usr/lib/modules", "Datei statt Ordner", 0o644)
	os.Symlink("usr/lib", r+"/lib")
	os.Symlink("vmlinuz-1", r+"/boot/vmlinuz")
	os.MkdirAll(r+"/var/lib", 0o755)
	return r
}

func steps(x *Txn) []func() error {
	w := func(p, s string) func() error {
		return func() error { return x.WriteFile(p, strings.NewReader(s), nil) }
	}
	return []func() error{w("/lib/a.so", "neu"), w("/usr/bin/su", "neu"), w("/boot/vmlinuz-2", "neu"),
		func() error { return x.Symlink("vmlinuz-2", "/boot/vmlinuz") }, func() error { return x.Remove("/boot/vmlinuz-1") },
		w("/lib/modules/2/k/x.ko", "neu"), func() error { return x.Link("/lib/a.so", "/usr/lib/b.so") }, w("/lib/a.so", "noch neuer")}
}

func TestTxnUndo(t *testing.T) {
	root := testSystem(t)
	before := snapshot(t, root)
	x, err := Begin(root, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range steps(x) {
		if err := f(); err != nil {
			t.Fatalf("Schritt %d: %v", i, err)
		}
	}
	if b, _ := os.ReadFile(root + "/usr/lib/a.so"); string(b) != "noch neuer" {
		t.Errorf("a.so: %q", b)
	}
	if b, _ := os.ReadFile(root + "/usr/lib/modules/2/k/x.ko"); string(b) != "neu" {
		t.Errorf("x.ko: %q", b)
	}
	if l, _ := os.Readlink(root + "/lib"); l != "usr/lib" {
		t.Errorf("Ordner-Verknüpfung /lib ersetzt: %q", l)
	}
	x.Close()
	if _, err := Undo(root, x.Dir, ""); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, root); after != before {
		t.Errorf("nach dem Zurücknehmen\n%s\nvorher\n%s", after, before)
	}
}

// TestTxnCutAnywhere: Auch wenn die Reparatur nach einem beliebigen Schritt oder mitten in einer Notiz abbricht und das
// Zurücknehmen selbst einmal unterbrochen wird, kommt der alte Stand genau zurück.
func TestTxnCutAnywhere(t *testing.T) {
	for n := 0; n <= 8; n++ {
		for _, half := range []bool{false, true} {
			root := testSystem(t)
			before := snapshot(t, root)
			x, err := Begin(root, time.Unix(0, 0))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range steps(x)[:n] {
				if err := f(); err != nil {
					t.Fatal(err)
				}
			}
			log := x.Dir + "/aenderungen"
			if half {
				x.log.WriteString(`{"path":"/usr/l`)
			}
			x.log.Close()
			// erster Versuch bricht ab: eine Sicherung fehlt vorübergehend
			if _, err := os.Lstat(x.Dir + "/1"); err == nil {
				os.Rename(x.Dir+"/1", x.Dir+"/weg")
				if _, err := Undo(root, x.Dir, ""); err == nil {
					t.Fatal("fehlende Sicherung nicht bemerkt")
				}
				os.Rename(x.Dir+"/weg", x.Dir+"/1")
			}
			if _, err := os.Stat(log); err != nil {
				t.Fatal("Notizen nach abgebrochenem Zurücknehmen weg")
			}
			if _, err := Undo(root, x.Dir, ""); err != nil {
				t.Fatalf("nach %d Schritten: %v", n, err)
			}
			if after := snapshot(t, root); after != before {
				t.Errorf("nach %d Schritten (%v)\n%s\nvorher\n%s", n, half, after, before)
			}
		}
	}
}

// TestTxnFailedWrite: Reißt der Download mitten in einer Datei ab, bleibt die alte unverändert.
func TestTxnFailedWrite(t *testing.T) {
	root := testSystem(t)
	before := snapshot(t, root)
	x, err := Begin(root, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := x.WriteFile("/usr/lib/a.so", &cutReader{}, nil); err == nil {
		t.Fatal("abgerissene Quelle nicht bemerkt")
	}
	if after := snapshot(t, root); after != before {
		t.Errorf("%s\nvorher\n%s", after, before)
	}
	x.Close()
	if _, err := os.Stat(x.Dir); err == nil {
		t.Error("leere Sicherung bleibt liegen")
	}
}

type cutReader struct{ n int }

func (c *cutReader) Read(p []byte) (int, error) {
	if c.n++; c.n > 3 {
		return 0, fmt.Errorf("abgerissen")
	}
	return copy(p, "halb"), nil
}
