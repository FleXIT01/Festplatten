package fsx

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Jede Größe muss das Original e2fsck ohne eine einzige Beanstandung bestehen, auch auf einem vorher benutzten Datenträger.
func TestFormatExt4(t *testing.T) {
	e2fsck, err := exec.LookPath("e2fsck")
	if err != nil {
		if e2fsck, err = exec.LookPath("/usr/sbin/e2fsck"); err != nil {
			t.Skip("e2fsck fehlt")
		}
	}
	mb := int64(1 << 20)
	for _, size := range []int64{64 * mb, 100*mb + 12345, 128 * mb, 129 * mb, 256 * mb, 1023 * mb, 5000*mb + 4096, 29 << 30, 300 << 30} {
		p := filepath.Join(t.TempDir(), "e.img")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			f.Close()
			t.Skip(err)
		}
		_, _ = f.WriteAt(bytes.Repeat([]byte{0xA5}, int(40*mb)), 0) // alter Inhalt
		if err := FormatExt4(f, 0, size, "persistence", map[string]string{"persistence.conf": "/ union\n"}); err != nil {
			t.Fatal(err)
		}
		fs, err := OpenExt(f, 0)
		if err != nil {
			t.Fatal(err)
		}
		list, err := fs.List(false, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range list {
			if strings.Trim(e.Path, "/\\") == "persistence.conf" {
				var b bytes.Buffer
				found = fs.Recover(e, &b) == nil && b.String() == "/ union\n"
			}
		}
		if !found {
			t.Errorf("%d: persistence.conf fehlt oder ist falsch", size)
		}
		f.Close()
		out, err := exec.Command(e2fsck, "-f", "-n", p).CombinedOutput()
		if err != nil || strings.Contains(string(out), "? no") {
			t.Errorf("%d: %v\n%s", size, err, out)
		}
		os.Remove(p)
	}
	if FormatExt4(nil, 0, mb, "x", nil) == nil {
		t.Error("zu klein angenommen")
	}
}
