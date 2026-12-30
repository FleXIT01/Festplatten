package sysrepair

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// TestDefaultSubvol: Ist @ zugleich das Standard-Subvolume, ist es trotzdem nur ein System.
func TestDefaultSubvol(t *testing.T) {
	if _, err := exec.LookPath("mkfs.btrfs"); err != nil || os.Getuid() != 0 {
		t.Skip("mkfs.btrfs oder root fehlt")
	}
	img, dir := filepath.Join(t.TempDir(), "b.img"), t.TempDir()
	if err := os.WriteFile(img, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(img, 200<<20); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Skipf("%s %v: %v %s", name, args, err, out)
		}
	}
	run("mkfs.btrfs", "-q", img)
	run("mount", "-o", "loop", img, dir)
	defer syscall.Unmount(dir, 0)
	run("btrfs", "subvolume", "create", dir+"/@")
	for _, m := range linuxMarks {
		if err := os.MkdirAll(filepath.Join(dir, "@", m), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run("btrfs", "subvolume", "set-default", dir+"/@")
	run("umount", dir)
	vs, err := Scan([]string{img}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer vs.Close()
	if cs, err := FindSystems(vs, t.TempDir()); err != nil || len(cs) != 1 {
		t.Errorf("%+v %v", cs, err)
	}
}
