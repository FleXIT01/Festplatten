package wipe

import (
	"bytes"
	"os"
	"os/exec"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

// Reste einer gelöschten Datei müssen nach dem Überschreiben des freien Platzes vom Datenträger
// verschwunden sein, vorhandene Dateien bleiben.
func TestLoopWipeFreeSpace(t *testing.T) {
	dev, img := testutil.Loop(t, 24<<20, 512)
	if out, err := exec.Command("mkfs.ext4", "-q", "-m0", dev).CombinedOutput(); err != nil {
		testutil.SkipDevice(t, "mkfs.ext4: %v: %s", err, out)
	}
	mp := t.TempDir()
	if out, err := exec.Command("mount", dev, mp).CombinedOutput(); err != nil {
		testutil.SkipDevice(t, "mount: %v: %s", err, out)
	}
	mounted := true
	umount := func() {
		if mounted {
			if out, err := exec.Command("umount", mp).CombinedOutput(); err != nil {
				t.Errorf("umount: %v: %s", err, out)
			}
			mounted = false
		}
	}
	t.Cleanup(umount)
	secret, keep := bytes.Repeat([]byte("ALTLAST-"), 256<<10), bytes.Repeat([]byte("BEHALTEN"), 4096)
	write := func(name string, b []byte) {
		f, err := os.Create(mp + "/" + name)
		if err == nil {
			_, err = f.Write(b)
			f.Sync()
			f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	write("alt", secret)
	write("neu", keep)
	os.Remove(mp + "/alt")
	exec.Command("sync", "-f", mp).Run()
	if b, _ := os.ReadFile(img); !bytes.Contains(b, []byte("ALTLAST-")) {
		t.Fatal("Testaufbau: Altdaten waren nie auf dem Datenträger")
	}
	n, reserved, err := WipeFreeSpace(mp, false, 1, nil)
	if err != nil || n < 10<<20 || reserved > 64<<10 {
		t.Fatalf("%d Byte gefüllt, %d nicht erreicht: %v", n, reserved, err)
	}
	if b, err := os.ReadFile("/sys/fs/ext4/" + dev[5:] + "/reserved_clusters"); err != nil || string(b) == "0\n" {
		t.Errorf("Reserve nicht wiederhergestellt: %q %v", b, err)
	}
	if es, _ := os.ReadDir(mp); len(es) != 2 { // neu, lost+found
		t.Errorf("Füllung nicht weggeräumt: %v", es)
	}
	if b, _ := os.ReadFile(mp + "/neu"); !bytes.Equal(b, keep) {
		t.Error("vorhandene Datei verändert")
	}
	umount()
	if b, _ := os.ReadFile(img); bytes.Contains(b, []byte("ALTLAST-")) {
		t.Error("Altdaten noch auf dem Datenträger")
	}
}
