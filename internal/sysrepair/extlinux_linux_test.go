package sysrepair

import (
	"strings"
	"testing"
	"time"
)

const extDefaults = "overwrite=1\ndefault_kernel_opts=\"quiet\"\nmodules=sd-mod,usb-storage,ext4\nroot=\nverbose=0\ndefault=lts\n"

// TestExtSettings: Die Vorlage aus dem Paket nennt kein System. update-extlinux nähme dann den Gerätenamen aus dem
// Rettungssystem, und der Kernel fände am eigenen Rechner nichts.
func TestExtSettings(t *testing.T) {
	vol := &Volume{Ident: Ident{Dev: "/dev/vdb2", UUID: "aaaa-1111", Type: "ext4"}}
	for _, c := range []struct{ name, old, want, keep string }{
		{"Vorlage", extDefaults, "root=UUID=aaaa-1111", "rootfstype=ext4"},
		{"zerstört", "\x00\xff\x01", "root=UUID=aaaa-1111", "rootfstype=ext4"},
		{"gut", strings.Replace(extDefaults, "root=", "root=UUID=aaaa-1111", 1), "root=UUID=aaaa-1111", "verbose=0"},
		{"anderes System", strings.Replace(strings.Replace(extDefaults, "root=", "root=UUID=bbbb", 1), "quiet", "console=ttyS0", 1), "root=UUID=aaaa-1111", "console=ttyS0"},
		{"eigene Einstellungen ohne System", strings.Replace(extDefaults, "quiet", "console=ttyS0", 1), "root=UUID=aaaa-1111", "console=ttyS0"},
		{"eigener Gerätename", strings.Replace(extDefaults, "root=", "root=/dev/mapper/root", 1), "root=/dev/mapper/root", "verbose=0"},
	} {
		root := t.TempDir()
		lay(t, root, map[string]string{extSource[1:]: c.old})
		txn, err := Begin(root, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		d := &repair{Options: &Options{Mounted: &Mounted{Root: root, Where: map[string]*Volume{"/": vol}}, Log: func(string, ...any) {}}, root: root, txn: txn}
		d.fam = &alpine{repair: d}
		if err := d.extSettings(); err != nil {
			t.Fatal(c.name, err)
		}
		b, err := readFile(root, extSource)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count("\n"+string(b), "\nroot="); n != 1 || !strings.Contains(string(b), "\n"+c.want+"\n") || !strings.Contains(string(b), c.keep) {
			t.Errorf("%s:\n%s", c.name, b)
		}
		if c.name == "gut" && string(b) != c.old {
			t.Error("gute Datei verändert")
		}
	}
}

// TestExtMenuRoot: Ein Startmenü, das den Kernel zum falschen System schickt, ist ein Schaden.
func TestExtMenuRoot(t *testing.T) {
	entry := func(r string) string {
		return "LABEL x\n  LINUX vmlinuz-lts\n  INITRD initramfs-lts\n  APPEND " + r + " quiet\n"
	}
	for _, c := range []struct {
		menu string
		bad  bool
	}{
		{entry("root=UUID=aaaa-1111"), false},
		{entry("root=/dev/sda2"), false}, // von hier aus nicht zu beurteilen
		{entry("root=UUID=bbbb"), true},
		{entry("modules=ext4"), true},
		{entry("root=UUID=bbbb") + entry("root=UUID=aaaa-1111"), false},
	} {
		root := t.TempDir()
		lay(t, root, map[string]string{"boot/vmlinuz-lts": "x", "boot/initramfs-lts": "x", "boot/extlinux.conf": c.menu})
		d := &repair{Options: &Options{Mounted: &Mounted{Where: map[string]*Volume{"/": {Ident: Ident{UUID: "aaaa-1111"}}}}}, root: root}
		if f := d.extMenu(); (len(f) > 0) != c.bad {
			t.Errorf("%q: %q", c.menu, f)
		}
	}
}
