package app

import (
	"compress/gzip"
	"io"
	"os"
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
