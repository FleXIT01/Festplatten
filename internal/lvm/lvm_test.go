package lvm

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Testdaten: mit echtem lvm2 erzeugt (scripts/mklvmtest.sh) – zwei PVs, „eins“ linear in zwei
// Segmenten über beide PVs (ext4), „zwei“ gestreift 64 KiB über beide PVs (FAT).
func unpack(t *testing.T, name string) string {
	t.Helper()
	gz, err := os.ReadFile(filepath.Join("testdata", name+".gz"))
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(gz))
	b, _ := io.ReadAll(zr)
	p := filepath.Join(t.TempDir(), name)
	os.WriteFile(p, b, 0o644)
	return p
}

func TestLVM2FromRealTools(t *testing.T) {
	pv1, pv2 := unpack(t, "pv1.img"), unpack(t, "pv2.img")
	for _, c := range []struct{ lv, raw string }{{"eins", "eins.raw"}, {"zwei", "zwei.raw"}} {
		d, err := disk.Open("lvm:"+pv1+"+"+pv2+"#"+c.lv, disk.OpenOptions{})
		if err != nil {
			t.Fatalf("%s: %v", c.lv, err)
		}
		want, _ := os.ReadFile(unpack(t, c.raw))
		if d.Size() != int64(len(want)) {
			t.Fatalf("%s: Größe %d statt %d", c.lv, d.Size(), len(want))
		}
		got := make([]byte, len(want))
		// in ungeraden Stücken lesen, damit Segment- und Streifengrenzen überschritten werden
		for off := 0; off < len(got); {
			n := 777777
			if off+n > len(got) {
				n = len(got) - off
			}
			k, err := d.ReadAt(got[off:off+n], int64(off))
			if err != nil && !(err == io.EOF && off+k == len(got)) {
				t.Fatalf("%s bei %d: %v", c.lv, off, err)
			}
			off += k
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: Inhalt weicht ab", c.lv)
		}
		d.Close()
	}
	// Reihenfolge der PVs egal
	if d, err := disk.Open("lvm:"+pv2+"+"+pv1+"#eins", disk.OpenOptions{}); err != nil {
		t.Fatal(err)
	} else {
		d.Close()
	}
	// ohne Namen: mehrere Volumes → Hinweis mit Liste
	if _, err := disk.Open("lvm:"+pv1+"+"+pv2, disk.OpenOptions{}); err == nil || !strings.Contains(err.Error(), "eins, zwei") {
		t.Fatalf("ohne Namen: %v", err)
	}
	// fehlendes PV: „eins“ braucht beide
	if _, err := disk.Open("lvm:"+pv1+"#eins", disk.OpenOptions{}); err == nil || !strings.Contains(err.Error(), "fehlende PV") {
		t.Fatalf("fehlendes PV nicht erkannt: %v", err)
	}
	f, _ := os.Open(pv1)
	st, _ := f.Stat()
	f.Close()
	dd, _ := disk.Open(pv1, disk.OpenOptions{})
	pv, err := ReadPV(dd)
	dd.Close()
	if err != nil || len(pv.UUID) != 32 || pv.DevSize != st.Size() || !strings.Contains(pv.Metadata, "fptlvmtest") {
		t.Fatalf("PV: %v %+v", err, pv)
	}
}

func TestNotLVM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "leer.img")
	os.WriteFile(p, make([]byte, 1<<20), 0o644)
	if _, err := disk.Open("lvm:"+p, disk.OpenOptions{}); err == nil || !strings.Contains(err.Error(), "kein LVM-PV") {
		t.Fatalf("%v", err)
	}
}

func FuzzMetadata(f *testing.F) {
	f.Add("vg {\n extent_size = 8192\n physical_volumes { pv0 { id = \"x\" pe_start = 2048 } }\n logical_volumes { a { status = [\"VISIBLE\"] segment_count = 1 segment1 { start_extent = 0 extent_count = 1 type = \"striped\" stripes = [ \"pv0\", 0 ] } } }\n}")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = parseBlock(&lexer{s: s}, 0)
	})
}
