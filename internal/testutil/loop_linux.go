package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// SkipDevice überspringt einen Test, dem auf diesem Rechner etwas fehlt. Mit FPT_NEED_LOOP=1 (CI) ist das
// ein Fehler, sonst fiele dort nie auf, dass die Gerätetests gar nicht laufen.
func SkipDevice(t testing.TB, format string, a ...interface{}) {
	t.Helper()
	if os.Getenv("FPT_NEED_LOOP") != "" {
		t.Fatalf(format, a...)
	}
	t.Skipf(format, a...)
}

// Loop legt ein echtes Blockgerät (Loop-Gerät) aus Nullen an und räumt es nach dem Test weg. Es braucht
// root; ohne wird übersprungen (siehe SkipDevice).
func Loop(t testing.TB, size int64, sector int) (dev, img string) {
	t.Helper()
	if os.Getuid() != 0 {
		SkipDevice(t, "Loop-Gerät braucht root")
	}
	img = t.TempDir() + "/loop.img"
	f, err := os.Create(img)
	if err == nil {
		err = f.Truncate(size)
		f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("losetup", "-f", "--show", "-P", "-b", strconv.Itoa(sector), img).CombinedOutput()
	if err != nil {
		SkipDevice(t, "losetup: %v: %s", err, out)
	}
	dev = strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if out, err := exec.Command("losetup", "-d", dev).CombinedOutput(); err != nil {
			t.Errorf("losetup -d %s: %v: %s", dev, err, out)
		}
	})
	return dev, img
}

// LoopPartitions sorgt dafür, dass die Partitionen als Geräte da sind, auch wenn der Kernel die Tabelle
// nicht selbst liest oder udev fehlt (Container).
func LoopPartitions(t testing.TB, dev string) {
	t.Helper()
	glob := "/sys/block/" + filepath.Base(dev) + "/*/dev"
	subs, _ := filepath.Glob(glob)
	if len(subs) == 0 {
		_ = exec.Command("partx", "-a", dev).Run()
		subs, _ = filepath.Glob(glob)
	}
	for _, s := range subs {
		node := "/dev/" + filepath.Base(filepath.Dir(s))
		if _, err := os.Stat(node); err == nil {
			continue
		}
		b, _ := os.ReadFile(s)
		n := strings.Split(strings.TrimSpace(string(b)), ":")
		if len(n) != 2 {
			continue
		}
		major, _ := strconv.Atoi(n[0])
		minor, _ := strconv.Atoi(n[1])
		if err := syscall.Mknod(node, syscall.S_IFBLK|0o600, (minor&0xff)|(major&0xfff)<<8|(minor&^0xff)<<12); err == nil {
			t.Cleanup(func() { os.Remove(node) })
		}
	}
}
