package vss

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fsx"
)

// Nachbildung der Windows-Strukturen (Kopf bei 0x1E00, Katalog, Blocklisten) nach libvshadow.
type store struct {
	id      byte
	created time.Time
	entries [][5]int64 // orig, rel, off, flags, bitmap
}

func putHeader(b []byte, typ uint32, off, next int64) {
	copy(b, vssID)
	binary.LittleEndian.PutUint32(b[16:], 1)
	binary.LittleEndian.PutUint32(b[20:], typ)
	binary.LittleEndian.PutUint64(b[32:], uint64(off))
	binary.LittleEndian.PutUint64(b[40:], uint64(next))
}

func ft(t time.Time) uint64 { return uint64(t.UnixNano()/100 + 116444736000000000) }

// writeVSS legt Kopf, Katalog und Blocklisten in freie 16-KiB-Blöcke (free) des Images.
func writeVSS(img []byte, volSize int64, free []int64, stores []store) {
	h := img[headerOffset : headerOffset+128]
	copy(h, vssID)
	binary.LittleEndian.PutUint32(h[16:], 1)
	binary.LittleEndian.PutUint32(h[20:], 1)
	binary.LittleEndian.PutUint64(h[24:], headerOffset)
	cat := free[0]
	binary.LittleEndian.PutUint64(h[48:], uint64(cat))
	cb := img[cat : cat+blockSize]
	putHeader(cb, 2, cat, 0)
	e := 128
	for i, s := range stores {
		list := free[1+i]
		g := bytes.Repeat([]byte{s.id}, 16)
		t2 := cb[e : e+128]
		binary.LittleEndian.PutUint64(t2, 2)
		binary.LittleEndian.PutUint64(t2[8:], uint64(volSize))
		copy(t2[16:], g)
		binary.LittleEndian.PutUint64(t2[48:], ft(s.created))
		t3 := cb[e+128 : e+256]
		binary.LittleEndian.PutUint64(t3, 3)
		binary.LittleEndian.PutUint64(t3[8:], uint64(list))
		copy(t3[16:], g)
		e += 256
		lb := img[list : list+blockSize]
		putHeader(lb, 3, list, 0)
		for j, en := range s.entries {
			o := lb[128+32*j:]
			binary.LittleEndian.PutUint64(o, uint64(en[0]))
			binary.LittleEndian.PutUint64(o[8:], uint64(en[1]))
			binary.LittleEndian.PutUint64(o[16:], uint64(en[2]))
			binary.LittleEndian.PutUint32(o[24:], uint32(en[3]))
			binary.LittleEndian.PutUint32(o[28:], uint32(en[4]))
		}
	}
}

type memR []byte

func (m memR) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(m)) {
		return 0, io.EOF
	}
	return copy(p, m[off:]), nil
}

// Logik der Blocklisten: normaler Block, Weiterleitung zum neueren Stand, Überlagerung einzelner Sektoren.
func TestBlockLogic(t *testing.T) {
	img := make([]byte, 64*blockSize)
	for i := range img {
		img[i] = byte(i / blockSize) // jeder Block hat seine Nummer als Inhalt (= aktueller Stand)
	}
	for i := 0; i < 32*512; i++ {
		img[40*blockSize+i], img[41*blockSize+i], img[42*blockSize+i] = 0xA1, 0xA2, 0xA3 // Store-Daten
	}
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	writeVSS(img, int64(len(img)), []int64{50 * blockSize, 51 * blockSize, 52 * blockSize}, []store{
		{id: 2, created: t0.Add(time.Hour), entries: [][5]int64{ // neuere Schattenkopie
			{5 * blockSize, 5 * blockSize, 41 * blockSize, 0, 0},
			{9 * blockSize, 9 * blockSize, 42 * blockSize, flagOverlay, 0b101}, // Sektoren 0 und 2
		}},
		{id: 1, created: t0, entries: [][5]int64{ // ältere (im Katalog absichtlich zuletzt)
			{5 * blockSize, 5 * blockSize, 40 * blockSize, 0, 0},
			{7 * blockSize, 8 * blockSize, 0, flagForward, 0}, // Block 7 = Stand von Block 8 beim neueren
			{11 * blockSize, 11 * blockSize, 40 * blockSize, flagNotUsed, 0},
		}},
	})
	v, err := Open(memR(img), int64(len(img)))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Stores) != 2 || v.Stores[0].Index != 1 || !v.Stores[0].Created.Equal(t0) || v.Stores[0].ID[:2] != "01" {
		t.Fatalf("Stores: %+v", v.Stores)
	}
	at := func(n int, off int64) byte {
		s, _ := v.Snapshot(n)
		b := make([]byte, 1)
		s.ReadAt(b, off)
		return b[0]
	}
	cases := []struct {
		snap int
		off  int64
		want byte
	}{
		{1, 5 * blockSize, 0xA1}, {2, 5 * blockSize, 0xA2}, // je Stand eigener Block
		{1, 7*blockSize + 100, 8}, {2, 7 * blockSize, 7}, // Weiterleitung: älterer Stand von Block 7 = Block 8
		{2, 9 * blockSize, 0xA3}, {2, 9*blockSize + 512, 9}, {2, 9*blockSize + 1024, 0xA3}, // Überlagerung
		{1, 9 * blockSize, 0xA3}, // älterer Stand ohne eigenen Eintrag: Daten des neueren Stands
		{1, 11 * blockSize, 11},  // „nicht benutzt“: aktueller Inhalt
		{1, 20 * blockSize, 20},  // unverändert: aktueller Inhalt
	}
	for _, c := range cases {
		if got := at(c.snap, c.off); got != c.want {
			t.Errorf("Schattenkopie %d bei Block %d+%d: %#x statt %#x", c.snap, c.off/blockSize, c.off%blockSize, got, c.want)
		}
	}
	if _, err := v.Snapshot(3); err == nil {
		t.Error("nicht vorhandene Schattenkopie geöffnet")
	}
}

// Auf einem echten NTFS-Volume (mkfs.ntfs, ntfscp): zwei frühere Stände einer Datei.
func TestNTFSPreviousVersions(t *testing.T) {
	for _, x := range []string{"mkfs.ntfs", "ntfscp"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("%s nicht installiert", x)
		}
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "vol.img")
	os.WriteFile(p, make([]byte, 48<<20), 0o644)
	if out, err := exec.Command("mkfs.ntfs", "-q", "-F", "-f", "-c", "4096", p).CombinedOutput(); err != nil {
		t.Fatalf("mkfs.ntfs: %v %s", err, out)
	}
	content := func(v byte) []byte {
		b := bytes.Repeat([]byte{'S', 'T', 'A', 'N', 'D', '0' + v, '\n'}, 40000/7)
		return b
	}
	src := filepath.Join(dir, "brief.txt")
	os.WriteFile(src, content(3), 0o644)
	if out, err := exec.Command("ntfscp", "-f", p, src, "brief.txt").CombinedOutput(); err != nil {
		t.Fatalf("ntfscp: %v %s", err, out)
	}
	img, _ := os.ReadFile(p)
	at := bytes.Index(img, content(3)[:4096])
	if at <= 0 || at%4096 != 0 {
		t.Fatalf("Dateidaten nicht gefunden (%d)", at)
	}
	// freie, 16-KiB-ausgerichtete Blöcke aus der Belegungskarte
	a, err := fsx.AllocationAt(memR(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	var free []int64
	for _, r := range a.Free {
		for o := (r[0] + blockSize - 1) / blockSize * blockSize; o+blockSize <= r[0]+r[1] && len(free) < 12; o += blockSize {
			free = append(free, o)
		}
	}
	// frühere Stände: Blöcke der Datei mit Stand 1 bzw. 2 in den Store legen
	first, last := int64(at)/blockSize*blockSize, (int64(at)+int64(len(content(3)))-1)/blockSize*blockSize
	var e1, e2 [][5]int64
	data := free[3:]
	for b, k := first, 0; b <= last; b, k = b+blockSize, k+1 {
		for _, s := range []struct {
			v byte
			e *[][5]int64
			d int64
		}{{1, &e1, data[2*k]}, {2, &e2, data[2*k+1]}} {
			blk := append([]byte(nil), img[b:b+blockSize]...)
			old := content(s.v)
			for i := range blk {
				if pos := b + int64(i) - int64(at); pos >= 0 && pos < int64(len(old)) {
					blk[i] = old[pos]
				}
			}
			copy(img[s.d:], blk)
			*s.e = append(*s.e, [5]int64{b, b, s.d, 0, 0})
		}
	}
	now := time.Now()
	writeVSS(img, int64(len(img)), free, []store{{id: 0x11, created: now.Add(-48 * time.Hour), entries: e1}, {id: 0x22, created: now.Add(-24 * time.Hour), entries: e2}})
	os.WriteFile(p, img, 0o644)

	for n, want := range map[int][]byte{1: content(1), 2: content(2)} {
		d, err := disk.Open("vss:"+p+"#"+string(rune('0'+n)), disk.OpenOptions{})
		if err != nil {
			t.Fatal(err)
		}
		n2, err := fsx.OpenNTFS(disk.NewAlignedReader(d), 0)
		if err != nil {
			t.Fatalf("NTFS in Schattenkopie %d: %v", n, err)
		}
		list, _ := n2.List(false, nil)
		var got bytes.Buffer
		for _, f := range list {
			if f.Name == "brief.txt" {
				n2.Recover(f, &got)
			}
		}
		if !bytes.Equal(got.Bytes(), want) {
			t.Errorf("Schattenkopie %d: Datei hat %d Bytes, Inhalt beginnt %q", n, got.Len(), got.Bytes()[:min(12, got.Len())])
		}
		d.Close()
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func FuzzOpen(f *testing.F) {
	img := make([]byte, 8*blockSize)
	writeVSS(img, int64(len(img)), []int64{2 * blockSize, 3 * blockSize}, []store{{id: 1, created: time.Now(), entries: [][5]int64{{0, 0, 4 * blockSize, 0, 0}}}})
	f.Add(img[headerOffset:headerOffset+128], img[2*blockSize:2*blockSize+512], img[3*blockSize:3*blockSize+512])
	f.Fuzz(func(t *testing.T, h, cat, list []byte) {
		b := make([]byte, 8*blockSize)
		copy(b[headerOffset:], h)
		copy(b[2*blockSize:], cat)
		copy(b[3*blockSize:], list)
		if v, err := Open(memR(b), int64(len(b))); err == nil {
			for i := range v.Stores {
				if s, err := v.Snapshot(i + 1); err == nil {
					p := make([]byte, 4096)
					s.ReadAt(p, 0)
				}
			}
		}
	})
}
