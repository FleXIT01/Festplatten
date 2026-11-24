package fsx

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
	old := PasswordFunc
	defer func() { PasswordFunc = old }()
	for _, n := range []string{"encrypted.bin.gz", "jhfs_encrypted.bin.gz"} {
		PasswordFunc = nil
		enc, _ := OpenAPFS(memR(load(n)), 0)
		if _, err := enc.List(false, nil); err == nil {
			t.Fatal("verschlüsseltes Volume nicht erkannt")
		}
		if err := enc.Unlock("falsch"); err == nil {
			t.Fatal("falsches Kennwort akzeptiert")
		}
		PasswordFunc = func(string) string { return "password" }
		checkAPFSContent(t, n, enc)
	}
	cs, _ := OpenAPFS(memR(load("case_sensitive.bin.gz")), 0)
	checkAPFSContent(t, "case_sensitive", cs)
}

// checkAPFSContent prüft Inhalt und alle Kompressionsarten (Prüfsummen aus den Referenzdaten).
func checkAPFSContent(t *testing.T, name string, a *APFS) {
	t.Helper()
	files, err := a.List(false, nil)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	small := "Compressed data in xattr " + strings.Repeat("a", 90) + "\n"
	want := map[string]string{"/dir/file": "\uf8ff File System\n"}
	for _, k := range []string{"zlib", "lzvn", "lzfse"} {
		want["/dir/compressed-"+k+"-xattr"] = small
		want["/dir/compressed-"+k+"-fork"] = "5f46d97f947137dcf974fc19914c547acd18fcdb25124c846c1100f8b3fbca5f"
	}
	found := 0
	for _, f := range files {
		w, ok := want[f.Path]
		if !ok || f.Deleted {
			continue
		}
		var b bytes.Buffer
		if err := a.Recover(f, &b); err != nil {
			t.Fatalf("%s %s: %v", name, f.Path, err)
		}
		got := b.String()
		if len(w) == 64 {
			h := sha256.Sum256(b.Bytes())
			got = hex.EncodeToString(h[:])
		}
		if got != w {
			t.Fatalf("%s %s: falscher Inhalt (%d Bytes)", name, f.Path, b.Len())
		}
		found++
		delete(want, f.Path)
	}
	if len(want) > 0 {
		t.Fatalf("%s: fehlend %v", name, want)
	}
}
