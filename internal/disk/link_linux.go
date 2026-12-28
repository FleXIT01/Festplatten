package disk

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var ataPort = regexp.MustCompile(`/ata(\d+)/`)

// LinkOf liest, wie schnell das Laufwerk gerade angebunden ist. SSDs senken das in Ruhe von selbst ab: Der Wert
// zählt nur, wenn das Laufwerk gerade arbeitet.
func LinkOf(inf *Info) Link {
	if inf == nil || inf.Transport == "file" || inf.Transport == "virtual" {
		return Link{}
	}
	real, err := filepath.EvalSymlinks("/sys/class/block/" + filepath.Base(inf.Path))
	if err != nil {
		return Link{}
	}
	return linkAt("/sys", real)
}

// linkAt: sys ist der Ort von sysfs, dir das Blockgerät darin.
func linkAt(sys, dir string) Link {
	if m := ataPort.FindStringSubmatch(dir); m != nil {
		return sataLink(number(readStr(filepath.Join(sys, "class/ata_link/link"+m[1], "sata_spd"))))
	}
	for d := dir; len(d) > len(sys) && d != "/"; d = filepath.Dir(d) {
		if _, err := os.Stat(d + "/idVendor"); err == nil {
			return usbLink(number(readStr(d+"/speed")), number(readStr(d+"/version")))
		}
		if _, err := os.Stat(d + "/current_link_speed"); err == nil && strings.Contains(dir, "/nvme") {
			return pcieLink(number(readStr(d+"/current_link_speed")), int(readInt(d+"/current_link_width")),
				number(readStr(d+"/max_link_speed")), int(readInt(d+"/max_link_width")))
		}
	}
	return Link{}
}

// number liest die Zahl am Anfang („6.0 Gbps“, „16.0 GT/s PCIe“, „ 2.10“).
func number(s string) float64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}
