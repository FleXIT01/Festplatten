package fleet

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestReadISOFile(t *testing.T) {
	testutil.Need(t, "xorriso")
	const xo = "xorriso"
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src/boot"), 0o755)
	os.WriteFile(filepath.Join(dir, "src/boot/vmlinuz"), []byte("KERNEL"), 0o644)
	big := make([]byte, 300000)
	for i := range big {
		big[i] = byte(i)
	}
	os.WriteFile(filepath.Join(dir, "src/boot/initrd.img"), big, 0o644)
	iso := filepath.Join(dir, "t.iso")
	// wie scripts/build-live.sh
	if out, err := exec.Command(xo, "-as", "mkisofs", "-quiet", "-iso-level", "3", "-V", "FPT_LIVE", "-o", iso, filepath.Join(dir, "src")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	k, err := ReadISOFile(iso, "boot/vmlinuz")
	if err != nil || string(k) != "KERNEL" {
		t.Fatalf("%q %v", k, err)
	}
	i, err := ReadISOFile(iso, "/boot/initrd.img")
	if err != nil || len(i) != len(big) || i[299999] != big[299999] {
		t.Fatalf("initrd: %v %d", err, len(i))
	}
	if _, err := ReadISOFile(iso, "boot/fehlt"); err == nil {
		t.Fatal("fehlende Datei gefunden")
	}
}
