package disk

import "testing"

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
