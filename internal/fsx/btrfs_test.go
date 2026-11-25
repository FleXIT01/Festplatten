package fsx

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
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

func loadGzImg(t *testing.T, n string) []byte {
	f, err := os.Open("testdata/" + n)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	b, _ := io.ReadAll(zr)
	return b
}

// Mehrgeräte-btrfs (im Live-System mit echtem Kernel beschrieben): RAID5 über 3 und
// RAID0 über 2 Geräte, RAID6 (Daten und Metadaten) über 4 Geräte; RAID5 mit einem und RAID6
// mit je zwei fehlenden Geräten (P/Q-Parität), RAID0 bzw. RAID6 mit zu vielen Ausfällen scheitern sauber.
func TestBtrfsMultiDevice(t *testing.T) {
	old := BtrfsMembers
	defer func() { BtrfsMembers = old }()
	var seq strings.Builder
	for i := 1; i <= 100000; i++ {
		fmt.Fprintf(&seq, "%d\n", i)
	}
	cases := []struct {
		name    string
		first   string
		members []string
		bild    string
		fail    bool
	}{
		{"RAID5", "btrfs-t5-1.img.gz", []string{"btrfs-t5-2.img.gz", "btrfs-t5-3.img.gz"}, "3389a8333251c54c52264abef9586f48", false},
		{"RAID5 ohne Gerät 2", "btrfs-t5-1.img.gz", []string{"btrfs-t5-3.img.gz"}, "3389a8333251c54c52264abef9586f48", false},
		{"RAID5 ohne Gerät 1", "btrfs-t5-2.img.gz", []string{"btrfs-t5-3.img.gz"}, "3389a8333251c54c52264abef9586f48", false},
		{"RAID0", "btrfs-t0-1.img.gz", []string{"btrfs-t0-2.img.gz"}, "c099b05bf0c46960b973a7a0f13d9e65", false},
		{"RAID6 vollständig", "btrfs-t6-1.img.gz", []string{"btrfs-t6-2.img.gz", "btrfs-t6-3.img.gz", "btrfs-t6-4.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 1+2", "btrfs-t6-3.img.gz", []string{"btrfs-t6-4.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 1+3", "btrfs-t6-2.img.gz", []string{"btrfs-t6-4.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 1+4", "btrfs-t6-2.img.gz", []string{"btrfs-t6-3.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 2+3", "btrfs-t6-1.img.gz", []string{"btrfs-t6-4.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 2+4", "btrfs-t6-1.img.gz", []string{"btrfs-t6-3.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne Geräte 3+4", "btrfs-t6-1.img.gz", []string{"btrfs-t6-2.img.gz"}, "0779d2eb8633e4b36419aca5ac9af156", false},
		{"RAID6 ohne drei Geräte", "btrfs-t6-1.img.gz", nil, "", true},
		{"RAID0 ohne Gerät 2", "btrfs-t0-1.img.gz", nil, "", true},
	}
	for _, c := range cases {
		var ms []ReaderAt
		for _, m := range c.members {
			ms = append(ms, memR(loadGzImg(t, m)))
		}
		BtrfsMembers = func([]byte) []ReaderAt { return ms }
		l, err := OpenAny(memR(loadGzImg(t, c.first)), 0)
		var files []*FileEntry
		if err == nil {
			files, err = l.List(false, nil)
		}
		if err != nil {
			if c.fail {
				continue // zu viele Ausfälle: schon Metadaten nicht lesbar – sauberer Fehler
			}
			t.Fatalf("%s: %v", c.name, err)
		}
		got := map[string][]byte{}
		var errs int
		for _, fe := range files {
			var b bytes.Buffer
			if err := fe.fs.Recover(fe, &b); err != nil {
				errs++
				continue
			}
			key := fe.Path
			if fe.Deleted {
				key += "#gelöscht"
			}
			got[key] = b.Bytes()
		}
		if c.fail {
			if errs == 0 && len(files) > 0 {
				t.Fatalf("%s: fehlende Geräte nicht bemerkt", c.name)
			}
			continue
		}
		h := md5.Sum(got["/bild.bin"])
		if string(got["/zahlen.txt"]) != seq.String() || hex.EncodeToString(h[:]) != c.bild || string(got["/geloescht.txt#gelöscht"]) != "weg\n" {
			t.Fatalf("%s: Inhalte falsch (Fehler: %d)", c.name, errs)
		}
	}
}
