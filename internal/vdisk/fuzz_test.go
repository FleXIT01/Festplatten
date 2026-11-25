package vdisk

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

var smallImgs = []string{"small.vhd", "small.vhdx", "small.vmdk", "smalls.vmdk", "small.qcow2", "smallc.qcow2", "small.vdi", "smallewf.E01", "small.dmg", "small.Ex01"}

func loadGz(t testing.TB, n string) []byte {
	f, err := os.Open("testdata/" + n + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	b, _ := io.ReadAll(zr)
	return b
}

// FuzzContainers: beschädigte Containerdateien dürfen weder abstürzen
// noch unbegrenzt Speicher anfordern.
func FuzzContainers(f *testing.F) {
	bases := make([][]byte, len(smallImgs))
	for i, n := range smallImgs {
		bases[i] = loadGz(f, n)
		f.Add(uint8(i), uint32(0), []byte{0})
		f.Add(uint8(i), uint32(64), []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f})
	}
	f.Fuzz(func(t *testing.T, which uint8, off uint32, patch []byte) {
		i := int(which) % len(bases)
		img := append([]byte(nil), bases[i]...)
		o := int(off) % len(img)
		copy(img[o:], patch)
		// manche Formate haben Metadaten am Ende
		if len(patch) > 0 && off&1 == 1 {
			copy(img[len(img)-1-int(off)%512:], patch)
		}
		p := filepath.Join(t.TempDir(), smallImgs[i])
		os.WriteFile(p, img, 0o644)
		d, ok, err := Open(p)
		if err != nil || !ok {
			return
		}
		defer d.Close()
		if d.Size() < 0 {
			t.Fatal("negative Größe")
		}
		buf := make([]byte, 64<<10)
		for pos := int64(0); pos < d.Size() && pos < 4<<20; pos += int64(len(buf)) {
			d.ReadAt(buf, pos)
		}
		d.ReadAt(buf, d.Size()-100)
	})
}
