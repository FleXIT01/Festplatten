package ata

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var sysBlock = "/sys/class/block"

// usbIDOf sucht im sysfs-Pfad des Geräts nach oben das USB-Gerät und liefert dessen Kennung.
func usbIDOf(dev string) (uint16, uint16, bool) {
	name := filepath.Base(dev)
	p, err := filepath.EvalSymlinks(filepath.Join(sysBlock, name, "device"))
	if err != nil {
		return 0, 0, false
	}
	for i := 0; i < 12 && p != "/" && p != "."; i++ {
		v, e1 := os.ReadFile(filepath.Join(p, "idVendor"))
		pr, e2 := os.ReadFile(filepath.Join(p, "idProduct"))
		if e1 == nil && e2 == nil {
			vid, err1 := strconv.ParseUint(strings.TrimSpace(string(v)), 16, 16)
			pid, err2 := strconv.ParseUint(strings.TrimSpace(string(pr)), 16, 16)
			return uint16(vid), uint16(pid), err1 == nil && err2 == nil
		}
		p = filepath.Dir(p)
	}
	return 0, 0, false
}
