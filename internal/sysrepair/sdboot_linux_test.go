package sysrepair

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSDBoot: Startprogramm und Einträge von systemd-boot entstehen neu. Fremde Einträge und heile bleiben.
func TestSDBoot(t *testing.T) {
	root := t.TempDir()
	write := func(p string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exe := program(7)
	write(sdbootDir+"/systemd-bootx64.efi", exe)
	write("/etc/os-release", []byte("PRETTY_NAME=\"Arch Linux\"\nID=arch\n"))
	write("/boot/EFI/systemd/systemd-bootx64.efi", []byte("Müll"))
	write("/boot/intel-ucode.img", []byte("u"))
	write("/boot/loader/entries/arch.conf", bytes.Repeat([]byte{0}, 80))
	write("/boot/loader/entries/shell.conf", []byte("title Shell\nefi /shell.efi\n"))
	d := &repair{Options: &Options{Mounted: &Mounted{Root: root, Where: map[string]*Volume{"/": {Ident: Ident{Type: "ext4", UUID: "abc"}}}}}, root: root}
	d.fam = &arch{repair: d}
	var err error
	if d.txn, err = Begin(root, d.Now); err != nil {
		t.Fatal(err)
	}
	defer d.txn.Close()
	if !d.usesSDBoot("/boot") {
		t.Fatal("systemd-boot nicht erkannt")
	}
	if f := d.sdbootFaults("/boot"); len(f) != 3 {
		t.Errorf("vorher: %q", f)
	}
	if err := d.fixSDBoot("/boot"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/boot/EFI/systemd/systemd-bootx64.efi", "/boot/EFI/BOOT/BOOTX64.EFI"} {
		if b, err := os.ReadFile(root + p); err != nil || !bytes.Equal(b, exe) {
			t.Errorf("%s ist nicht das Original (%v)", p, err)
		}
	}
	if _, err := os.Stat(root + "/boot/loader/entries/arch.conf"); err == nil {
		t.Error("der kaputte Eintrag ist noch da")
	}
	if _, err := os.Stat(root + "/boot/loader/entries/shell.conf"); err != nil {
		t.Error("ein fremder Eintrag ist weg")
	}
	if f := d.sdbootFaults("/boot"); len(f) != 1 || !strings.Contains(f[0], "kein Kernel") {
		t.Errorf("ohne Kernel: %q", f)
	}
	write("/boot/vmlinuz-linux", []byte("k"))
	write("/boot/loader/entries/linux.conf", []byte("title Arch\nlinux /vmlinuz-linux\noptions root=UUID=abc rw\n"))
	if f := d.sdbootFaults("/boot"); len(f) != 0 {
		t.Errorf("mit Kernel: %q", f)
	}
	if o := d.sdbootOptions("/boot"); !strings.HasPrefix(o, "root=UUID=abc rw") {
		t.Error(o)
	}
}

func TestStubOK(t *testing.T) {
	root := t.TempDir()
	d := &repair{Options: &Options{Mounted: &Mounted{Root: root, Where: map[string]*Volume{"/": {Ident: Ident{UUID: "abc-1"}}}}}, root: root}
	if d.stubOK("/boot/efi") {
		t.Error("ohne Verweis in Ordnung")
	}
	for _, c := range []struct {
		dir, text string
		want      bool
	}{{"fremd", "search --fs-uuid --set=dev zzz-9\n", false}, {"fedora", "\x00\x00abc-1", false}, {"fedora", "search --fs-uuid --set=dev abc-1\n", true}} {
		if err := os.MkdirAll(root+"/boot/efi/EFI/"+c.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+"/boot/efi/EFI/"+c.dir+"/grub.cfg", []byte(c.text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := d.stubOK("/boot/efi"); got != c.want {
			t.Errorf("%s %q: %v", c.dir, c.text, got)
		}
	}
}
