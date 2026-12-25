package spaces

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// memDev ist ein nur lesbares, dünn besetztes Abbild (nicht gespeicherte Blöcke sind Nullen).
type memDev struct {
	name string
	size int64
	blk  map[int64][]byte
}

func (m *memDev) ReadAt(b []byte, off int64) (int, error) {
	if off >= m.size {
		return 0, io.EOF
	}
	n := 0
	for n < len(b) && off < m.size {
		bi, o := off/4096, off%4096
		c := 4096 - o
		if r := int64(len(b) - n); r < c {
			c = r
		}
		if blk := m.blk[bi]; blk != nil {
			copy(b[n:n+int(c)], blk[o:o+c])
		} else {
			for i := n; i < n+int(c); i++ {
				b[i] = 0
			}
		}
		n += int(c)
		off += c
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}
func (m *memDev) WriteAt([]byte, int64) (int, error) { return 0, errors.New("nur lesbar") }
func (m *memDev) Size() int64                        { return m.size }
func (m *memDev) SectorSize() int                    { return 512 }
func (m *memDev) PhysicalSectorSize() int            { return 4096 }
func (m *memDev) Sync() error                        { return nil }
func (m *memDev) Path() string                       { return m.name }
func (m *memDev) IsFile() bool                       { return true }
func (m *memDev) Direct() bool                       { return false }
func (m *memDev) Fd() uintptr                        { return 0 }
func (m *memDev) Close() error                       { return nil }

// loadDisk lädt ein Abbild im Format FPTSPARSE1 (gzip: Kennung, Größe, Anzahl, je Block Nummer + 4 KiB).
func loadDisk(t *testing.T, name string) *memDev {
	t.Helper()
	f, err := os.Open("testdata/" + name + ".sparse.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(zr)
	h := make([]byte, 22)
	if _, err := io.ReadFull(br, h); err != nil || string(h[:10]) != "FPTSPARSE1" {
		t.Fatalf("%s: kein Sparse-Abbild", name)
	}
	m := &memDev{name: name, size: int64(binary.LittleEndian.Uint64(h[10:])), blk: map[int64][]byte{}}
	for i := uint32(0); i < binary.LittleEndian.Uint32(h[18:]); i++ {
		e := make([]byte, 8+4096)
		if _, err := io.ReadFull(br, e); err != nil {
			t.Fatal(err)
		}
		m.blk[int64(binary.LittleEndian.Uint64(e))] = e[8:]
	}
	return m
}

var platten = []string{"platte1", "platte2", "platte3", "platte4"}

func openPool(t *testing.T, skip string) *Pool {
	t.Helper()
	var devs []disk.Device
	var names []string
	for _, n := range platten {
		if n == skip {
			continue
		}
		devs = append(devs, loadDisk(t, n))
		names = append(names, n)
	}
	p, err := Open(devs, names)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, v *Volume, off int64, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := v.ReadAt(b, off); err != nil {
		t.Fatalf("%s bei %d: %v", v.Path(), off, err)
	}
	return b
}

// mftBlock liest den ersten MFT-Eintrag des NTFS in Partition 2 (Start 16 MiB).
func mftBlock(t *testing.T, v *Volume) []byte {
	t.Helper()
	const part = 16 << 20
	bs := read(t, v, part, 512)
	if string(bs[3:11]) != "NTFS    " {
		t.Fatalf("%s: kein NTFS bei 16 MiB: % x", v.Path(), bs[:16])
	}
	cs := int64(binary.LittleEndian.Uint16(bs[11:])) * int64(bs[13])
	lcn := int64(binary.LittleEndian.Uint64(bs[0x30:]))
	rec := read(t, v, part+lcn*cs, 1024)
	if string(rec[:5]) != "FILE0" || !bytes.Contains(rec, []byte("$\x00M\x00F\x00T\x00")) {
		t.Fatalf("%s: $MFT nicht bei Cluster %#x", v.Path(), lcn)
	}
	return rec
}

// Echte Daten: Windows Server, Pool aus 4 Platten mit einfach (4 Spalten,
// NTFS), Parität (3 Spalten, NTFS) und Spiegel (2 Spalten, ReFS).
func TestSpacesEchterPool(t *testing.T) {
	p := openPool(t, "")
	if p.Name != "fptpool" || len(p.Missing()) != 0 {
		t.Fatalf("Pool %q, fehlend %v", p.Name, p.Missing())
	}
	want := map[string]struct {
		r    Resiliency
		cols int
		size int64
	}{"einfach": {Simple, 4, 4 << 30}, "paritaet": {Parity, 3, 2 << 30}, "spiegel": {Mirror, 2, 2 << 30}}
	vis := p.Visible()
	if len(vis) != len(want) {
		t.Fatalf("%d sichtbare Datenträger", len(vis))
	}
	mft := map[string][]byte{}
	for _, s := range vis {
		w, ok := want[s.Name]
		if !ok || s.Resiliency != w.r || s.Columns != w.cols || s.Size != w.size {
			t.Fatalf("%s: %v, %d Spalten, %d Byte", s.Name, s.Resiliency, s.Columns, s.Size)
		}
		if s.Name == "paritaet" && s.Redundancy != 1 {
			t.Fatalf("paritaet: Redundanz %d", s.Redundancy)
		}
		v, err := p.Volume(s.Name)
		if err != nil {
			t.Fatal(err)
		}
		if g := read(t, v, 512, 8); string(g) != "EFI PART" {
			t.Fatalf("%s: keine GPT", s.Name)
		}
		if s.Name == "spiegel" {
			if b := read(t, v, 16<<20, 16); string(b[3:7]) != "ReFS" {
				t.Fatalf("spiegel: kein ReFS: % x", b)
			}
			continue
		}
		// einfach: $MFT liegt in Slab-Zeile 1 (Lauf mehrerer Slabs),
		// Parität: in Zeile 2 (Streifen zählen über Zeilen weiter)
		mft[s.Name] = mftBlock(t, v)
	}
	// Fehlt eine Platte: Parität und Spiegel bleiben lesbar (gleiche Daten),
	// einfach nur, wenn die Platte keine Spalte trägt.
	for _, skip := range platten {
		p := openPool(t, skip)
		if len(p.Missing()) != 1 {
			t.Fatalf("ohne %s: fehlend %v", skip, p.Missing())
		}
		v, err := p.Volume("paritaet")
		if err != nil {
			t.Fatalf("ohne %s: %v", skip, err)
		}
		if got := mftBlock(t, v); !bytes.Equal(got, mft["paritaet"]) {
			t.Fatalf("ohne %s: Parität falsch zurückgerechnet", skip)
		}
		if v, err := p.Volume("spiegel"); err != nil {
			t.Fatalf("ohne %s: %v", skip, err)
		} else if b := read(t, v, 16<<20, 16); string(b[3:7]) != "ReFS" {
			t.Fatalf("ohne %s: Spiegel nicht aus der Kopie gelesen", skip)
		}
		if _, err := p.Volume("einfach"); err == nil || !strings.Contains(err.Error(), "fehlt") {
			t.Fatalf("ohne %s: einfach müsste fehlen melden: %v", skip, err)
		}
	}
}

func TestSpacesSpec(t *testing.T) {
	m, n, err := ParseSpec("spaces:/dev/sdb+/dev/sdc#Daten")
	if err != nil || len(m) != 2 || m[1] != "/dev/sdc" || n != "Daten" {
		t.Fatalf("%v %q %v", m, n, err)
	}
	if _, _, err := ParseSpec("spaces:"); err == nil {
		t.Fatal("leere Angabe angenommen")
	}
	p := openPool(t, "")
	if _, err := p.Volume("gibtsnicht"); err == nil {
		t.Fatal("unbekannter Name angenommen")
	}
}

// Beschädigte Datenbank: kein Absturz, nur Fehler oder weniger Datenträger.
func TestSpacesBeschaedigt(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for round := 0; round < 200; round++ {
		var devs []disk.Device
		for _, n := range platten {
			d := loadDisk(t, n)
			for bi := int64(0x1000000 / 4096); bi < 0x1004000/4096; bi++ {
				if b := d.blk[bi]; b != nil && rnd.Intn(2) == 0 {
					c := append([]byte(nil), b...)
					for k := 0; k < 1+rnd.Intn(40); k++ {
						c[rnd.Intn(len(c))] = byte(rnd.Intn(256))
					}
					d.blk[bi] = c
				}
			}
			devs = append(devs, d)
		}
		p, err := Open(devs, platten)
		if err != nil {
			continue
		}
		for _, s := range p.Visible() {
			if v, err := p.Volume(s.Name); err == nil {
				b := make([]byte, 64<<10)
				v.ReadAt(b, 16<<20)
				v.ReadAt(b, s.Size/2)
			}
		}
	}
}

func FuzzSpacesRecord(f *testing.F) {
	f.Add([]byte{3, 0, 0, 0, 0, 0, 0, 8, 0, 1, 1, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{4, 0, 0, 0, 0, 0, 0, 20, 0, 1, 1, 0, 1, 4, 1, 7, 0, 0, 0, 4, 255, 255, 255, 255, 1, 2, 1, 3})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 8 {
			return
		}
		p := &Pool{Spaces: map[uint64]*Space{}, disks: map[uint64]string{}}
		p.record(dbRecord{typ: b[0], data: b[8:]})
		for _, s := range p.Spaces {
			s.finish()
		}
	})
}

// badDev: Lesefehler im Bereich [from, to).
type badDev struct {
	*memDev
	from, to int64
}

func (b *badDev) ReadAt(p []byte, off int64) (int, error) {
	if off < b.to && off+int64(len(p)) > b.from {
		n := 0
		if off < b.from {
			n, _ = b.memDev.ReadAt(p[:b.from-off], off)
		}
		return n, errors.New("Lesefehler")
	}
	return b.memDev.ReadAt(p, off)
}

// Eine Platte mit Lesefehlern in der Pool-Datenbank darf nicht mit einer lückenhaften Datenbank mitreden.
func TestSpacesLesefehler(t *testing.T) {
	want := openPool(t, "")
	open := func(bad int) (*Pool, error) {
		var devs []disk.Device
		for i, n := range platten {
			m := loadDisk(t, n)
			if i >= bad {
				devs = append(devs, m)
				continue
			}
			from := findPartition(m) + dbOffset + 12*blockSize
			devs = append(devs, &badDev{m, from, from + blockSize})
		}
		return Open(devs, platten)
	}
	p, err := open(3)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Spaces) != len(want.Spaces) || len(p.disks) != len(want.disks) {
		t.Errorf("%d Speicherplätze, %d Platten statt %d, %d", len(p.Spaces), len(p.disks), len(want.Spaces), len(want.disks))
	}
	if _, err := open(4); err == nil {
		t.Error("Datenbank auf allen Platten beschädigt, trotzdem geöffnet")
	}
}
