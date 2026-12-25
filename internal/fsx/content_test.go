package fsx

import (
	"bytes"
	"errors"
	"testing"
)

// badR liest wie sein Untergrund, aber ein Bereich ist defekt. Merkt sich, was gelesen wurde.
type badR struct {
	ReaderAt
	from, to int64
	reads    [][2]int64
}

func (b *badR) ReadAt(p []byte, off int64) (int, error) {
	b.reads = append(b.reads, [2]int64{off, int64(len(p))})
	if off < b.to && off+int64(len(p)) > b.from {
		n := 0
		if off < b.from {
			n, _ = b.ReaderAt.ReadAt(p[:b.from-off], off)
		}
		return n, errors.New("Lesefehler")
	}
	return b.ReaderAt.ReadAt(p, off)
}

func TestReadGaps(t *testing.T) {
	src := bytes.Repeat([]byte{7}, 100000)
	r := &badR{ReaderAt: memR(src), from: 20000, to: 20512}
	p := make([]byte, 50000)
	var lost [][2]int
	if n := readGaps(r, p, 1000, func(a, b int) { lost = append(lost, [2]int{a, b}) }); n == 0 || n > 2*salvageBlock {
		t.Fatalf("%d Bytes fehlen", n)
	}
	want := append([]byte(nil), src[:len(p)]...)
	for _, g := range lost {
		if g[0] < 19000 || g[1] > 19000+512+salvageBlock {
			t.Fatalf("Lücke an falscher Stelle: %v", lost)
		}
		copy(want[g[0]:g[1]], make([]byte, g[1]-g[0]))
	}
	if !bytes.Equal(p, want) {
		t.Fatal("Inhalt neben der Lücke falsch")
	}
	// über das Ende hinaus
	if n := readGaps(memR(src), p, 90000, nil); n != 40000 || p[9999] != 7 || p[10000] != 0 {
		t.Fatalf("Ende: %d Bytes fehlen", n)
	}
	if n := readGaps(memR(src), p, -5, nil); n != 50000 {
		t.Fatalf("negative Lage: %d", n)
	}
}

func TestContent(t *testing.T) {
	src := memR(bytes.Repeat([]byte{7}, 1000))
	var b bytes.Buffer
	c := newContent(&b, 900)
	c.valid = 300 // dahinter liegen alte Daten, die nicht zur Datei gehören
	for _, err := range []error{c.zero(100), c.copy(src, 0, 500), c.finish(false)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := append(make([]byte, 100), bytes.Repeat([]byte{7}, 200)...)
	if want = append(want, make([]byte, 600)...); !bytes.Equal(b.Bytes(), want) {
		t.Fatal("Inhalt falsch")
	}
	b.Reset()
	c = newContent(&b, 900) // Die Blockliste endet zu früh
	if err := c.copy(src, 0, 500); err != nil {
		t.Fatal(err)
	}
	var g *GapError
	if err := c.finish(false); !errors.As(err, &g) || g.Missing != 400 || b.Len() != 900 {
		t.Fatalf("%v, %d Bytes", err, b.Len())
	}
}

// Ein defekter Sektor mitten in den Daten: Die Datei bleibt gleich lang, nur dort stehen Nullen, und es wird gemeldet.
func TestRecoverGaps(t *testing.T) {
	srcs := map[string]ReaderAt{}
	for _, n := range []string{"fat12", "fat16", "ntfs", "ex", "e4", "xfs", "btrfs", "f2fs-plain", "f2fs-android"} {
		srcs[n] = memR(loadImg(t, n))
	}
	srcs["refs"] = loadSparse(t, "refs-3.14")
	srcs["hfs"] = memR(loadImg(t, "hfs"))
	hfsOff := int64(bytes.Index(srcs["hfs"].(memR), []byte("H+\x00\x04")) - 1024)
	for n, src := range srcs {
		r := &badR{ReaderAt: src, from: -1, to: -1}
		var fsys Lister
		var err error
		if n == "hfs" { // steckt in einer ISO
			fsys, err = OpenHFS(r, hfsOff)
		} else {
			fsys, err = OpenAny(r, 0)
		}
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		files, err := fsys.List(false, nil)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		tested := 0
		for _, f := range files {
			if f.Dir || f.Size < 1 || f.Resident != nil || tested == 25 {
				continue
			}
			r.from, r.to, r.reads = -1, -1, nil
			var good, bad bytes.Buffer
			if f.WriteContent(&good) != nil || len(r.reads) == 0 {
				continue
			}
			last := r.reads[len(r.reads)-1] // zuletzt kommen immer Daten
			r.from = last[0] + last[1]/2&^511
			r.to = r.from + 512
			err := f.WriteContent(&bad)
			var g *GapError
			if err == nil && bytes.Equal(bad.Bytes(), good.Bytes()) {
				continue // Der Sektor gehört nur zum Verschnitt hinter den gepackten Daten
			}
			if !errors.As(err, &g) {
				t.Errorf("%s %s: defekter Sektor nicht gemeldet: %v", n, f.Path, err)
				continue
			}
			if int64(bad.Len()) != f.Size {
				t.Errorf("%s %s: %d statt %d Bytes", n, f.Path, bad.Len(), f.Size)
				continue
			}
			var diff int64
			for i, c := range bad.Bytes() {
				if c != good.Bytes()[i] {
					diff++
					if c != 0 {
						t.Fatalf("%s %s: falsche Daten bei %d", n, f.Path, i)
					}
				}
			}
			if diff > g.Missing || g.Missing > 256<<10 {
				t.Errorf("%s %s: %d Bytes anders, %d gemeldet", n, f.Path, diff, g.Missing)
			}
			tested++
		}
		if tested == 0 {
			t.Errorf("%s: keine Datei geprüft", n)
		}
	}
}

// Fällt bei btrfs-RAID5 ein Bereich eines Geräts aus, kommt er aus der Parität – ohne Lücke.
func TestBtrfsBadSectorRebuilt(t *testing.T) {
	old := BtrfsMembers
	defer func() { BtrfsMembers = old }()
	devs := []*badR{}
	for _, n := range []string{"btrfs-t5-1.img.gz", "btrfs-t5-2.img.gz", "btrfs-t5-3.img.gz"} {
		devs = append(devs, &badR{ReaderAt: memR(loadGzImg(t, n)), from: -1, to: -1})
	}
	BtrfsMembers = func([]byte) []ReaderAt { return []ReaderAt{devs[1], devs[2]} }
	fsys, err := OpenAny(devs[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fsys.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	tested := 0
	for _, f := range files {
		if f.Name != "bild.bin" {
			continue
		}
		var good bytes.Buffer
		for _, d := range devs {
			d.reads = nil
		}
		if err := f.WriteContent(&good); err != nil {
			t.Fatal(err)
		}
		for i, d := range devs {
			if len(d.reads) == 0 {
				continue
			}
			var got bytes.Buffer
			d.from, d.to = d.reads[0][0], d.reads[0][0]+512
			if err := f.WriteContent(&got); err != nil || !bytes.Equal(got.Bytes(), good.Bytes()) {
				t.Errorf("Gerät %d: %v", i+1, err)
			}
			d.from, d.to = -1, -1
			tested++
		}
	}
	if tested < 2 {
		t.Fatalf("nur %d Geräte geprüft", tested)
	}
}

// Dateien mit Lücken und mit vorbelegten, nie beschriebenen Blöcken (dort steht im Abbild noch 'X').
func TestExtHoles(t *testing.T) {
	hole := func(size int, parts map[int][]byte) []byte {
		b := make([]byte, size)
		for off, p := range parts {
			copy(b[off:], p)
		}
		return b
	}
	fill := func(c byte, n int) []byte { return bytes.Repeat([]byte{c}, n) }
	want := map[string][]byte{
		"luecke.bin":     hole(1<<20, map[int][]byte{0: fill('A', 8192), 300 << 10: fill('B', 12288), 900 << 10: fill('C', 5000)}),
		"anfang.bin":     hole(65536+9000, map[int][]byte{65536: fill('D', 9000)}),
		"nur-luecke.bin": make([]byte, 50000),
		"vorbelegt.bin":  make([]byte, 40960),
	}
	for img, count := range map[string]int{"luecken-ext4": 4, "luecken-ext2": 3} {
		fsys, err := OpenAny(memR(loadImg(t, img)), 0)
		if err != nil {
			t.Fatal(err)
		}
		files, err := fsys.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range files {
			w, ok := want[f.Name]
			if !ok || f.Deleted {
				continue
			}
			n++
			var b bytes.Buffer
			if err := f.WriteContent(&b); err != nil || !bytes.Equal(b.Bytes(), w) {
				t.Errorf("%s %s: Inhalt falsch (%v)", img, f.Name, err)
			}
		}
		if n != count {
			t.Errorf("%s: %d Dateien", img, n)
		}
	}
}

// Was hinter der beschriebenen Länge liegt, gehört nicht zur Datei (NTFS „initialized size“, exFAT „ValidDataLength“).
func TestValidLength(t *testing.T) {
	for _, img := range []string{"ntfs", "ex"} {
		fsys, err := OpenAny(memR(loadImg(t, img)), 0)
		if err != nil {
			t.Fatal(err)
		}
		files, err := fsys.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, f := range files {
			if f.Dir || f.Resident != nil || f.Size < 1000 || f.tail != 0 || f.extra != nil {
				continue
			}
			n++
			var all, part bytes.Buffer
			if err := f.WriteContent(&all); err != nil {
				t.Fatal(err)
			}
			f.setInit(777)
			if err := f.WriteContent(&part); err != nil {
				t.Fatal(err)
			}
			if w := append(append([]byte(nil), all.Bytes()[:777]...), make([]byte, f.Size-777)...); !bytes.Equal(part.Bytes(), w) {
				t.Errorf("%s %s: Reste hinter der beschriebenen Länge", img, f.Path)
			}
		}
		if n == 0 {
			t.Errorf("%s: keine Datei geprüft", img)
		}
	}
}

// Die beschriebene Länge wird aus dem Verzeichniseintrag bzw. MFT-Eintrag gelesen.
func TestValidLengthParsed(t *testing.T) {
	img := loadImg(t, "ex")
	size := []byte{0x70, 0x17, 0, 0, 0, 0, 0, 0} // 6000: erst ValidDataLength, 16 Bytes weiter die Größe
	i := bytes.Index(img, size)
	if i < 0 || !bytes.Equal(img[i+16:i+24], size) {
		t.Fatal("Eintrag nicht gefunden")
	}
	img[i], img[i+1] = 100, 0
	fsys, err := OpenAny(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := fsys.List(false, nil)
	if len(files) != 1 || files[0].tail != 5900 {
		t.Fatalf("exFAT: %+v", files)
	}

	rec := make([]byte, 1024)
	rec[20] = 56
	a := rec[56:]
	a[0], a[4], a[8], a[32] = 0x80, 72, 1, 64
	a[48], a[49], a[56] = 0x70, 0x17, 100
	copy(a[72:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
	if as := attrs(rec); len(as) != 1 || as[0].realSize != 6000 || as[0].initSize != 100 {
		t.Fatalf("NTFS: %+v", as)
	}
	f := &FileEntry{Size: 6000, Deleted: true}
	if f.setInit(0); f.tail != 0 {
		t.Error("gelöscht und auf 0 gesetzt: Die Daten dürfen nicht verschwinden")
	}
}
