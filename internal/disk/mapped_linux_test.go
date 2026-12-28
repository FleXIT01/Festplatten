package disk

import "testing"

// LVM-Laufwerke stehen nicht in der Laufwerksliste, müssen aber genauso geschützt sein wie Partitionen.
func TestMappedSystem(t *testing.T) {
	list := []Info{{Path: "/dev/sda", Name: "sda", System: true, SystemReason: "Wurzeldateisystem (/)"}, {Path: "/dev/sdb", Name: "sdb"}}
	for _, c := range []struct {
		mounts []string
		on     string
		want   bool
	}{
		{[]string{"/"}, "sdb", true}, {[]string{"/home"}, "", true}, {[]string{"[SWAP]"}, "sdb", true}, {[]string{"/prog"}, "sdb", true},
		{nil, "sda", true}, {[]string{"/mnt"}, "sda", true}, {[]string{"/mnt"}, "sdb", false}, {nil, "sdb", false},
	} {
		inf := &Info{Path: "/dev/dm-0", Name: "dm-0", Mounts: c.mounts}
		inf.markSystem("/prog")
		inf.inheritSystem(list, func(d string) bool { return d == c.on })
		if inf.System != c.want || inf.System != (inf.SystemReason != "") {
			t.Errorf("%v auf %q: %v %q", c.mounts, c.on, inf.System, inf.SystemReason)
		}
	}
	if inf := mappedInfo(list, "/dev/gibtsnicht"); inf != nil {
		t.Errorf("kein logisches Laufwerk, trotzdem %+v", inf)
	}
}
