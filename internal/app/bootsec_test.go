package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fpt bootsec findet die EFI-Partition, listet die Bootloader und markiert
// unbekannte .efi-Dateien (mögliche Bootkits). Baut die ESP mit echten Werkzeugen.
func TestBootsecESP(t *testing.T) {
	for _, tool := range []string{"sgdisk", "mkfs.vfat", "mcopy", "mmd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s fehlt", tool)
		}
	}
	dir := t.TempDir()
	img := filepath.Join(dir, "esp.img")
	part := filepath.Join(dir, "part.img")
	run := func(name string, args ...string) {
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	run("dd", "if=/dev/zero", "of="+img, "bs=1M", "count=64")
	run("sgdisk", "-n", "1:2048:0", "-t", "1:ef00", "-c", "1:EFI", img)
	run("dd", "if=/dev/zero", "of="+part, "bs=1M", "count=62")
	run("mkfs.vfat", "-F", "32", part)
	run("mmd", "-i", part, "::EFI")
	run("mmd", "-i", part, "::EFI/BOOT")
	bx := filepath.Join(dir, "bx.efi")
	os_WriteFile(t, bx, "MZ-fake")
	run("mcopy", "-i", part, bx, "::EFI/BOOT/bootx64.efi")
	ev := filepath.Join(dir, "ev.efi")
	os_WriteFile(t, ev, "MZ-evil")
	run("mcopy", "-i", part, ev, "::EFI/evil.efi")
	run("dd", "if="+part, "of="+img, "bs=512", "seek=2048", "conv=notrunc")

	out := mustOK(t, "bootsec", img)
	if !strings.Contains(out, "bootx64.efi") {
		t.Errorf("bekannter Bootloader nicht gelistet:\n%s", out)
	}
	if !strings.Contains(out, "evil.efi") || !strings.Contains(out, "unbekannt") {
		t.Errorf("verdächtiger Bootloader nicht markiert:\n%s", out)
	}
	// Tastentabelle
	k := mustOK(t, "bootsec", "--keys")
	if !strings.Contains(k, "Lenovo") || !strings.Contains(k, "F12") {
		t.Errorf("Boot-Tastentabelle unvollständig:\n%s", k)
	}
}

func os_WriteFile(t *testing.T, p, s string) {
	t.Helper()
	if err := osWrite(p, s); err != nil {
		t.Fatal(err)
	}
}

func osWrite(p, s string) error { return os.WriteFile(p, []byte(s), 0o644) }
