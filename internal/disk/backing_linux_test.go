package disk

import (
	"strings"
	"testing"
)

func TestMountOf(t *testing.T) {
	info := `25 1 254:0 / / rw,relatime - ext4 /dev/vda rw
40 25 7:0 / /media/u/STICK rw,nosuid - fuseblk /dev/sdb1 rw
41 25 0:44 / /media/u/mein\040server rw - fuse.sshfs user@host:/ rw
`
	for _, c := range []struct{ dir, fsType, source string }{
		{"/home/u/x", "ext4", "/dev/vda"},
		{"/media/u/STICK", "fuseblk", "/dev/sdb1"},
		{"/media/u/STICK/fpt-test", "fuseblk", "/dev/sdb1"},
		{"/media/u/STICKS", "ext4", "/dev/vda"},
		{"/media/u/mein server/a", "fuse.sshfs", "user@host:/"},
	} {
		if ft, src := mountOf(strings.NewReader(info), c.dir); ft != c.fsType || src != c.source {
			t.Errorf("%s: %s %s", c.dir, ft, src)
		}
	}
}
