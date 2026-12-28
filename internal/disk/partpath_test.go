package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPartitionPath(t *testing.T) {
	sysfs := func(n string) bool { return n == "sda1" || n == "nvme0n1p2" }
	for _, c := range []struct {
		goos, path string
		want       bool
	}{
		{"linux", "/dev/sda", false},
		{"linux", "/dev/sda1", true},
		{"linux", "/dev/nvme0n1", false},
		{"linux", "/dev/nvme0n1p2", true},
		{"darwin", "/dev/disk2", false},
		{"darwin", "/dev/rdisk2", false},
		{"darwin", "/dev/disk2s1", true},
		{"darwin", "/dev/rdisk0s2", true},
		{"windows", `\\.\PhysicalDrive0`, false},
		{"windows", `\\.\D:`, true},
		{"windows", `D:`, true},
		{"windows", `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\`, true},
		{"windows", `C:\Bilder\platte.img`, false},
	} {
		if got := partitionPath(c.goos, c.path, sysfs); got != c.want {
			t.Errorf("%s %s: %v", c.goos, c.path, got)
		}
	}
}

// Über ein LVM-Laufwerk erreichen Firmware-Befehle die ganze Platte: Es zählt deshalb wie eine Partition.
func TestLinuxPart(t *testing.T) {
	sys := t.TempDir()
	for f, inhalt := range map[string]string{
		"sda/size": "1", "sda1/partition": "1", "md0/md/level": "raid1", "bcache0/size": "1",
		"dm-0/dm/uuid": "LVM-abc\n", "dm-1/dm/uuid": "CRYPT-LUKS2-abc\n", "dm-2/dm/uuid": "",
		"dm-3/dm/uuid": "mpath-3600\n", "dm-4/dm/uuid": "part1-mpath-3600\n",
	} {
		p := filepath.Join(sys, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(inhalt), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]bool{"sda": false, "sda1": true, "md0": false, "bcache0": true,
		"dm-0": true, "dm-1": true, "dm-2": true, "dm-3": false, "dm-4": true, "gibtsnicht": false} {
		if got := linuxPart(sys, name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
