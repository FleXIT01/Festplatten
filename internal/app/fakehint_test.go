package app

import (
	"strings"
	"testing"

	"github.com/flexit01/festplatten/internal/disk"
)

// Bei Lese- und Schreibfehlern eines Sticks oder einer Karte zeigt fpt auf den Fälschungstest – nicht bei
// eingebauten Platten, nicht beim Test selbst und nicht ohne Fehler.
func TestFakeHint(t *testing.T) {
	list := map[string]*disk.Info{
		"/dev/sdb": {Path: "/dev/sdb", Transport: "usb"},
		"/dev/sdc": {Path: "/dev/sdc", Removable: true},
		"/dev/sda": {Path: "/dev/sda", Transport: "sata"},
		"/dev/sdz": {Path: "/dev/sdz", Transport: "usb", System: true},
	}
	find := func(p string) *disk.Info { return list[p] }
	for _, c := range []struct {
		cmd, path string
		want      bool
	}{
		{"wipe", "/dev/sdb", true},
		{"image", "/dev/sdc", true},
		{"wipe", "/dev/sda", false},
		{"wipe", "/dev/sdz", false},
		{"wipe", "/dev/weg", false},
		{"wipe", "", false},
		{"fakecheck", "/dev/sdb", false},
	} {
		if h := fakeHint(c.cmd, c.path, find); (h != "") != c.want || c.want && !strings.Contains(h, "fakecheck "+c.path) {
			t.Errorf("%s %s: %q", c.cmd, c.path, h)
		}
	}
}
