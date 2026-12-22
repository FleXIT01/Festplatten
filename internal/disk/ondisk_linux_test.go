package disk

import (
	"os"
	"testing"
)

// Namensanfang genügt nicht: sda1 ist nicht sda10, sda ist nicht sdaa.
func TestOnDisk(t *testing.T) {
	for _, c := range [][2]string{{"sda1", "sda10"}, {"sda", "sdaa1"}, {"loop1", "loop10"}, {"nvme0n1", "nvme0n10"}, {"nvme0n1p1", "nvme0n1p12"}} {
		if onDisk(c[0], c[1]) {
			t.Errorf("%s gilt als Teil von %s", c[1], c[0])
		}
	}
	if !onDisk("sda", "sda") {
		t.Error("Laufwerk selbst nicht erkannt")
	}
	// echte Partition, falls der Rechner eine hat
	disks, _ := os.ReadDir("/sys/block")
	for _, d := range disks {
		subs, _ := os.ReadDir("/sys/block/" + d.Name())
		for _, s := range subs {
			if _, err := os.Stat("/sys/block/" + d.Name() + "/" + s.Name() + "/partition"); err == nil && !onDisk(d.Name(), s.Name()) {
				t.Errorf("Partition %s auf %s nicht erkannt", s.Name(), d.Name())
			}
		}
	}
}

func TestUnescapeMount(t *testing.T) {
	for in, want := range map[string]string{"/mnt/a": "/mnt/a", `/mnt/USB\040Stick`: "/mnt/USB Stick", `/a\011b\134c`: "/a\tb\\c", `/ende\04`: `/ende\04`, `/x\999`: `/x\999`} {
		if got := unescapeMount(in); got != want {
			t.Errorf("%q → %q, erwartet %q", in, got, want)
		}
	}
}
