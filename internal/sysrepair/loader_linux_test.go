package sysrepair

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoaderUndo(t *testing.T) {
	root, dev := t.TempDir(), filepath.Join(t.TempDir(), "laufwerk")
	old := bytes.Repeat([]byte("alt!"), 4096)
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dev, old, 0o600); err != nil {
		t.Fatal(err)
	}
	put("/boot/grub/grub.cfg", "alt")
	put("/boot/grub/i386-pc/a.mod", "a")
	put("/boot/vmlinuz", "bleibt")
	before := snapshot(t, root+"/boot")
	x, err := Begin(root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // beim zweiten Mal darf die erste Sicherung nicht verloren gehen
		if err := x.guardTree("/boot/grub"); err != nil {
			t.Fatal(err)
		}
		put("/boot/grub/grub.cfg", "neu")
	}
	put("/boot/grub/neu/tief/b.mod", "b")
	os.Remove(root + "/boot/grub/i386-pc/a.mod")
	for _, a := range []Area{{0, 440}, {512, 4096}} {
		if err := x.guardArea(dev, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dev, append(bytes.Repeat([]byte("NEU"), 1536), old[4608:]...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(root, x.Dir, ""); err == nil {
		t.Fatal("ohne Laufwerk darf nichts halb zurückgenommen werden")
	}
	if _, err := Undo(root, x.Dir, dev); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, root+"/boot"); got != before {
		t.Errorf("vorher:\n%s\nnachher:\n%s", before, got)
	}
	b, _ := os.ReadFile(dev)
	if !bytes.Equal(b[:440], old[:440]) || !bytes.Equal(b[512:], old[512:]) {
		t.Error("Startbereich ist nicht zurück")
	}
	if bytes.Equal(b[440:512], old[440:512]) { // Partitionstabelle: gehört nicht zur Sicherung und bleibt, wie sie jetzt ist
		t.Error("Partitionstabelle wurde angefasst")
	}
}

func TestGrubConfig(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/boot/grub", 0o755)
	os.WriteFile(root+"/boot/vmlinuz-1", []byte("k"), 0o644)
	os.WriteFile(root+"/boot/initrd-1", []byte("k"), 0o644)
	for _, c := range []struct{ cfg, want string }{
		{"menuentry 'a' {\n linux /boot/vmlinuz-1 root=/dev/x /weg\n initrd /boot/initrd-1\n}", ""},
		{"menuentry 'a' {\n linuxefi /vmlinuz-1 ro\n initrdefi /initrd-1\n}", ""},         // eigenes /boot
		{"menuentry 'a' {\n linux /@/boot/vmlinuz-1 ro\n initrd /@/boot/initrd-1\n}", ""}, // btrfs
		{"menuentry 'a' {\n linux /boot/vmlinuz-2 ro\n initrd /boot/initrd-1\n}", "vmlinuz-2"},
		{"menuentry 'a' {\n}", "kein Kernel"},
		{"menuentry 'a' {\n linux /boot/vmlinuz-1 ro\n}\n### BEGIN /etc/grub.d/30_os-prober ###\nmenuentry 'Zweites' {\n linux /boot/vmlinuz-fremd root=/dev/sdb1\n}\n### END /etc/grub.d/30_os-prober ###\n", ""},
		{"### BEGIN /etc/grub.d/30_os-prober ###\nmenuentry 'Zweites' {\n linux /boot/vmlinuz-1\n}\n### END /etc/grub.d/30_os-prober ###\n", "kein Kernel"},
		{"\x00\xffmenuentry", "beschädigt"},
	} {
		os.WriteFile(root+"/boot/grub/grub.cfg", []byte(c.cfg), 0o644)
		got := strings.Join(configFaults(root, "/boot/grub"), "; ")
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%q: %s", c.cfg, got)
		}
	}
}

func TestTargets(t *testing.T) {
	grub, win := []byte("xGRUB x"), []byte("BOOTMGR is missing")
	two := []Area{{0, 440}, {512, 1 << 20}}
	none := func(string) bool { return false }
	is := func(n string) func(string) bool { return func(s string) bool { return s == n } }
	for i, c := range []struct {
		cpu        machine
		l          Layout
		pkg, dir   func(string) bool
		bios, uefi bool
	}{
		{amd64, Layout{"mbr", "", grub, two}, none, none, true, false},
		{amd64, Layout{"mbr", "", win, two}, is("grub-pc"), none, true, false},
		{amd64, Layout{"gpt", "/boot/efi", win, two[:1]}, is("grub-efi-amd64"), none, false, true}, // Windows daneben
		{amd64, Layout{"mbr", "/boot/efi", win, two}, none, none, false, true},
		{amd64, Layout{"gpt", "/boot/efi", win, two}, none, none, true, true},
		{amd64, Layout{"gpt", "", win, two[:1]}, none, is("i386-pc"), false, false},
		{arm64, Layout{"gpt", "/boot/efi", win, two}, is("grub-efi-arm64"), none, false, true},
		{arm64, Layout{"mbr", "", grub, two}, none, none, false, false}, // ARM kennt kein BIOS
	} {
		if b, u := c.l.Targets(c.cpu, c.pkg, c.dir); b != c.bios || u != c.uefi {
			t.Errorf("%d: bios %v uefi %v", i, b, u)
		}
	}
}

// TestGrubModules: openSUSE hat die Teile von GRUB unter /usr/share/grub2, alle anderen unter /usr/lib/grub.
func TestGrubModules(t *testing.T) {
	for _, dir := range []string{"/usr/lib/grub", "/usr/share/grub2"} {
		root := t.TempDir()
		for _, d := range []string{dir, "/boot/grub2"} {
			os.MkdirAll(root+d+"/i386-pc", 0o755)
		}
		os.WriteFile(root+dir+"/i386-pc/ext2.mod", []byte("gut"), 0o644)
		os.WriteFile(root+"/boot/grub2/i386-pc/ext2.mod", []byte("gut"), 0o644)
		if len(grubModules(root, "i386-pc")) != 1 || grubModules(root, "x86_64-efi") != nil {
			t.Errorf("%s: nicht gefunden", dir)
		}
		if f := moduleFaults(root, "/boot/grub2", "i386-pc"); len(f) != 0 {
			t.Errorf("%s: %v", dir, f)
		}
		os.WriteFile(root+"/boot/grub2/i386-pc/ext2.mod", []byte("Müll"), 0o644)
		if f := moduleFaults(root, "/boot/grub2", "i386-pc"); len(f) != 1 {
			t.Errorf("%s: Schaden nicht gemeldet", dir)
		}
	}
}
