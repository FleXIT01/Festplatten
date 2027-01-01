package usb

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/part"
	"github.com/flexit01/festplatten/internal/testutil"
	"github.com/flexit01/festplatten/internal/ui"
)

// testISO baut ein kleines ISO mit den angegebenen Dateien.
func testISO(t *testing.T, name string, files map[string]string, args ...string) string {
	t.Helper()
	testutil.Need(t, "genisoimage")
	src := t.TempDir()
	for n, b := range files {
		p := filepath.Join(src, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	iso := filepath.Join(t.TempDir(), name)
	args = append(append([]string{"-quiet", "-R", "-J"}, args...), "-o", iso, src)
	if out, err := exec.Command("genisoimage", args...).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return iso
}

func linuxISO(t *testing.T, name string) string {
	return testISO(t, name, map[string]string{"boot/grub/grub.cfg": "menuentry x {}", "kern": name + strings.Repeat("k", 1500000)})
}

var windowsFiles = map[string]string{"bootmgr": "bootmgr", "sources/boot.wim": "pe", "sources/install.wim": "win",
	"efi/boot/bootx64.efi": "microsoft", "efi/microsoft/boot/bcd": "bcd"}

func TestMultibootSystems(t *testing.T) {
	ui.Quiet = true
	assets, _ := multibootAssets(t)
	isos := []string{linuxISO(t, "Alpha.iso"), testISO(t, "Win'11.iso", windowsFiles, "-udf"), linuxISO(t, "Beta.iso"), linuxISO(t, "Gamma.iso"), linuxISO(t, "Delta.iso")}
	var list []System
	for _, iso := range isos {
		s, err := SystemFromISO(iso)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, s)
	}
	img := filepath.Join(t.TempDir(), "stick.img")
	if err := os.WriteFile(img, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(img, 400<<20); err != nil {
		t.Fatal(err)
	}
	d, err := disk.Open(img, disk.OpenOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	w := &tableLast{Device: d}
	if err := MakeMultiboot(w, MultibootOptions{Assets: assets, BinDir: t.TempDir(), Systems: list}); err != nil {
		t.Fatal(err)
	}
	if len(w.late) > 0 {
		t.Errorf("%d Schreibzugriffe nach dem Eintragen der Partitionen", len(w.late))
	}
	tab, err := part.Read(d)
	if err != nil {
		t.Fatal(err)
	}
	var parts []part.Partition
	for _, p := range tab.Partitions {
		if p.Type != 0x0F { // die erweiterte Partition ist nur die Hülle der logischen
			parts = append(parts, p)
		}
	}
	if len(parts) != 5 {
		t.Fatalf("Partitionen: %+v", parts)
	}
	// Jedes ISO liegt unverändert in seiner Partition
	for i, n := range []int{0, 2, 3, 4} {
		want, err := os.ReadFile(isos[n])
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(want))
		if _, err := d.ReadAt(got, int64(parts[i+1].StartLBA)*512); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s ist auf dem Stick verändert (%v)", filepath.Base(isos[n]), err)
		}
	}
	_, files := stickFiles(t, d)
	cfg := string(files["/boot/grub/grub.cfg"])
	// Ab der vierten Partition sind es logische, GRUB zählt sie ab 5
	for _, want := range []string{"menuentry 'Alpha' {\n  set root=\"$fpt_disk,msdos2\"", "menuentry 'Beta' {\n  set root=\"$fpt_disk,msdos3\"",
		"menuentry 'Gamma' {\n  set root=\"$fpt_disk,msdos5\"", "menuentry 'Delta' {\n  set root=\"$fpt_disk,msdos6\"", "menuentry 'Win11' {\n  set root=\"$fpt_disk,msdos1\"", "for iso in /iso/"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("im Startmenü fehlt %q", want)
		}
	}
	for p, want := range map[string]string{"/efi/boot/bootx64.efi": "shim", "/efi/microsoft/boot/bootmgfw.efi": "microsoft", "/bootmgr": "bootmgr", "/sources/install.wim": "win"} {
		if string(files[p]) != want {
			t.Errorf("%s: %q statt %q", p, files[p], want)
		}
	}
}

func TestMultibootSystemErrors(t *testing.T) {
	ui.Quiet = true
	assets, _ := multibootAssets(t)
	if _, err := SystemFromISO(testISO(t, "leer.iso", map[string]string{"a": "b"})); err == nil {
		t.Error("ISO ohne Startmenü angenommen")
	}
	none := filepath.Join(t.TempDir(), "kein.iso")
	os.WriteFile(none, randomImage(1<<20), 0o644)
	if _, err := SystemFromISO(none); err == nil {
		t.Error("Datei ohne ISO angenommen")
	}
	lin, err := SystemFromISO(linuxISO(t, "A.iso"))
	if err != nil {
		t.Fatal(err)
	}
	win := System{Title: "W", Size: 1 << 20, Windows: "w.iso"}
	if err := CheckSystems(1<<40, []System{win, win}); err == nil {
		t.Error("zwei Windows angenommen")
	}
	// Debian-Installer: nach vorne, und nie zwei davon; dasselbe bei Debian Live
	deb := func(n, extra string) System {
		s, err := SystemFromISO(testISO(t, n+".iso", map[string]string{"boot/grub/grub.cfg": "x", ".disk/info": n, extra: "x"}))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	inst, inst2 := deb("debian", ".disk/udeb_include"), deb("kali", ".disk/udeb_include")
	live, live2 := deb("gnome", "live/filesystem.squashfs"), deb("kde", "live/filesystem.squashfs")
	if CheckSystems(1<<40, []System{inst, lin, inst2}) == nil || CheckSystems(1<<40, []System{live, live2}) == nil {
		t.Error("Systeme angenommen, die einander stören")
	}
	mix := []System{lin, live, inst}
	if err := CheckSystems(1<<40, mix); err != nil {
		t.Error(err)
	}
	if o := bootOrder(mix); o[0].Title != "debian" || o[1].Title != "A" || o[2].Title != "gnome" || mix[0].Title != "A" {
		t.Errorf("Reihenfolge %v", o)
	}
	// Zu kleiner Stick: nichts darf verändert sein
	d := usedStick(96 << 20)
	if err := MakeMultiboot(d, MultibootOptions{Assets: assets, Systems: []System{lin}}); err == nil || d.Data[0] != 0xA5 {
		t.Errorf("zu kleiner Stick: %v", err)
	}
}
