package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// gesperrt nimmt der Datei oder dem Ordner die Rechte. Als root und unter Windows wirkt das nicht: dann überspringen.
func gesperrt(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("Dateirechte wirken hier nicht – als normaler Benutzer laufen lassen")
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
}

// fotos legt Dateien an (Name → Inhalt) mit festem Dateidatum 15.07.2021.
func fotos(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	wann := time.Date(2021, 7, 15, 12, 0, 0, 0, time.Local)
	for name, inhalt := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(inhalt), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, wann, wann); err != nil {
			t.Fatal(err)
		}
	}
}

func gibt(p string) bool { _, err := os.Stat(p); return err == nil }

// fehler verlangt Exit ≠ 0, keinen Haken und dass jeder der Teile in der Ausgabe steht.
func fehler(t *testing.T, teile []string, args ...string) {
	t.Helper()
	code, out := runFpt(t, args...)
	if code == 0 || strings.Contains(out, "✔") {
		t.Fatalf("erwartet Fehler ohne Haken, Exit %d\n%s", code, out)
	}
	for _, s := range teile {
		if !strings.Contains(out, s) {
			t.Fatalf("%q fehlt in der Ausgabe\n%s", s, out)
		}
	}
}

func TestFotosGesperrterOrdner(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "eins", "sub/d.jpg": "vier", "z.jpg": "letzte"})
	gesperrt(t, filepath.Join(src, "sub"), 0)
	fehler(t, []string{filepath.Join(src, "sub")}, "photos", "sort", src, dst)
	if !gibt(filepath.Join(dst, "2021", "07", "z.jpg")) {
		t.Fatal("Foto nach dem gesperrten Ordner fehlt")
	}
}

func TestFotosGesperrtesFoto(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "eins", "b.jpg": "zwei", "c.jpg": "drei"})
	gesperrt(t, filepath.Join(src, "b.jpg"), 0)
	fehler(t, []string{filepath.Join(src, "b.jpg")}, "photos", "sort", src, dst)
	if !gibt(filepath.Join(dst, "2021", "07", "c.jpg")) {
		t.Fatal("Foto nach dem gesperrten Foto fehlt")
	}
}

// Ziel gesperrt: sofort aufhören (früher hing fpt hier endlos), bei --move bleiben alle Originale.
func TestFotosZielGesperrt(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"ohne Zugriff": 0, "nur lesen": 0o555} {
		t.Run(name, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			fotos(t, src, map[string]string{"a.jpg": "eins", "b.jpg": "zwei"})
			monat := filepath.Join(dst, "2021", "07")
			if err := os.MkdirAll(monat, 0o755); err != nil {
				t.Fatal(err)
			}
			gesperrt(t, monat, mode)
			fehler(t, nil, "photos", "sort", src, dst, "--move")
			if !gibt(filepath.Join(src, "a.jpg")) || !gibt(filepath.Join(src, "b.jpg")) {
				t.Fatal("Original weg, obwohl nichts gespeichert wurde")
			}
		})
	}
}

func TestFotosOriginalNichtLoeschbar(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "eins"})
	gesperrt(t, src, 0o555)
	fehler(t, []string{filepath.Join(src, "a.jpg")}, "photos", "sort", src, dst, "--move")
	if !gibt(filepath.Join(dst, "2021", "07", "a.jpg")) {
		t.Fatal("Kopie fehlt")
	}
}

func TestFotosQuelleFehlt(t *testing.T) {
	weg := filepath.Join(t.TempDir(), "gibtsnicht")
	fehler(t, nil, "photos", "sort", weg, t.TempDir())
	fehler(t, nil, "photos", "dups", weg)
}

func TestDupsGesperrterOrdner(t *testing.T) {
	src := t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "gleich", "sub/b.jpg": "gleich"})
	gesperrt(t, filepath.Join(src, "sub"), 0)
	fehler(t, []string{filepath.Join(src, "sub")}, "photos", "dups", src)
}

func TestDupsLoeschenGehtNicht(t *testing.T) {
	src := t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "gleich", "b.jpg": "gleich"})
	gesperrt(t, src, 0o555)
	fehler(t, []string{filepath.Join(src, "b.jpg")}, "photos", "dups", src, "--delete")
}

// Ein zweiter Name derselben Datei ist kein Duplikat, das man löschen darf.
func TestDupsGleicheDateiBleibt(t *testing.T) {
	src := t.TempDir()
	fotos(t, src, map[string]string{"a.jpg": "nur einmal da"})
	if err := os.Link(filepath.Join(src, "a.jpg"), filepath.Join(src, "b.jpg")); err != nil {
		t.Skip(err)
	}
	mustOK(t, "photos", "dups", src, "--delete")
	if !gibt(filepath.Join(src, "b.jpg")) {
		t.Fatal("zweiter Name derselben Datei wurde gelöscht")
	}
}

func TestRepairNichtsOhneHaken(t *testing.T) {
	fehler(t, nil, "repair", t.TempDir())
}
