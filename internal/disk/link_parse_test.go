package disk

import (
	"os"
	"testing"
)

func sample(t *testing.T, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWindowsUSBLink(t *testing.T) {
	for _, c := range []struct {
		name       string
		speed      byte
		bcd        uint16
		flags      uint32
		v2         bool
		text, best string
		old        bool
	}{
		{"USB-3-Gerät an USB 2", 2, 0x0210, 2, true, "USB 2 (480 Mbit/s)", "USB 3", false},
		{"reines USB-2-Gerät", 2, 0x0200, 0, true, "USB 2 (480 Mbit/s)", "", true},
		{"2.10, kann aber nicht mehr", 2, 0x0210, 0, true, "USB 2 (480 Mbit/s)", "", false},
		{"USB 3 mit 5 Gbit/s", 3, 0x0320, 3, true, "USB 3 (5 Gbit/s)", "", false},
		{"schneller als 5 Gbit/s: unbekannt", 3, 0x0320, 15, true, "", "", false},
		{"Windows 7, meldet bei USB 3 High Speed", 2, 0x0300, 0, false, "", "", false},
		{"Windows 7, SuperSpeed ohne V2: unbekannt", 3, 0x0300, 0, false, "", "", false},
		{"Windows 7, USB 2", 2, 0x0200, 0, false, "USB 2 (480 Mbit/s)", "", true},
		{"Unsinn", 9, 0x0200, 0, true, "", "", false},
	} {
		if l := windowsUSBLink(c.speed, c.bcd, c.flags, c.v2); l.Name != c.text || l.Best != c.best || l.OldUSB2 != c.old {
			t.Errorf("%s: %+v", c.name, l)
		}
	}
}

func TestWindowsPCIeLink(t *testing.T) {
	if l := windowsPCIeLink(3, 2, 4, 4); l.Name != "PCIe 3 x2" || l.Best != "PCIe 4 x4" || l.MBs != 1760 {
		t.Errorf("%+v", l)
	}
	for _, l := range []Link{windowsPCIeLink(0, 0, 0, 0), windowsPCIeLink(99, 4, 4, 4), windowsPCIeLink(3, 1000, 3, 4)} {
		if l.Kind != "" {
			t.Errorf("Unsinn angenommen: %+v", l)
		}
	}
}

func TestSATAIdentifyLink(t *testing.T) {
	id := func(w76, w77 uint16) []byte {
		b := make([]byte, 512)
		b[152], b[153], b[154], b[155] = byte(w76), byte(w76>>8), byte(w77), byte(w77>>8)
		return b
	}
	if l := SATAIdentifyLink(id(0x000e, 3<<1)); l.Name != "SATA 6 Gbit/s" {
		t.Errorf("%+v", l)
	}
	if l := SATAIdentifyLink(id(0x0006, 2<<1)); l.Name != "SATA 3 Gbit/s" {
		t.Errorf("%+v", l)
	}
	for _, b := range [][]byte{nil, id(0, 3<<1), id(0xffff, 3<<1), id(0x000e, 0), id(0x000e, 0xffff), id(0x000f, 3<<1)} {
		if l := SATAIdentifyLink(b); l.Kind != "" {
			t.Errorf("ohne Angabe: %+v", l)
		}
	}
}

func TestIoregUSBLink(t *testing.T) {
	out := sample(t, "link_ioreg.plist")
	if l := ioregUSBLink(out, "disk4"); l.Name != "USB 2 (480 Mbit/s)" || l.Best != "USB 3" {
		t.Errorf("Stick hinter Verteiler: %+v", l)
	}
	if l := ioregUSBLink(out, "disk5"); l.Name != "USB 3 (5 Gbit/s)" {
		t.Errorf("Platte: %+v", l)
	}
	if l := ioregUSBLink(out, "disk6"); !l.OldUSB2 {
		t.Errorf("alter Stick: %+v", l)
	}
	for _, l := range []Link{ioregUSBLink(out, "disk9"), ioregUSBLink(nil, "disk4"), ioregUSBLink([]byte("kein plist"), "disk4")} {
		if l.Kind != "" {
			t.Errorf("ohne Angabe: %+v", l)
		}
	}
}

func TestProfilerLink(t *testing.T) {
	sata, nvme := sample(t, "link_sata.json"), sample(t, "link_nvme.json")
	if l := profilerSATALink(sata, "disk0"); l.Name != "SATA 3 Gbit/s" {
		t.Errorf("SATA: %+v", l)
	}
	if l := profilerNVMeLink(nvme, "disk4"); l.Name != "PCIe 4 x4" || l.Best != "" {
		t.Errorf("NVMe: %+v", l)
	}
	for name, l := range map[string]Link{"Partition": profilerSATALink(sata, "disk0s1"), "fremd": profilerSATALink(sata, "disk3"),
		"Apple-intern ohne Angabe": profilerNVMeLink(nvme, "disk0"), "kein JSON": profilerNVMeLink([]byte("x"), "disk4")} {
		if l.Kind != "" {
			t.Errorf("%s: %+v", name, l)
		}
	}
}
