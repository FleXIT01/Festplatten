package app

import (
	"runtime"
	"testing"
)

const apfsListe = `APFS Containers (2 found)
|
+-- Container disk3 11111111-1111-1111-1111-111111111111
|   ====================================================
|   APFS Container Reference:     disk3
|   |
|   +-< Physical Store disk0s2 22222222-2222-2222-2222-222222222222
|   |
|   +-> Volume disk3s1 33333333-3333-3333-3333-333333333333
|   |   Name:                      Macintosh HD (Case-insensitive)
|   |   FileVault:                 No
|   |
|   +-> Volume disk3s5 44444444-4444-4444-4444-444444444444
|       FileVault:                 Yes (Unlocked)
|
+-- Container disk5 55555555-5555-5555-5555-555555555555
    |
    +-< Physical Store disk4s2 66666666-6666-6666-6666-666666666666
    |
    +-> Volume disk5s1 77777777-7777-7777-7777-777777777777
        FileVault:                 Yes (Locked)
`

func TestFindMacVolume(t *testing.T) {
	for id, want := range map[string]string{"disk4": "disk5s1", "disk4s2": "disk5s1", "disk5": "disk5s1", "disk5s1": "disk5s1",
		"disk0": "disk3s5", "disk3s5": "disk3s5", "disk3s1": "", "disk9": "", "disk4s1": ""} {
		if got, err := findMacVolume(apfsListe, id); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q, %v – erwartet %q", id, got, err, want)
		}
	}
}

func TestMapperName(t *testing.T) {
	for in, want := range map[string]string{"/dev/sdb1": "fpt-sdb1", "/x/Mein Tresor.hc": "fpt-Mein-Tresor-hc", "/x/ä.luks": "fpt-luks"} {
		if got := mapperName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	for p, want := range map[string]bool{"/media/fpt-sdb1": true, "/media/fpt-x/../../etc": false, "/media/fpt-x/unter": false, "/etc": false} {
		if runtime.GOOS == "linux" && openedDrive(p) != want {
			t.Errorf("openedDrive(%s) != %v", p, want)
		}
	}
}
