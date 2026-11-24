package fsx

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Externe Referenzimages (nicht im Repo): FPT_APFS_DATA=/pfad/zu/dissect_apfs/tests/_data
func TestAPFSReference(t *testing.T) {
	dir := os.Getenv("FPT_APFS_DATA")
	if dir == "" {
		t.Skip("FPT_APFS_DATA nicht gesetzt")
	}
	load := func(n string) []byte {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zr, _ := gzip.NewReader(f)
		b, _ := io.ReadAll(zr)
		return b
	}
	for _, n := range []string{"case_sensitive.bin.gz", "case_insensitive.bin.gz", "jhfs_converted.bin.gz"} {
		a, err := OpenAPFS(memR(load(n)), 0)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		files, err := a.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		ok := false
		for _, f := range files {
			if f.Path == "/dir/file" && !f.Deleted {
				var b bytes.Buffer
				a.Recover(f, &b)
				ok = bytes.Equal(b.Bytes(), []byte(" File System\n"))
			}
		}
		if !ok {
			t.Errorf("%s: /dir/file fehlt oder Inhalt falsch", n)
		}
	}
	a, _ := OpenAPFS(memR(load("snapshot.bin.gz")), 0)
	files, _ := a.List(true, nil)
	versions := map[string]bool{}
	re := regexp.MustCompile(`^Snapshot \d+\n$`)
	for _, f := range files {
		if f.Name == "file" {
			var b bytes.Buffer
			a.Recover(f, &b)
			if !re.Match(b.Bytes()) {
				t.Fatalf("Version mit falschem Inhalt: %q", b.String())
			}
			versions[b.String()] = true
		}
	}
	if len(versions) < 500 {
		t.Fatalf("nur %d frühere Versionen gefunden", len(versions))
	}
	enc, _ := OpenAPFS(memR(load("encrypted.bin.gz")), 0)
	if _, err := enc.List(false, nil); err == nil {
		t.Fatal("verschlüsseltes Volume nicht erkannt")
	}
}
