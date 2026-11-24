package fsx

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// testdata/btrfs.img.gz: mit mkfs.btrfs erzeugt, dann im fpt-Live-System (Linux-Kernel)
// eingehängt: lzo.txt (LZO-komprimiert), zlib.txt (zlib), klein.txt überschrieben,
// Fotos/bild.jpg und Dokumente/zahlen.txt gelöscht.
func TestBtrfsLiveAndDeleted(t *testing.T) {
	f, err := os.Open("testdata/btrfs.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(f)
	img, _ := io.ReadAll(zr)
	f.Close()
	inf := Detect(memR(img), 0)
	if inf == nil || inf.Type != "btrfs" {
		t.Fatalf("nicht erkannt: %+v", inf)
	}
	l, err := OpenAny(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	seq := func(a, b int) string {
		var s strings.Builder
		for i := a; i <= b; i++ {
			fmt.Fprintf(&s, "%d\n", i)
		}
		return s.String()
	}
	content := func(fe *FileEntry) []byte {
		var b bytes.Buffer
		if err := fe.fs.Recover(fe, &b); err != nil {
			t.Fatalf("%s: %v", fe.Path, err)
		}
		return b.Bytes()
	}
	type key struct {
		path string
		del  bool
	}
	got := map[key][]byte{}
	for _, fe := range files {
		got[key{fe.Path, fe.Deleted}] = content(fe)
	}
	checks := map[key]string{
		{"/lzo.txt", false}:             seq(1, 30000),
		{"/zlib.txt", false}:            seq(7, 30000),
		{"/klein.txt", false}:           "neue Version\n",
		{"/klein.txt", true}:            "klein\n", // frühere Version
		{"/Dokumente/zahlen.txt", true}: seq(1, 20000),
	}
	for k, want := range checks {
		if string(got[k]) != want {
			t.Fatalf("%v: falscher Inhalt (%d Bytes)", k, len(got[k]))
		}
	}
	h := sha256.Sum256(got[key{"/Fotos/bild.jpg", true}])
	if hex.EncodeToString(h[:]) != "b12d04344fd4e08a603424549c073006505bdb1b323c0f09e1f88c17d47c3f23" {
		t.Fatal("gelöschtes bild.jpg nicht bitgleich")
	}
	if _, ok := got[key{"/Fotos/bild.jpg", false}]; ok {
		t.Fatal("gelöschte Datei als vorhanden gemeldet")
	}
}

func TestLZOFramingBtrfs(t *testing.T) {
	b := &Btrfs{sector: 4096}
	if _, err := b.lzoDecomp([]byte{1, 2}, 100); err == nil {
		t.Fatal("zu kurz akzeptiert")
	}
	// Segment, dessen Länge über das Ende hinausreicht
	if _, err := b.lzoDecomp([]byte{12, 0, 0, 0, 200, 0, 0, 0, 0x11, 0, 0, 0}, 100); err == nil {
		t.Fatal("ungültige Segmentlänge akzeptiert")
	}
}

// testdata/btrfs-zstd.img.gz: im fpt-Live-System mit compress-force=zstd:3 beschrieben,
// liesmich.txt anschließend gelöscht.
func TestBtrfsZstd(t *testing.T) {
	f, err := os.Open("testdata/btrfs-zstd.img.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(f)
	img, _ := io.ReadAll(zr)
	f.Close()
	l, err := OpenAny(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seq strings.Builder
	for i := 1; i <= 200000; i++ {
		fmt.Fprintf(&seq, "%d\n", i)
	}
	found := map[string]bool{}
	for _, fe := range files {
		var b bytes.Buffer
		if err := fe.fs.Recover(fe, &b); err != nil {
			t.Fatalf("%s: %v", fe.Path, err)
		}
		switch {
		case fe.Path == "/zstd.txt" && !fe.Deleted:
			if b.String() != seq.String() {
				t.Fatal("zstd.txt falsch")
			}
		case fe.Path == "/liesmich.txt" && fe.Deleted:
			if b.String() != "zstd-Test\n" {
				t.Fatal("gelöschte Datei falsch")
			}
		default:
			continue
		}
		found[fe.Path] = true
	}
	if len(found) != 2 {
		t.Fatalf("gefunden: %v", found)
	}
}
