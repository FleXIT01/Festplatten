package sysrepair

import "testing"

func TestArchOwnsKernel(t *testing.T) {
	d := &arch{}
	for _, c := range []struct {
		name, ver, kernel string
		want              bool
	}{
		{"linux", "6.12.1.arch1-1", "6.12.1-arch1-1", true},
		{"linux-lts", "6.6.63-1", "6.6.63-1-lts", true},
		{"linux-zen", "6.12.1.zen1-1", "6.12.1-zen1-1-zen", true},
		{"linux-hardened", "6.11.10.hardened1-1", "6.11.10-hardened1-1-hardened", true},
		{"linux", "6.12.1.arch1-1", "linux", true},
		{"linux", "6.12.2.arch1-1", "6.12.1-arch1-1", false},
		{"linux", "6.6.63-1", "6.6.63-1-lts", false},
		{"linux-headers", "6.12.1.arch1-1", "6.12.1-arch1-1", false},
		{"linux-firmware", "20241111-1", "6.12.1-arch1-1", false},
	} {
		if got := d.ownsKernel(&Installed{Name: c.name, Version: c.ver}, c.kernel); got != c.want {
			t.Errorf("%s %s / %s: %v", c.name, c.ver, c.kernel, got)
		}
	}
}
