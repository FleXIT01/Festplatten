package fsx

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"
)

// fatFixture: 40 Cluster zu 512 Byte; Cluster c enthält lauter Bytes c.
func fatFixture(kind string) *FAT {
	data := make([]byte, 42*512)
	for i := range data {
		data[i] = byte(i/512 + 2)
	}
	return &FAT{r: bytes.NewReader(data), kind: kind, bps: 512, cluster: 512, clusters: 40, fat: make([]byte, 42*4), bitmap: make([]byte, 5)}
}

func (f *FAT) link(ch ...uint32) {
	for i, c := range ch {
		v := uint32(0xFFFFFFFF)
		if i+1 < len(ch) {
			v = ch[i+1]
		}
		binary.LittleEndian.PutUint32(f.fat[4*c:], v)
	}
}

func recovered(t *testing.T, f *FAT, fe *FileEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := f.Recover(fe, &b); err != nil {
		t.Fatal(err)
	}
	if int64(b.Len()) != fe.Size {
		t.Fatalf("%d Bytes statt %d", b.Len(), fe.Size)
	}
	var c []byte
	for i := 0; i < b.Len(); i += 512 {
		c = append(c, b.Bytes()[i])
	}
	return c
}

// exFAT lässt die Kette beim Löschen stehen: zerstückelte Dateien kommen vollständig zurück.
func TestExFATKeptChain(t *testing.T) {
	f := fatFixture("exFAT")
	f.link(5, 6, 20, 21, 9)
	fe := &FileEntry{ID: 5, Size: 5*512 - 100, Deleted: true, Runs: []Run{{LCN: 5, Length: 5}}, fs: f}
	if !f.keptChain(fe) {
		t.Fatal("Kette nicht übernommen")
	}
	if got := recovered(t, f, fe); !bytes.Equal(got, []byte{5, 6, 20, 21, 9}) {
		t.Errorf("Cluster %v", got)
	}
	if fe.Chance != "gut" {
		t.Error(fe.Chance)
	}
	for name, ch := range map[string][]uint32{"zu kurz": {5, 6}, "zu lang": {5, 6, 7, 8, 9, 10}} {
		g := fatFixture("exFAT")
		g.link(ch...)
		if g.keptChain(&FileEntry{ID: 5, Size: 5 * 512, Deleted: true, fs: g}) {
			t.Errorf("%s: Kette übernommen", name)
		}
	}
}

// Eine ältere Datei im Bereich gehört nicht dazu, eine jüngere hat wirklich etwas überschrieben.
func TestFATAroundOlderFile(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		since  time.Time
		want   []byte
		chance string
	}{
		"älter":  {now.Add(-time.Hour), []byte{5, 6, 9, 10}, "gut"},
		"jünger": {now.Add(time.Hour), []byte{5, 6, 7, 8}, "teilweise überschrieben"},
		"gleich": {now, []byte{5, 6, 7, 8}, "teilweise überschrieben"},
	} {
		f := fatFixture("FAT32")
		f.link(7, 8)
		old := &FileEntry{ID: 7, Name: "da", Size: 1024, Created: c.since, fs: f}
		del := &FileEntry{ID: 5, Name: "weg", Size: 4 * 512, Deleted: true, Created: now, Runs: []Run{{LCN: 5, Length: 4}},
			Chance: f.chance(5, 4*512), fs: f}
		out := f.aroundOlder([]*FileEntry{old, del}, true)
		if len(out) != 1 || out[0] != del {
			t.Fatalf("%s: %d Einträge", name, len(out))
		}
		if got := recovered(t, f, del); !bytes.Equal(got, c.want) || del.Chance != c.chance {
			t.Errorf("%s: Cluster %v (%s)", name, got, del.Chance)
		}
	}
}

func extDirBlock(size int, ents ...dirEnt) []byte {
	b := make([]byte, size)
	p := 0
	for i, d := range ents {
		rl := (8 + len(d.name) + 3) &^ 3
		if i == len(ents)-1 {
			rl = size - p
		}
		binary.LittleEndian.PutUint32(b[p:], d.ino)
		binary.LittleEndian.PutUint16(b[p+4:], uint16(rl))
		b[p+6], b[p+7] = byte(len(d.name)), d.ftype
		copy(b[p+8:], d.name)
		p += rl
	}
	return b
}

// Der Ordnereintrag ist weg, im Journal steht er noch: Name und ganzer Pfad kommen zurück, die jüngste Kopie gilt.
func TestExtNamesFromJournal(t *testing.T) {
	const bs = 1024
	disk := append(extDirBlock(bs, dirEnt{ino: 20, name: ".", ftype: 2}, dirEnt{ino: 12, name: "..", ftype: 2}, dirEnt{ino: 30, name: "neu.mp3", ftype: 1}),
		extDirBlock(bs, dirEnt{ino: 20, name: ".", ftype: 2}, dirEnt{ino: 12, name: "..", ftype: 2}, dirEnt{ino: 30, name: "alt.mp3", ftype: 1}, dirEnt{ino: 31, name: "Lied.mp3", ftype: 1})...)
	disk = append(disk, extDirBlock(bs, dirEnt{ino: 12, name: ".", ftype: 2}, dirEnt{ino: 2, name: "..", ftype: 2}, dirEnt{ino: 20, name: "Älbum", ftype: 2})...)
	disk = append(disk, bytes.Repeat([]byte("kein Ordnerblock"), bs/16)...)
	e := &Ext{r: bytes.NewReader(disk), bs: bs, inodes: 100, ipg: 100, isz: 256, blocks: 100, dirPath: map[uint32]string{2: "", 12: "/Musik"},
		jmap: map[uint64][]int64{50: {0, bs}, 51: {2 * bs}, 52: {3 * bs}}}
	e.sortCopies(map[int64]uint32{0: 9, bs: 8}) // die Kopie weiter hinten ist die ältere
	names := e.journalNames()
	for ino, want := range map[uint32]string{30: "/Musik/Älbum/neu.mp3", 31: "/Musik/Älbum/Lied.mp3", 99: ""} {
		if _, p := names.path(ino, e.dirPath); p != want {
			t.Errorf("Inode %d: %q statt %q", ino, p, want)
		}
	}
	delete(e.dirPath, 12)
	if _, p := names.path(30, e.dirPath); p != "/$Verwaist/Älbum/neu.mp3" {
		t.Errorf("ohne Oberordner: %q", p)
	}
}
