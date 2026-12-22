package disk_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/testutil"
)

func TestImageOpenGrow(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.img")
	if _, err := disk.Open(p, disk.OpenOptions{}); err == nil {
		t.Fatal("fehlende Datei geöffnet")
	}
	d, err := disk.Open(p, disk.OpenOptions{Write: true, Create: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if !d.IsFile() || d.Fd() != 0 || d.SectorSize() != 512 || d.PhysicalSectorSize() != 512 || d.Path() != p || d.Direct() {
		t.Error("Eigenschaften eines Images falsch")
	}
	if err := disk.Grow(d, 1<<20); err != nil || d.Size() != 1<<20 {
		t.Fatalf("Grow: %v, %d", err, d.Size())
	}
	if err := disk.Grow(d, 4096); err != nil || d.Size() != 1<<20 {
		t.Fatalf("Grow darf nie verkleinern: %v, %d", err, d.Size())
	}
	if err := disk.WriteSectors(d, 1000, []byte("hallo")); err != nil {
		t.Fatal(err)
	}
	if err := disk.FlushCache(d); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 5)
	if _, err := disk.NewAlignedReader(d).ReadAt(b, 1000); err != nil || string(b) != "hallo" {
		t.Fatalf("%q %v", b, err)
	}
	// Befehle, die nur echte Laufwerke kennen, dürfen bei Images nicht so tun als ob
	if disk.Discard(d, 0, 4096, false) == nil || disk.ZeroOut(d, 0, 4096) == nil {
		t.Error("TRIM/Nullen auf Image nicht abgelehnt")
	}
	if err := disk.RereadPartitions(d); err != nil {
		t.Error(err)
	}
}

// Schreiben an krummen Stellen lässt die Nachbarbytes stehen; Lesen hinter dem Ende ist ein Fehler.
func TestSectorHelpers(t *testing.T) {
	for _, ss := range []int{512, 4096} {
		d := testutil.NewMemDisk(64 << 10)
		d.SS = ss
		for i := range d.Data {
			d.Data[i] = byte(i * 7)
		}
		want := append([]byte(nil), d.Data...)
		for _, c := range []struct {
			off int64
			n   int
		}{{0, 1}, {511, 2}, {4095, 2}, {4096, 4096}, {5000, 9000}, {64<<10 - 3, 3}} {
			data := bytes.Repeat([]byte{0xA5}, c.n)
			if err := disk.WriteSectors(d, c.off, data); err != nil {
				t.Fatalf("%d+%d: %v", c.off, c.n, err)
			}
			copy(want[c.off:], data)
			if !bytes.Equal(d.Data, want) {
				t.Fatalf("Sektor %d: Schreiben bei %d+%d verändert andere Bytes", ss, c.off, c.n)
			}
			if b, err := disk.ReadSectors(d, c.off, c.n); err != nil || !bytes.Equal(b, data) {
				t.Fatalf("Lesen bei %d+%d: %v", c.off, c.n, err)
			}
		}
		if b, err := disk.ReadSectors(d, 64<<10-10, 100); err != nil || len(b) != 10 {
			t.Errorf("Rest am Ende: %d Byte, %v", len(b), err)
		}
		for _, off := range []int64{64 << 10, 1 << 50, -1} {
			if _, err := disk.ReadSectors(d, off, 10); err == nil {
				t.Errorf("Lesen bei %d nicht abgelehnt", off)
			}
		}
	}
}

func TestMediaType(t *testing.T) {
	for _, c := range []struct {
		i    disk.Info
		want string
		ssd  bool
	}{
		{disk.Info{Transport: "nvme"}, "NVMe-SSD", true},
		{disk.Info{Transport: "file"}, "Image-Datei", false},
		{disk.Info{Virtual: true, RotationalKnown: true}, "virtuell", false},
		{disk.Info{Transport: "sata", RotationalKnown: true, Rotational: true}, "HDD", false},
		{disk.Info{Transport: "sata", RotationalKnown: true}, "SSD", true},
		{disk.Info{Transport: "usb", RotationalKnown: true}, "Flash", true},
		{disk.Info{Transport: "sata", RotationalKnown: true, Removable: true}, "Flash", true},
		{disk.Info{Transport: "usb"}, "unbekannt", false},
	} {
		if got := c.i.MediaType(); got != c.want || c.i.IsSSD() != c.ssd {
			t.Errorf("%+v: %s, SSD %v", c.i, got, c.i.IsSSD())
		}
	}
}

// Mit eingeschränkten Rechten darf kein Weg zum Schreiben auf ein Laufwerk führen.
func TestWriteGuard(t *testing.T) {
	no := errors.New("gesperrt")
	disk.WriteGuard = func(string) error { return no }
	defer func() { disk.WriteGuard = nil }()
	dev := map[string]string{"windows": `\\.\PhysicalDrive99`, "darwin": "/dev/disk99"}[runtime.GOOS]
	if dev == "" {
		dev = "/dev/null"
	}
	paths := []string{dev}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "harmlos.img")
		if err := os.Symlink("/dev/null", link); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, link)
	}
	for _, p := range paths {
		if _, err := disk.Open(p, disk.OpenOptions{Write: true}); err != no {
			t.Errorf("Open(%s) zum Schreiben: %v", p, err)
		}
		if err := disk.GuardOutput(p); err != no {
			t.Errorf("GuardOutput(%s): %v", p, err)
		}
		if !disk.IsDeviceTarget(p) {
			t.Errorf("%s nicht als Laufwerk erkannt", p)
		}
	}
	img := filepath.Join(t.TempDir(), "x.img")
	if err := disk.GuardOutput(img); err != nil {
		t.Error(err)
	}
	d, err := disk.Open(img, disk.OpenOptions{Write: true, Create: true})
	if err != nil {
		t.Fatalf("normale Datei gesperrt: %v", err)
	}
	d.Close()
	if disk.IsDeviceTarget(img) || disk.IsDeviceTarget("") {
		t.Error("Datei gilt als Laufwerk")
	}
}

func TestSchemesAreReadOnly(t *testing.T) {
	opened := 0
	disk.RegisterScheme("fpttest:", func(string, disk.OpenOptions) (disk.Device, error) { opened++; return testutil.NewMemDisk(512), nil })
	if _, err := disk.Open("fpttest:x", disk.OpenOptions{Write: true}); err == nil || !strings.Contains(err.Error(), "nur lesbar") || opened != 0 {
		t.Errorf("Schreiben auf virtuelle Quelle: %v", err)
	}
	if d, err := disk.Open("fpttest:x", disk.OpenOptions{}); err != nil || d.Size() != 512 {
		t.Error(err)
	}
	if inf := disk.InfoFor("fpttest:x"); inf.Transport != "virtual" {
		t.Errorf("%+v", inf)
	}
}
