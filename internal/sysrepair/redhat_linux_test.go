package sysrepair

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flexit01/festplatten/internal/pkgfile"
)

func TestRPMOwnsKernel(t *testing.T) {
	d := &redhat{}
	for _, c := range []struct {
		name, ver, arch, kernel string
		want                    bool
	}{
		{"kernel-core", "6.11.4-301.fc41", "x86_64", "6.11.4-301.fc41.x86_64", true},
		{"kernel", "1:6.1.193-244.422.amzn2023", "x86_64", "6.1.193-244.422.amzn2023.x86_64", true},
		{"kernel", "6.6.165.2-1.azl3", "x86_64", "6.6.165.2-1.azl3", true},
		{"kernel-default", "6.4.0-150600.23.25.1", "x86_64", "6.4.0-150600.23.25-default", true},
		{"kernel-default", "6.4.0-150600.23.251.1", "x86_64", "6.4.0-150600.23.25-default", false},
		{"kernel-core", "6.11.5-300.fc41", "x86_64", "6.11.4-301.fc41.x86_64", false},
		{"glibc", "6.11.4-301.fc41", "x86_64", "6.11.4-301.fc41.x86_64", false},
	} {
		if got := d.ownsKernel(&Installed{Name: c.name, Version: c.ver, Arch: c.arch}, c.kernel); got != c.want {
			t.Errorf("%s %s / %s: %v", c.name, c.ver, c.kernel, got)
		}
	}
}

// TestBLSEntries: Fehlende und kaputte Einträge entstehen neu, heile und fremde bleiben, wie sie sind.
func TestBLSEntries(t *testing.T) {
	for name, c := range map[string]struct {
		sub, linux string
		boot       bool
	}{"eigenes /boot": {"", "/vmlinuz-1.0-1.x86_64", true}, "btrfs": {"root", "/root/boot/vmlinuz-1.0-1.x86_64", false}, "einfach": {"", "/boot/vmlinuz-1.0-1.x86_64", false}} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			put := func(p, s string) {
				if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(root+p, []byte(s), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			put("/etc/default/grub", "GRUB_ENABLE_BLSCFG=true\nGRUB_CMDLINE_LINUX=\"rhgb quiet\"\n")
			put("/etc/os-release", "NAME=Test\nID=fedora\nVERSION=1\n")
			vol := &Volume{Ident: Ident{Type: "ext4", UUID: "abc"}}
			m := &Mounted{Root: root, sub: c.sub, Where: map[string]*Volume{"/": vol}}
			if c.boot {
				m.Where["/boot"] = &Volume{Ident: Ident{Type: "ext4", UUID: "def"}}
			}
			d := &repair{Options: &Options{Mounted: m}, root: root}
			d.fam = &redhat{repair: d}
			var err error
			if d.txn, err = Begin(root, d.Now); err != nil {
				t.Fatal(err)
			}
			defer d.txn.Close()
			k := &Kernel{Version: "1.0-1.x86_64", Image: "/boot/vmlinuz-1.0-1.x86_64", Initrd: "/boot/initramfs-1.0-1.x86_64.img"}
			put(k.Image, "k")
			put(k.Initrd, "i")
			if err := d.writeBLS(k); err != nil {
				t.Fatal(err)
			}
			f, got := blsFor(root, k.Version)
			if f == "" || got["linux"] != c.linux || !strings.HasPrefix(got["options"], "root=UUID=abc ro") || !strings.HasSuffix(got["options"], "rhgb quiet") {
				t.Errorf("%s %v", f, got)
			}
			if c.sub != "" && !strings.Contains(got["options"], "rootflags=subvol="+c.sub) {
				t.Error(got["options"])
			}
			if !c.boot && !blsOK(root, got) {
				t.Error("der neue Eintrag gilt als kaputt")
			}
		})
	}
}

func TestRPMFlags(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/usr/lib/modules/1", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"/a", "/b", "/usr/lib/modules/1/modules.dep"} {
		if err := os.WriteFile(root+f, []byte("anders"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := func(p string, varies bool) pkgfile.RPMFile {
		return pkgfile.RPMFile{Path: p, Mode: 0x8000, Digest: strings.Repeat("0", 64), Algo: 8, Varies: varies}
	}
	p := &pkgfile.InstalledRPM{Files: []pkgfile.RPMFile{file("a", false), file("b", true), file("usr/lib/modules/1/modules.dep", false)}}
	d := VerifyRPM(root, []*pkgfile.InstalledRPM{p})
	if len(d) != 1 || len(d[0].Files) != 1 || d[0].Files[0] != "a" {
		t.Errorf("%+v", d)
	}
}

// TestPackagedEFI: Fedora 45 liefert die Startprogramme unter /usr/lib/efi. Was auf der EFI-Partition schon stimmt, bleibt.
func TestPackagedEFI(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for p, s := range map[string]string{"grub2/1:2.12-1/EFI/fedora/grubx64.efi": "grub", "grub2/1:2.12-1/EFI/fedora/grub.cfg": "nicht mitnehmen",
		"grub2/1:2.12-1/EFI/fedora/tief/x.efi": "nicht mitnehmen", "shim/16-1/EFI/BOOT/BOOTX64.EFI": "shim", "shim/16-1/EFI/fedora/BOOTX64.CSV": "csv"} {
		put("/usr/lib/efi/"+p, s)
	}
	put("/boot/efi/EFI/fedora/grubx64.efi", "Müll")
	put("/boot/efi/EFI/BOOT/BOOTX64.EFI", "shim")
	put("/boot/efi/EFI/Microsoft/Boot/bootmgfw.efi", "windows")
	txn, err := Begin(root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer txn.Close()
	d := &redhat{repair: &repair{Options: &Options{}, root: root, txn: txn}}
	if err := d.packagedEFI("/boot/efi"); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	filepath.Walk(root+"/boot/efi", func(p string, i os.FileInfo, err error) error {
		if err == nil && i.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			got[strings.TrimPrefix(p, root+"/boot/efi/EFI/")] = string(b)
		}
		return nil
	})
	want := map[string]string{"fedora/grubx64.efi": "grub", "fedora/BOOTX64.CSV": "csv", "BOOT/BOOTX64.EFI": "shim", "Microsoft/Boot/bootmgfw.efi": "windows"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	d.Mounted = &Mounted{Where: map[string]*Volume{"/boot/efi": {Ident: Ident{Type: "FAT32"}}, "/": {Ident: Ident{Type: "ext4"}}}}
	if !d.onFAT("boot/efi/EFI/x") || !d.onFAT("/boot/efi") || d.onFAT("/boot/efi2") || d.onFAT("/etc/x") {
		t.Error("onFAT")
	}
}
