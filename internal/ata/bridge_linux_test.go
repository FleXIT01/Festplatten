package ata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUSBIDFromSysfs(t *testing.T) {
	root := t.TempDir()
	usb := filepath.Join(root, "devices/pci0000:00/usb2/2-1")
	dev := filepath.Join(usb, "2-1:1.0/host6/target6:0:0/6:0:0:0")
	os.MkdirAll(dev, 0o755)
	os.WriteFile(filepath.Join(usb, "idVendor"), []byte("174c\n"), 0o644)
	os.WriteFile(filepath.Join(usb, "idProduct"), []byte("2362\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "class/block/sdx"), 0o755)
	os.Symlink(dev, filepath.Join(root, "class/block/sdx/device"))
	old := sysBlock
	sysBlock = filepath.Join(root, "class/block")
	defer func() { sysBlock = old }()
	vid, pid, ok := usbIDOf("/dev/sdx")
	if !ok || vid != 0x174c || pid != 0x2362 {
		t.Fatalf("%x:%x %v", vid, pid, ok)
	}
}
