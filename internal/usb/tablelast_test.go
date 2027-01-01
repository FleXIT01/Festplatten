package usb

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
)

// tableLast meldet jeden Schreibzugriff in eine Partition, die schon in der Tabelle steht: Genau dort verweigert Windows
// das Schreiben, sobald es die Partition eingehängt hat (Issue #45).
type tableLast struct {
	disk.Device
	shown bool
	late  []int64
}

func (d *tableLast) WriteAt(p []byte, off int64) (int, error) {
	if off%512 != 0 || len(p)%512 != 0 { // so antwortet Windows auf einem Laufwerk
		return 0, fmt.Errorf("Der Parameter ist falsch: %d Bytes bei %d", len(p), off)
	}
	if d.shown && off+int64(len(p)) > part.Align && off < d.Size()-part.Align {
		d.late = append(d.late, off)
	}
	n, err := d.Device.WriteAt(p, off)
	if off == 0 && len(p) >= 512 {
		d.shown = p[446+4] != 0
	}
	return n, err
}

func TestTableWrittenLast(t *testing.T) {
	assets := t.TempDir()
	for n, size := range map[string]int{"boot.img": 512, "core.img": 30000, "BOOTX64.EFI": 100000} {
		if err := os.WriteFile(filepath.Join(assets, n), make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reset := func(fs, scheme string) func(disk.Device) error {
		return func(d disk.Device) error {
			_, err := ResetAs(d, ResetOptions{Label: "TEST", FS: fs, Scheme: scheme})
			return err
		}
	}
	for name, build := range map[string]func(disk.Device) error{
		"multiboot": func(d disk.Device) error {
			return MakeMultiboot(d, MultibootOptions{Assets: assets, BinDir: t.TempDir()})
		},
		"archiv": func(d disk.Device) error {
			var b bytes.Buffer
			w := tar.NewWriter(&b)
			if err := w.WriteHeader(&tar.Header{Name: "boot/krumm.txt", Size: 1001, Mode: 0o644}); err != nil {
				return err
			}
			if _, err := w.Write(make([]byte, 1001)); err != nil {
				return err
			}
			if err := w.Close(); err != nil {
				return err
			}
			_, _, err := WriteArchive(&b, d, "TEST", nil)
			return err
		},
		"kit":       func(d disk.Device) error { _, err := MakeKit(d, "TEST"); return err },
		"fat32-mbr": reset("fat32", "mbr"),
		"exfat-gpt": reset("exfat", "gpt"),
		"ext4-mbr":  reset("ext4", "mbr"),
	} {
		img := filepath.Join(t.TempDir(), "stick.img")
		if err := os.WriteFile(img, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(img, 200<<20); err != nil {
			t.Fatal(err)
		}
		d, err := disk.Open(img, disk.OpenOptions{Write: true})
		if err != nil {
			t.Fatal(err)
		}
		// Ein altes exFAT genau dort, wo die neue Partition beginnt
		if _, err := ResetAs(d, ResetOptions{Label: "ALT", FS: "exfat", Scheme: "mbr"}); err != nil {
			t.Fatal(err)
		}
		w := &tableLast{Device: d}
		if err := build(w); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !w.shown {
			t.Errorf("%s: keine Partitionstabelle geschrieben", name)
		}
		if len(w.late) > 0 {
			t.Errorf("%s: %d Schreibzugriffe in die schon eingetragene Partition, der erste bei %d", name, len(w.late), w.late[0])
		}
		tab, err := part.Read(d)
		if err != nil || len(tab.Partitions) != 1 {
			t.Errorf("%s: Tabelle danach: %v, %v", name, tab, err)
		}
		d.Close()
	}
}
