package sysrepair

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLinks: Fehlende Verweise entstehen, vorhandene bleiben, und am Ende ist alles wie vorher.
func TestLinks(t *testing.T) {
	dev := t.TempDir()
	uuid := filepath.Join(dev, "disk", "by-uuid")
	if err := os.MkdirAll(uuid, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../alt", filepath.Join(uuid, "a-1")); err != nil {
		t.Fatal(err)
	}
	in := &Inside{}
	err := in.links(dev, Volumes{
		{Ident: Ident{UUID: "a-1", Dev: "/dev/sda1"}},
		{Ident: Ident{UUID: "b-2", PartUUID: "p-2", Dev: "/dev/sda2"}},
		{Ident: Ident{UUID: "../../boese", Dev: "/dev/sda3"}},
		{Ident: Ident{UUID: "c-3", Dev: "/dev/mapper/vg-root"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(filepath.Join(dev, "stdin")); got != "/proc/self/fd/0" {
		t.Errorf("stdin: %q", got)
	}
	for l, want := range map[string]string{"by-uuid/a-1": "../../alt", "by-uuid/b-2": "../../sda2", "by-partuuid/p-2": "../../sda2", "by-uuid/c-3": "../../mapper/vg-root"} {
		if got, _ := os.Readlink(filepath.Join(dev, "disk", l)); got != want {
			t.Errorf("%s: %q statt %q", l, got, want)
		}
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.ReadDir(dev); len(l) != 1 {
		t.Errorf("in /dev übrig: %v", l)
	}
	left, _ := filepath.Glob(filepath.Join(dev, "disk", "*", "*"))
	if len(left) != 1 || filepath.Base(left[0]) != "a-1" {
		t.Errorf("übrig: %v", left)
	}
}

// TestUnsteadyRoot: Ein Startmenü mit /dev/sda3 ist ein Fund, außer der Besitzer will es so.
func TestUnsteadyRoot(t *testing.T) {
	root := t.TempDir()
	put := func(p, s string) {
		f := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := func() bool {
		return strings.Contains(strings.Join(configFaults(root, "/boot/grub"), "\n"), "/dev/sda3")
	}
	put("/boot/vmlinuz-1", "x")
	menu := func(r string) {
		put("/boot/grub/grub.cfg", "menuentry 'x' {\n\tlinux\t/boot/vmlinuz-1 root="+r+" ro\n}\n")
	}
	put("/etc/default/grub", "#GRUB_DISABLE_LINUX_UUID=true\n")
	if menu("/dev/sda3"); !found() {
		t.Error("/dev/sda3 nicht gemeldet")
	}
	for _, r := range []string{"UUID=aa-sda3", "/dev/mapper/vg-sda3", "PARTUUID=x"} {
		if menu(r); len(configFaults(root, "/boot/grub")) != 0 {
			t.Errorf("%s zu Unrecht gemeldet", r)
		}
	}
	menu("/dev/sda3")
	put("/etc/default/grub", "GRUB_DISABLE_LINUX_UUID=true\n")
	if found() {
		t.Error("gemeldet, obwohl der Besitzer es so eingestellt hat")
	}
}

// TestNewGrubDefault liest die neue Datei so ein, wie es grub-mkconfig macht: als sh, das beim ersten Fehler abbricht.
func TestNewGrubDefault(t *testing.T) {
	for _, have := range []bool{true, false} {
		dir := t.TempDir()
		text := strings.NewReplacer("/etc/os-release", dir+"/fehlt", "/usr/lib/os-release", dir+"/os").Replace(newGrubDefault)
		want := "Linux"
		if have {
			want = "Arch Linux"
			if err := os.WriteFile(dir+"/os", []byte("NAME=\"Arch Linux\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(dir+"/grub", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, sh := range [][]string{{"bash", "--posix"}, {"sh"}} {
			out, err := exec.Command(sh[0], append(sh[1:], "-ec", ". "+dir+"/grub; echo \"$GRUB_DISTRIBUTOR\"")...).CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != want {
				t.Errorf("%v: %q %v", sh, out, err)
			}
		}
	}
}
