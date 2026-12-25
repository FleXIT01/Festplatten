package vdisk

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Selbst gebaute kleine Images mit je acht 64-KiB-Blöcken. at liefert die Stelle des Blocks 5 in der Datei.
const dmgBlk = 64 << 10

func textBlocks() []byte {
	r := rand.New(rand.NewSource(9))
	b := make([]byte, 8*dmgBlk)
	for i := range b {
		b[i] = "Festplatten 0123456789"[r.Intn(22)]
	}
	return b
}

func deflateRaw(b []byte) []byte {
	var z bytes.Buffer
	w, _ := flate.NewWriter(&z, 6)
	_, _ = w.Write(b)
	_ = w.Close()
	return z.Bytes()
}

func buildQCOW2(data []byte, compressed bool) (img []byte, at int) {
	img = make([]byte, 3*dmgBlk) // Kopf, L1, L2
	be := binary.BigEndian
	copy(img, "QFI\xfb")
	be.PutUint32(img[4:], 2)
	be.PutUint32(img[20:], 16)
	be.PutUint64(img[24:], uint64(len(data)))
	be.PutUint32(img[36:], 1)
	be.PutUint64(img[40:], dmgBlk)
	be.PutUint64(img[dmgBlk:], 2*dmgBlk|1<<63)
	for i := 0; i < 8; i++ {
		b := data[i*dmgBlk : (i+1)*dmgBlk]
		off := len(img)
		e := uint64(off) | 1<<63
		if compressed {
			b = deflateRaw(b)
			b = append(b, make([]byte, (512-len(b)%512)%512)...)
			e = uint64(off) | uint64(len(b)/512-1)<<(62-8) | 1<<62
		}
		if i == 5 {
			at = off
		}
		img = append(img, b...)
		be.PutUint64(img[2*dmgBlk+8*i:], e)
	}
	return img, at
}

func buildVMDK(data []byte) (img []byte, at int) {
	le := binary.LittleEndian
	img = make([]byte, 128*512) // Kopf, GD (Sektor 1), GT (Sektor 2–5)
	copy(img, "KDMV")
	le.PutUint32(img[4:], 3)
	le.PutUint32(img[8:], 3|1<<16|1<<17)
	le.PutUint64(img[12:], uint64(len(data)/512))
	le.PutUint64(img[20:], dmgBlk/512)
	le.PutUint32(img[44:], 512)
	le.PutUint64(img[56:], 1)
	le.PutUint64(img[64:], 128)
	copy(img[73:], "\n \r\n")
	le.PutUint16(img[77:], 1)
	le.PutUint32(img[512:], 2)
	for i := 0; i < 8; i++ {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		_, _ = w.Write(data[i*dmgBlk : (i+1)*dmgBlk])
		_ = w.Close()
		g := make([]byte, 12, 12+z.Len()+512)
		le.PutUint64(g, uint64(i*dmgBlk/512))
		le.PutUint32(g[8:], uint32(z.Len()))
		g = append(g, z.Bytes()...)
		g = append(g, make([]byte, (512-len(g)%512)%512)...)
		if i == 5 {
			at = len(img)
		}
		le.PutUint32(img[1024+4*i:], uint32(len(img)/512))
		img = append(img, g...)
	}
	return img, at
}

// Beschädigte und abgeschnittene Images müssen einen Fehler melden statt still Nullen zu liefern; die übrigen
// Blöcke bleiben lesbar.
func TestDamagedBlocks(t *testing.T) {
	data := textBlocks()
	qc, qcAt := buildQCOW2(data, true)
	qp, qpAt := buildQCOW2(data, false)
	vm, vmAt := buildVMDK(data)
	for _, c := range []struct {
		name       string
		img        []byte
		at         int
		compressed bool
	}{{"qcow2-komprimiert", qc, qcAt, true}, {"qcow2", qp, qpAt, false}, {"vmdk", vm, vmAt, true}} {
		open := func(img []byte) disk.Device {
			t.Helper()
			p := filepath.Join(t.TempDir(), c.name)
			if err := os.WriteFile(p, img, 0o600); err != nil {
				t.Fatal(err)
			}
			d, ok, err := Open(p)
			if err != nil || !ok {
				t.Fatalf("%s: nicht geöffnet (%v)", c.name, err)
			}
			t.Cleanup(func() { d.Close() })
			return d
		}
		check := func(what string, d disk.Device, bad func(i int) bool) {
			t.Helper()
			for i := 0; i < 8; i++ {
				b := make([]byte, dmgBlk)
				_, err := d.ReadAt(b, int64(i*dmgBlk))
				switch {
				case bad(i) && err == nil:
					t.Errorf("%s, %s: Block %d ohne Fehler gelesen", c.name, what, i)
				case !bad(i) && (err != nil || !bytes.Equal(b, data[i*dmgBlk:(i+1)*dmgBlk])):
					t.Errorf("%s, %s: Block %d falsch (%v)", c.name, what, i, err)
				}
			}
		}
		check("unversehrt", open(c.img), func(int) bool { return false })
		check("abgeschnitten", open(c.img[:c.at]), func(i int) bool { return i >= 5 })
		if c.compressed {
			img := append([]byte(nil), c.img...)
			copy(img[c.at+3000:], strings.Repeat("\xff", 300))
			check("beschädigt", open(img), func(i int) bool { return i == 5 })
		}
	}
}

// badRange: eine Datei mit einem unlesbaren Bereich.
type badRange struct {
	*bytes.Reader
	from, to int64
}

func (b *badRange) ReadAt(p []byte, off int64) (int, error) {
	if off < b.to && off+int64(len(p)) > b.from {
		return 0, errors.New("Lesefehler")
	}
	return b.Reader.ReadAt(p, off)
}

// Lässt sich die Blocktabelle nicht lesen oder fehlt ihr Ende, darf der Block nicht als leer gelten.
func TestVHDXTableUnreadable(t *testing.T) {
	const mib = 1 << 20
	const blocks = 1024 // zwei Tabellenseiten
	img := make([]byte, 2*mib)
	for i := 0; i < blocks+1; i++ {
		binary.LittleEndian.PutUint64(img[i*8:], 1<<20|6) // alle Blöcke liegen bei 1 MiB
	}
	for i := mib; i < 2*mib; i++ {
		img[i] = byte(i)
	}
	read := func(f io.ReaderAt, batLen int64, blk int64) error {
		v := &vhdx{f: f, sector: 512, blockSize: mib, chunkRatio: 4096, batLen: batLen, pages: map[int64][]uint64{}}
		b := make([]byte, 512)
		err := v.readAt(b, blk*mib)
		if err == nil && !bytes.Equal(b, img[mib:mib+512]) {
			t.Fatalf("Block %d: falsche Daten ohne Fehler", blk)
		}
		return err
	}
	r := bytes.NewReader(img)
	bad := &badRange{Reader: r, from: 4096, to: 8192}
	for _, c := range []struct {
		name   string
		f      io.ReaderAt
		batLen int64
		blk    int64
		ok     bool
	}{
		{"unversehrt", r, 8192, 700, true}, {"andere Seite", bad, 8192, 3, true}, {"Lesefehler", bad, 8192, 700, false},
		{"Tabelle zu kurz", r, 4096, 700, false}, {"halbe Seite", r, 6000, 700, true}, {"hinter der halben Seite", r, 6000, 760, false},
		{"Datei zu kurz", bytes.NewReader(img[:5000]), 8192, 700, false},
	} {
		if err := read(c.f, c.batLen, c.blk); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
