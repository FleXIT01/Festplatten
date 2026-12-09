package usb

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

func fatStick(t *testing.T, files ...string) disk.Device {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.img")
	os.WriteFile(p, make([]byte, 72<<20), 0o644)
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, n := range files {
		tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: 1})
		tw.Write([]byte("x"))
	}
	tw.Close()
	d, err := disk.Open(p, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, _, err := WriteArchive(&b, d, "T", nil); err != nil {
		t.Fatal(err)
	}
	return d
}

// Startprüfung: je Zielgerät die richtigen Startdateien verlangen.
func TestCheckBoot(t *testing.T) {
	cases := []struct {
		files      []string
		arch, kind string
		ok         bool
	}{
		{[]string{"config.txt", "start4.elf", "kernel8.img"}, "arm64", "img", true},
		{[]string{"config.txt", "kernel_2712.img"}, "arm64", "img", true}, // Pi 5 ohne start*.elf
		{[]string{"config.txt"}, "arm64", "img", false},                   // Firmware fehlt
		{[]string{"readme.txt"}, "armhf", "tar", false},
		{[]string{"efi/boot/bootaa64.efi"}, "arm64", "iso", true},  // Kleinschreibung (Debian)
		{[]string{"EFI/BOOT/BOOTAA64.EFI"}, "amd64", "iso", false}, // falsche Architektur
		{[]string{"EFI/BOOT/BOOTX64.EFI"}, "amd64", "iso", true},
		{[]string{"boot/vmlinuz"}, "amd64", "iso", false},
	}
	for _, c := range cases {
		r, err := CheckBoot(fatStick(t, c.files...))
		if err != nil {
			t.Fatal(err)
		}
		lines, ok := r.Summary(c.arch, c.kind)
		if ok != c.ok {
			t.Errorf("%v %s/%s: ok=%v, erwartet %v (%v)", c.files, c.arch, c.kind, ok, c.ok, lines)
		}
		if r.Table != "mbr" || r.FATParts != 1 {
			t.Errorf("%v: Tabelle %s, FAT %d", c.files, r.Table, r.FATParts)
		}
	}
}
