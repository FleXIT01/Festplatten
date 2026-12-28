package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkAt(t *testing.T) {
	sys := t.TempDir()
	write := func(f, s string) {
		p := filepath.Join(sys, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for port, w := range map[string][2]string{"1-1": {"480", " 2.10"}, "1-2": {"480", " 2.00"}, "2-1": {"5000", " 3.20"}, "2-2": {"10000", " 3.20"}, "1-3": {"unknown", ""}} {
		d := "devices/pci0/usb1/" + port
		write(d+"/idVendor", "abcd")
		write(d+"/speed", w[0])
		write(d+"/version", w[1])
		write(d+"/1-1:1.0/host2/block/sdb/size", "1")
	}
	write("class/ata_link/link3/sata_spd", "3.0 Gbps")
	write("class/ata_link/link4/sata_spd", "<unknown>")
	for _, n := range []string{"3", "4"} {
		write("devices/pci0/ata"+n+"/host1/block/sda/size", "1")
	}
	for n, w := range map[string][4]string{"nvme0": {"8.0 GT/s PCIe", "4", "16.0 GT/s PCIe", "4"}, "nvme1": {"16.0 GT/s PCIe", "4", "16.0 GT/s PCIe", "4"}} {
		d := "devices/pci0/" + n + "slot"
		write(d+"/current_link_speed", w[0])
		write(d+"/current_link_width", w[1])
		write(d+"/max_link_speed", w[2])
		write(d+"/max_link_width", w[3])
		write(d+"/nvme/"+n+"/"+n+"n1/size", "1")
	}
	usb := func(p string) string { return "devices/pci0/usb1/" + p + "/1-1:1.0/host2/block/sdb" }
	for dir, want := range map[string]Link{
		usb("1-1"): {"usb", "USB 2 (480 Mbit/s)", 43, "USB 3", false}, usb("1-2"): {"usb", "USB 2 (480 Mbit/s)", 43, "", true},
		usb("2-1"): {"usb", "USB 3 (5 Gbit/s)", 460, "", false}, usb("2-2"): {"usb", "USB 3 (10 Gbit/s)", 1050, "", false}, usb("1-3"): {},
		"devices/pci0/ata3/host1/block/sda": {"sata", "SATA 3 Gbit/s", 280, "", false}, "devices/pci0/ata4/host1/block/sda": {},
		"devices/pci0/nvme0slot/nvme/nvme0/nvme0n1": {"pcie", "PCIe 3 x4", 3520, "PCIe 4 x4", false},
		"devices/pci0/nvme1slot/nvme/nvme1/nvme1n1": {"pcie", "PCIe 4 x4", 7000, "", false}, "devices/virtual/block/loop0": {},
	} {
		if got := linkAt(sys, filepath.Join(sys, dir)); got != want {
			t.Errorf("%s: %+v statt %+v", dir, got, want)
		}
	}
}
