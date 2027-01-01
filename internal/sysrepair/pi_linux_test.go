package sysrepair

import (
	"bytes"
	"crypto/md5" // #nosec G501 -- so stehen die Prüfsummen in dpkg
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiNames(t *testing.T) {
	for v, want := range map[string][2]string{
		"6.18.65+rpt-rpi-v8":    {"kernel8.img", "initramfs8"},
		"6.18.65+rpt-rpi-2712":  {"kernel_2712.img", "initramfs_2712"},
		"6.18.65+rpt-rpi-v8-rt": {"kernel8_rt.img", "initramfs8_rt"},
		"6.12.1-arm64":          {"", ""},
		"6.1-rpi-v99":           {"", ""},
	} {
		if k, i := piNames(v); k != want[0] || i != want[1] {
			t.Errorf("%s: %s %s", v, k, i)
		}
	}
}

// TestDiversions: Ein Paket darf die Datei eines anderen verlegen. Das ist kein Schaden, und ersetzt wird am neuen Ort.
func TestDiversions(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sum := func(s string) string { return fmt.Sprintf("%x", md5.Sum([]byte(s))) }
	put("/var/lib/dpkg/diversions", "/usr/lib/p/X\n/usr/lib/p/X.orig\nmods\n")
	put("/var/lib/dpkg/info/python.md5sums", sum("original")+"  usr/lib/p/X\n")
	put("/var/lib/dpkg/info/mods.md5sums", sum("eigene")+"  usr/lib/p/X\n"+sum("<serial>")+"  usr/lib/modprobe.d/g_ether.conf\n")
	put("/usr/lib/p/X", "eigene")
	put("/usr/lib/p/X.orig", "original")
	put("/usr/lib/modprobe.d/g_ether.conf", "1234")
	pkgs := []*Installed{{Name: "python"}, {Name: "mods"}}
	if d := VerifyDpkg(root, pkgs, nil); len(d) != 0 {
		t.Fatalf("heil, aber gemeldet: %+v", d)
	}
	put("/usr/lib/p/X.orig", "kaputt")
	put("/usr/lib/modprobe.d/g_ether.conf", "\x00\x01")
	if d := VerifyDpkg(root, pkgs, nil); len(d) != 2 || d[0].Pkg.Name != "python" {
		t.Fatalf("%+v", d)
	}
	v := readDiversions(root)
	if v.path("python", "usr/lib/p/X") != "usr/lib/p/X.orig" || v.path("mods", "usr/lib/p/X") != "usr/lib/p/X" {
		t.Error("falscher Ort")
	}
}

func TestPiCmdline(t *testing.T) {
	root := Ident{Type: "ext4", UUID: "aaaa-bbbb", PartUUID: "22d631a0-02"}
	for _, c := range []struct{ name, in, want string }{
		{"in Ordnung", "console=tty1 root=PARTUUID=22d631a0-02 rootwait\n", ""},
		{"über UUID", "root=UUID=aaaa-bbbb rootwait", ""},
		{"Gerätename", "root=/dev/mmcblk0p2 rootwait", ""}, // ist von hier aus nicht zu beurteilen
		{"fremdes Laufwerk", "console=tty1 root=PARTUUID=11111111-02 quiet rootwait\nzweite Zeile", "console=tty1 root=PARTUUID=22d631a0-02 quiet rootwait\n"},
		{"kein root", "quiet\n", "quiet root=PARTUUID=22d631a0-02 rootwait\n"},
		{"weg", "", "console=serial0,115200 console=tty1 root=PARTUUID=22d631a0-02 rootfstype=ext4 fsck.repair=yes rootwait\n"},
		{"Müll", "root=\x00\xff", "console=serial0,115200 console=tty1 root=PARTUUID=22d631a0-02 rootfstype=ext4 fsck.repair=yes rootwait\n"},
	} {
		got, fault := piCmdline([]byte(c.in), root)
		if got != c.want || (fault == "") != (c.want == "") {
			t.Errorf("%s: %q %q", c.name, got, fault)
		}
	}
}

// TestFixPi: Jede zerstörte Datei der Startpartition kommt aus dem System zurück, eigene Dateien bleiben, und alles lässt
// sich zurücknehmen.
func TestFixPi(t *testing.T) {
	root := t.TempDir()
	put := func(p string, b []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	get := func(p string) string {
		b, err := os.ReadFile(root + p)
		if err != nil {
			return "FEHLT"
		}
		return string(b)
	}
	kernel := func(c string) []byte {
		b := bytes.Repeat([]byte(c), 9000)
		copy(b[56:], "ARM\x64")
		return b
	}
	put("/etc/rpi-issue", []byte("Raspberry Pi"))
	for _, v := range []string{"6.1+rpt-rpi-v8", "6.2+rpt-rpi-v8", "6.2+rpt-rpi-2712"} {
		put("/boot/vmlinuz-"+v, kernel(v[:3]+v[len(v)-1:]))
		put("/boot/initrd.img-"+v, []byte("init"+v))
		put("/usr/lib/modules/"+v+"/modules.dep", nil)
		put("/usr/lib/linux-image-"+v+"/broadcom/bcm2711-rpi-4-b.dtb", []byte("dtb"+v[:3]))
		put("/usr/lib/linux-image-"+v+"/overlays/x.dtbo", []byte("ovl"+v[:3]))
	}
	put(piFirmware+"/start4.elf", []byte("firmware"))
	put(piBoot+"/start4.elf", []byte("müll"))
	put(piBoot+"/config.txt", []byte("# meine\ndtparam=spi=on\n"))
	put(piBoot+"/meins.txt", []byte("bleibt"))
	d := &repair{Options: &Options{Arch: "arm64"}, root: root}
	d.fam = &debian{repair: d}
	if !d.isPi() {
		t.Fatal("nicht als Raspberry Pi erkannt")
	}
	if f := strings.Join(d.piFaults(), "|"); !strings.Contains(f, "7 Dateien") {
		t.Fatal(f)
	}
	var err error
	if d.txn, err = Begin(root, d.Now); err != nil {
		t.Fatal(err)
	}
	if err := d.fixPi(); err != nil {
		t.Fatal(err)
	}
	if f := d.piFaults(); len(f) != 0 {
		t.Error(f)
	}
	for p, want := range map[string]string{
		"/start4.elf": "firmware", "/kernel8.img": string(kernel("6.28")), "/kernel_2712.img": string(kernel("6.22")), "/initramfs8": "init6.2+rpt-rpi-v8",
		"/bcm2711-rpi-4-b.dtb": "dtb6.2", "/overlays/x.dtbo": "ovl6.2", "/config.txt": "# meine\ndtparam=spi=on\n", "/meins.txt": "bleibt",
	} {
		if got := get(piBoot + p); got != want {
			t.Errorf("%s: %.40q", p, got)
		}
	}
	if err := d.txn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(root, d.txn.Dir, ""); err != nil {
		t.Fatal(err)
	}
	if get(piBoot+"/start4.elf") != "müll" || get(piBoot+"/kernel8.img") != "FEHLT" {
		t.Error("nicht zurückgenommen")
	}

	// rpi-update: Zu einer Vorabversion gibt es kein Paket, solange sie heil ist, bleibt sie.
	put(piMarker, []byte("abc"))
	put(piBoot+"/start4.elf", []byte("neuer"))
	for _, c := range d.piCopies() {
		if get(c.dst) == "FEHLT" {
			put(c.dst, kernel("neu"))
		}
	}
	if f := d.piFaults(); len(f) != 0 {
		t.Error(f)
	}
}

// TestFixPiUbuntu: Ubuntu in beiden Bauarten. Eine wartende neue Version in new bleibt unberührt.
func TestFixPiUbuntu(t *testing.T) {
	for _, sub := range []string{"", "/current"} {
		root := t.TempDir()
		put := func(p, b string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(root+p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(root+p, []byte(b), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		get := func(p string) string {
			b, err := os.ReadFile(root + p)
			if err != nil {
				return "FEHLT"
			}
			return string(b)
		}
		kernel := func(c string) string {
			b := bytes.Repeat([]byte(c), 9000)
			copy(b[56:], "ARM\x64")
			return string(b)
		}
		for _, v := range []string{"7.0.0-1017-raspi", "7.0.0-1018-raspi"} {
			put("/boot/vmlinuz-"+v, kernel(v[6:10]))
			put("/boot/initrd.img-"+v, "init"+v)
			put("/usr/lib/modules/"+v+"/modules.dep", "")
			put("/usr/lib/firmware/"+v+"/device-tree/broadcom/bcm2711-rpi-4-b.dtb", "dtb"+v)
			put("/usr/lib/firmware/"+v+"/device-tree/overlays/x.dtbo", "ovl"+v)
		}
		put("/usr/lib/linux-firmware-raspi/start4.elf", "firmware")
		if sub != "" {
			put("/usr/share/flash-kernel/functions-piboot", "")
			put(piBoot+"/new/vmlinuz", "wartet")
		}
		d := &repair{Options: &Options{Arch: "arm64"}, root: root}
		d.fam = &debian{repair: d}
		if !d.isPi() || d.piDir() != piBoot+sub {
			t.Fatalf("%q: nicht erkannt, %s", sub, d.piDir())
		}
		fix := func() {
			t.Helper()
			var err error
			if d.txn, err = Begin(root, d.Now); err != nil {
				t.Fatal(err)
			}
			d.piGuarded = false
			if err := d.fixPi(); err != nil {
				t.Fatal(err)
			}
			if err := d.txn.Close(); err != nil {
				t.Fatal(err)
			}
			if f := d.piFaults(); len(f) != 0 {
				t.Errorf("%q: %v", sub, f)
			}
		}
		fix() // alles weg
		dir := piBoot + sub
		for p, want := range map[string]string{
			piBoot + "/start4.elf": "firmware", dir + "/vmlinuz": kernel("1018"), dir + "/initrd.img": "init7.0.0-1018-raspi",
			dir + "/bcm2711-rpi-4-b.dtb": "dtb7.0.0-1018-raspi", dir + "/overlays/x.dtbo": "ovl7.0.0-1018-raspi",
		} {
			if got := get(p); got != want {
				t.Errorf("%q %s: %.40q", sub, p, got)
			}
		}
		if c := get(piBoot + "/config.txt"); strings.Contains(c, "os_prefix=current/") != (sub != "") || d.piDir() != dir {
			t.Errorf("%q: %s", sub, c)
		}
		if sub != "" && (get(dir+"/state") != "good\n" || get(piBoot+"/new/vmlinuz") != "wartet" || get(piBoot+"/autoboot.txt") == "FEHLT") {
			t.Error("Vermerk, autoboot.txt oder wartender Kernel stimmt nicht")
		}

		// Auf der Startpartition läuft noch der ältere Kernel: Das ist in Ordnung, und nur seine Dateien zählen.
		put(dir+"/vmlinuz", kernel("1017"))
		put(dir+"/initrd.img", "init7.0.0-1017-raspi")
		put(dir+"/overlays/x.dtbo", "ovl7.0.0-1017-raspi")
		put(dir+"/bcm2711-rpi-4-b.dtb", "müll")
		fix()
		if get(dir+"/vmlinuz") != kernel("1017") || get(dir+"/bcm2711-rpi-4-b.dtb") != "dtb7.0.0-1017-raspi" {
			t.Errorf("%q: älterer Kernel nicht geachtet", sub)
		}
	}
}
