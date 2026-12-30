package sysrepair

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Zerstörte fstab: Die neue nennt auch /home und den Auslagerungsspeicher.
func TestLostFstab(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("braucht root")
	}
	for _, p := range []string{"mkfs.btrfs", "btrfs", "mkfs.ext4"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " fehlt")
		}
	}
	dir := t.TempDir()
	run := func(a ...string) string {
		t.Helper()
		b, err := exec.Command(a[0], a[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", a, err, b)
		}
		return string(b)
	}
	image := func(n string, mb int64) string {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(p, mb<<20); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fill := func(img, script string) {
		t.Helper()
		m := filepath.Join(dir, "m")
		os.MkdirAll(m, 0o755)
		if b, err := exec.Command("mount", "-o", "loop", img, m).CombinedOutput(); err != nil {
			t.Skipf("einhängen geht hier nicht: %s", b)
		}
		defer run("umount", m)
		run("sh", "-ec", "cd "+m+"; "+script)
	}
	sys := "mkdir -p R/etc/default R/home R/boot R/var/lib/dpkg R/var/log R/usr/lib/systemd R/usr/share R/usr/local; echo ID=test > R/usr/lib/os-release; echo x > R/etc/passwd; "
	find := func(imgs ...string) string {
		t.Helper()
		vs, err := Scan(imgs, true)
		if err != nil {
			t.Fatal(err)
		}
		defer vs.Close()
		l, err := FindSystems(vs, dir)
		if err != nil || len(l) == 0 {
			t.Fatalf("kein System: %v", err)
		}
		at := filepath.Join(dir, "sys")
		os.MkdirAll(at, 0o755)
		m, err := Mount(l[0], vs, at, false)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		for _, n := range m.Notes {
			if strings.Contains(n, "/boot/grub2/i386-pc") { // beim Lesen legt fpt den Ordner nicht an
				m.Notes = m.Notes[1:]
			}
		}
		if len(m.Notes) > 0 {
			t.Errorf("Hinweise: %v", m.Notes)
		}
		return string(NewFstab(m.Idents(), m.sub, m.lost))
	}
	want := func(f string, lines ...string) {
		t.Helper()
		for _, l := range lines {
			if !strings.Contains(strings.ReplaceAll(f, "\t", " "), l) {
				t.Errorf("„%s“ fehlt in\n%s", l, f)
			}
		}
	}

	ubuntu := image("ubuntu", 200)
	run("mkfs.btrfs", "-q", ubuntu)
	fill(ubuntu, "btrfs subvolume create @; btrfs subvolume create @home; "+strings.ReplaceAll(sys, "R/", "@/"))
	want(find(ubuntu), " / btrfs defaults,subvol=@ ", " /home btrfs defaults,subvol=@home ")

	suse := image("suse", 200)
	run("mkfs.btrfs", "-q", suse)
	r := "@/.snapshots/1/snapshot"
	fill(suse, "btrfs subvolume create @; btrfs subvolume create @/.snapshots; mkdir @/.snapshots/1 @/usr; btrfs subvolume create "+r+
		"; btrfs subvolume create @/home; btrfs subvolume create @/usr/local; mkdir -p @/boot/grub2; btrfs subvolume create @/boot/grub2/i386-pc; "+strings.ReplaceAll(sys, "R/", r+"/")+
		"btrfs subvolume set-default "+r)
	f := find(suse)
	want(f, " / btrfs defaults ", " /boot/grub2/i386-pc btrfs defaults,subvol=@/boot/grub2/i386-pc ", " /home btrfs defaults,subvol=@/home ", " /usr/local btrfs defaults,subvol=@/usr/local ")

	root, home := image("root", 60), image("home", 60)
	run("mkfs.ext4", "-q", root)
	run("mkfs.ext4", "-q", home)
	fill(root, strings.ReplaceAll(sys, "R/", "./"))
	fill(home, "mkdir ich; touch ich/.bashrc")
	want(find(root, home), " / ext4 defaults 0 1", " /home ext4 defaults ")
}

func TestLostSwap(t *testing.T) {
	root := &Volume{Disk: "a", Ident: Ident{Type: "ext4", UUID: "1"}}
	m := &Mounted{Root: t.TempDir(), Vols: Volumes{root, {Disk: "a", Ident: Ident{Type: "Linux-Swap", UUID: "2"}}, {Disk: "b", Ident: Ident{Type: "Linux-Swap", UUID: "3"}}}}
	l, err := m.lostEntries(root, "")
	if err != nil || len(l) != 1 || l[0].Spec != "UUID=2" || l[0].Dir != "none" || l[0].Type != "swap" {
		t.Errorf("%v %v", l, err)
	}
}

func TestMountedSubvol(t *testing.T) {
	info := `60 28 0:49 /@ /mnt/x ro,relatime - btrfs /dev/a ro
61 28 0:49 /@/.snapshots/1/snapshot /mnt/mein\040System ro - btrfs /dev/a ro
62 28 0:49 / /mnt/ganz ro - btrfs /dev/a ro
63 28 8:1 /@ /mnt/ext ro - ext4 /dev/b ro`
	for dir, want := range map[string]string{"/mnt/x": "/@", "/mnt/mein System": "/@/.snapshots/1/snapshot", "/mnt/ganz": "", "/mnt/ext": "", "/mnt": ""} {
		if got := mountedSubvol(info, dir); got != want {
			t.Errorf("%s: %q statt %q", dir, got, want)
		}
	}
}

func TestSnapshotBooting(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	rel := func(s string) {
		if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := &repair{root: root, Options: &Options{}}
	d.Mounted = &Mounted{Where: map[string]*Volume{"/": {Ident: Ident{Type: "btrfs"}}}}
	rel("ID=opensuse-leap\nID_LIKE=\"suse opensuse\"\n")
	if !strings.Contains(d.snapshotBooting(), "BOOTING=\"true\"") {
		t.Error("openSUSE auf btrfs braucht den Schalter")
	}
	d.Mounted.sub = "@"
	if d.snapshotBooting() != "" {
		t.Error("nicht das voreingestellte Subvolume")
	}
	d.Mounted.sub = ""
	rel("ID=ubuntu\n")
	if d.snapshotBooting() != "" {
		t.Error("nur openSUSE")
	}
}
