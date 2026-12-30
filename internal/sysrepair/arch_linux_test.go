package sysrepair

import (
	"os"
	"testing"
)

func TestArchOwnsKernel(t *testing.T) {
	d := &arch{db: []*PacmanPkg{{Installed: Installed{Name: "linux612"}, Files: []mtreeEntry{{path: "usr/lib/modules/6.12.122-1-MANJARO/pkgbase"}}}}}
	for _, c := range []struct {
		name, ver, kernel string
		want              bool
	}{
		{"linux", "6.12.1.arch1-1", "6.12.1-arch1-1", true},
		{"linux-lts", "6.6.63-1", "6.6.63-1-lts", true},
		{"linux-zen", "6.12.1.zen1-1", "6.12.1-zen1-1-zen", true},
		{"linux-hardened", "6.11.10.hardened1-1", "6.11.10-hardened1-1-hardened", true},
		{"linux", "6.12.1.arch1-1", "linux", true},
		{"linux", "6.12.2.arch1-1", "6.12.1-arch1-1", false},
		{"linux", "6.6.63-1", "6.6.63-1-lts", false},
		{"linux-headers", "6.12.1.arch1-1", "6.12.1-arch1-1", false},
		{"linux612", "6.12.122-1", "6.12-x86_64", true}, // Manjaro
		{"linux612", "6.12.122-1", "6.12.122-1-MANJARO", true},
		{"linux61", "6.1.160-1", "6.12.122-1-MANJARO", false},
		{"linux61", "6.1.160-1", "6.12-x86_64", false},
		{"linux61", "6.1.160-1", "6.1-x86_64", true},
		{"linux-firmware", "20241111-1", "6.12.1-arch1-1", false},
	} {
		if got := d.ownsKernel(&Installed{Name: c.name, Version: c.ver}, c.kernel); got != c.want {
			t.Errorf("%s %s / %s: %v", c.name, c.ver, c.kernel, got)
		}
	}
}

// TestManjaroKernelName: Die Datei in /boot heißt nach „kernelbase“, nicht nach dem Paket.
func TestManjaroKernelName(t *testing.T) {
	root := t.TempDir()
	mod := root + "/lib/modules/6.12.122-1-MANJARO/"
	for _, d := range []string{mod, root + "/boot"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, s := range map[string]string{mod + "pkgbase": "linux612\n", mod + "kernelbase": "6.12-x86_64\n", root + "/boot/vmlinuz-6.12-x86_64": "x", root + "/boot/initramfs-6.12-x86_64.img": "x"} {
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ks := Kernels(root)
	if len(ks) != 1 || ks[0].Version != "6.12.122-1-MANJARO" || ks[0].Image != "/boot/vmlinuz-6.12-x86_64" || ks[0].Initrd != "/boot/initramfs-6.12-x86_64.img" || ks[0].name != "6.12-x86_64" {
		t.Errorf("%d Kernel, %+v", len(ks), ks[0])
	}
}
