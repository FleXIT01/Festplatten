package app

import (
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Ist das Ziellaufwerk voll, darf fpt slack nicht „Geschrieben“ melden: /dev/full nimmt keine Daten an.
func TestSlackDiskFull(t *testing.T) {
	f, err := os.Open("../fsx/testdata/slack-fat12.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	img, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "karte.img")
	if err := os.WriteFile(src, img, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"slack-bericht.csv", "slack-text.txt", "slack.bin"} {
		out := t.TempDir()
		if err := os.Symlink("/dev/full", filepath.Join(out, name)); err != nil {
			t.Fatal(err)
		}
		code, o := runFpt(t, "slack", src, "--out", out)
		if code == 0 || strings.Contains(o, "Geschrieben") {
			t.Errorf("%s: Exit %d, Ausgabe:\n%s", name, code, o)
		}
	}
}

// Dasselbe für die anderen Befehle, die Ergebnisse in eine Datei schreiben.
func TestOutputDiskFull(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "k.db")
	py := "import sqlite3,sys; c=sqlite3.connect(sys.argv[1]); c.executescript(\"create table k(id integer primary key, name text); insert into k(name) values('Huber'),('Meier')\"); c.commit()"
	if out, err := exec.Command("python3", "-I", "-c", py, db).CombinedOutput(); err != nil {
		t.Skipf("python3 mit sqlite3 fehlt: %v %s", err, out)
	}
	img := filepath.Join(dir, "platte.img")
	if err := os.WriteFile(img, make([]byte, 4<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	certs := filepath.Join(dir, "zertifikate")
	mustOK(t, "wipe", img, "--method", "zero", "--yes", "--cert-dir", certs)
	full := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink("/dev/full", p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	full("sicherung.img.json")
	for _, args := range [][]string{
		{"dbrecover", db, "--out", full("k.csv")},
		{"cert", "export", certs, "--out", full("z.csv")},
		{"cert", "export", certs, "--out", full("z.json")},
		{"datamap", img, "--csv", full("d.csv")},
		{"datamap", img, "--html", full("d.html")},
		{"image", "create", img, filepath.Join(dir, "sicherung.img"), "--yes"},
	} {
		if code, o := runFpt(t, args...); code == 0 {
			t.Errorf("%v: Erfolg trotz vollem Laufwerk:\n%s", args, o)
		}
	}
	mustOK(t, "dbrecover", db, "--out", filepath.Join(dir, "gut.csv"))
	if b, _ := os.ReadFile(filepath.Join(dir, "gut.csv")); strings.Count(string(b), "\n") != 3 || !strings.Contains(string(b), "Meier") { // Schema und 2 Zeilen
		t.Errorf("CSV: %q", b)
	}
}

func TestWriteTemp(t *testing.T) {
	name, err := writeTemp(t.TempDir(), "auswahl-*.txt", []byte("1\n2\n"))
	if b, _ := os.ReadFile(name); err != nil || string(b) != "1\n2\n" {
		t.Errorf("%q, %v", b, err)
	}
	if _, err := writeTemp(filepath.Join(t.TempDir(), "fehlt"), "a", nil); err == nil {
		t.Error("kein Fehler ohne Ordner")
	}
	if err := appendJSONLine("/dev/full", map[string]int{"a": 1}); err == nil {
		t.Error("kein Fehler bei vollem Laufwerk")
	}
}
