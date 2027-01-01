package sysrepair

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestEmptiedBootPartition: fstab zerstört, Partition für /boot leergeräumt. fpt darf die neuen Startdateien nicht ins
// System selbst schreiben, denn das BIOS startet von der anderen Partition.
func TestEmptiedBootPartition(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("braucht root")
	}
	for _, c := range []struct {
		active, inside, want bool
	}{{true, false, true}, {false, false, false}, {true, true, false}} {
		img := filepath.Join(t.TempDir(), "platte.img")
		if err := os.WriteFile(img, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(img, 64<<20); err != nil {
			t.Fatal(err)
		}
		boot := ""
		if c.active {
			boot = ", bootable"
		}
		tab := "label: dos\nstart=2048, size=32768, type=83" + boot + "\nstart=34816, type=83\n"
		for _, x := range [][]string{{"sfdisk", "-q", img}, {"mkfs.ext4", "-q", "-F", "-E", "offset=1048576", img, "16M"}, {"mkfs.ext4", "-q", "-F", "-E", "offset=17825792", img, "40M"}} {
			cmd := exec.Command(x[0], x[1:]...)
			cmd.Stdin = strings.NewReader(tab)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Skipf("%v: %v %s", x, err, out)
			}
		}
		vs, err := Scan([]string{img}, false)
		if err != nil || len(vs) != 2 {
			t.Skip("Abbild lässt sich hier nicht öffnen:", err, len(vs))
		}
		root := vs[1]
		dir := t.TempDir()
		if err := mountFS(root, dir, "", true); err != nil {
			_ = vs.Close()
			t.Skip(err)
		}
		lay(t, dir, map[string]string{"etc/fstab": "\x00\xff", "etc/os-release": "ID=alpine\n"})
		if c.inside {
			lay(t, dir, map[string]string{"boot/vmlinuz-lts": "x"})
		}
		if err := syscall.Unmount(dir, 0); err != nil {
			t.Fatal(err)
		}
		m, err := Mount(Candidate{Vol: root}, vs, dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Where["/boot"] == vs[0]; got != c.want {
			t.Errorf("%+v: /boot eingehängt: %v", c, got)
		}
		if err := m.Close(); err != nil {
			t.Error(err)
		}
		if err := vs.Close(); err != nil {
			t.Error(err)
		}
	}
}
