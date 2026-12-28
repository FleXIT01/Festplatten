package disk

import (
	"encoding/binary"
	"strings"
	"syscall"
	"unsafe"
)

// Anschlussgeschwindigkeit über den Geräte-Manager (cfgmgr32) und, bei USB, den Verteiler, an dem das Gerät hängt.
// Alles nur lesend; klappt ein Schritt nicht, bleibt die Angabe leer.
var (
	cfgmgr         = syscall.NewLazyDLL("cfgmgr32.dll")
	cmListSize     = cfgmgr.NewProc("CM_Get_Device_Interface_List_SizeW")
	cmList         = cfgmgr.NewProc("CM_Get_Device_Interface_ListW")
	cmParent       = cfgmgr.NewProc("CM_Get_Parent")
	cmID           = cfgmgr.NewProc("CM_Get_Device_IDW")
	cmRegistryProp = cfgmgr.NewProc("CM_Get_DevNode_Registry_PropertyW")
	cmProp         = cfgmgr.NewProc("CM_Get_DevNode_PropertyW")

	guidUSBHub    = [16]byte{0x88, 0x0e, 0x8a, 0xf1, 0x0c, 0xc3, 0xd0, 0x11, 0x88, 0x15, 0x00, 0xa0, 0xc9, 0x06, 0xbe, 0xd8}
	guidPCIDevice = [16]byte{0x31, 0x2e, 0xb2, 0x3a, 0x64, 0x82, 0x4e, 0x4b, 0x9a, 0xf5, 0xa8, 0xd2, 0xd8, 0xe3, 0x3e, 0x62}
)

const (
	cmDrpAddress     = 0x1d // Anschlussnummer am Verteiler
	ioctlUSBNodeEx   = 0x220448
	ioctlUSBNodeExV2 = 0x22045c
)

// LinkOf liest, wie schnell ein USB- oder NVMe-Laufwerk angebunden ist. SATA: siehe SATAIdentifyLink.
func LinkOf(inf *Info) Link {
	if inf == nil || inf.Transport != "usb" && inf.Transport != "nvme" || cfgmgr.Load() != nil || procGetClassDevs.Find() != nil {
		return Link{}
	}
	node, ok := diskNode(inf.Index)
	if !ok {
		return Link{}
	}
	if inf.Transport == "usb" {
		return windowsUSB(node)
	}
	return windowsNVMe(node)
}

// interfaces: die Pfade der Schnittstellen dieser Klasse, die das Gerät id anbietet.
func interfaces(class *[16]byte, id string) []string {
	idp, err := syscall.UTF16PtrFromString(id)
	if err != nil || id == "" {
		return nil
	}
	var n uint32
	if r, _, _ := cmListSize.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(idp)), 0); r != 0 || n < 2 {
		return nil
	}
	buf := make([]uint16, n)
	if r, _, _ := cmList.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(idp)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n), 0); r != 0 {
		return nil
	}
	var out []string
	for start, i := 0, 0; i < len(buf); i++ {
		if buf[i] == 0 {
			if i > start {
				out = append(out, syscall.UTF16ToString(buf[start:i]))
			}
			start = i + 1
		}
	}
	return out
}

// diskNode sucht den Geräteknoten von PhysicalDrive n.
func diskNode(n int) (node uint32, ok bool) {
	eachDisk(func(_ uintptr, info *devInfoData, _ string, nr int) {
		if nr == n {
			node, ok = info.inst, true
		}
	})
	return
}

func nodeID(node uint32) string {
	buf := make([]uint16, 512)
	if r, _, _ := cmID.Call(uintptr(node), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0); r != 0 {
		return ""
	}
	return strings.ToUpper(syscall.UTF16ToString(buf))
}

func parentNode(node uint32) (uint32, bool) {
	var p uint32
	r, _, _ := cmParent.Call(uintptr(unsafe.Pointer(&p)), uintptr(node), 0)
	return p, r == 0
}

// ancestor geht vom Laufwerk nach oben, bis match passt.
func ancestor(node uint32, match func(id string) bool) (uint32, bool) {
	for i := 0; i < 8; i++ {
		if match(nodeID(node)) {
			return node, true
		}
		p, ok := parentNode(node)
		if !ok {
			return 0, false
		}
		node = p
	}
	return 0, false
}

func windowsUSB(disk uint32) Link {
	// das Gerät selbst, nicht eine einzelne Funktion eines Kombigeräts („&MI_“)
	dev, ok := ancestor(disk, func(id string) bool { return strings.HasPrefix(id, `USB\VID_`) && !strings.Contains(id, "&MI_") })
	if !ok {
		return Link{}
	}
	var typ, port uint32
	size := uint32(4)
	if r, _, _ := cmRegistryProp.Call(uintptr(dev), cmDrpAddress, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&port)),
		uintptr(unsafe.Pointer(&size)), 0); r != 0 || port == 0 {
		return Link{}
	}
	hub, ok := parentNode(dev)
	if !ok {
		return Link{}
	}
	paths := interfaces(&guidUSBHub, nodeID(hub))
	if len(paths) == 0 {
		return Link{}
	}
	h, err := openHandle(paths[0], syscall.GENERIC_WRITE, 0) // so verlangt es der Verteiler; geschrieben wird nichts
	if err != nil {
		return Link{}
	}
	defer syscall.CloseHandle(h)
	info := make([]byte, 512) // USB_NODE_CONNECTION_INFORMATION_EX
	binary.LittleEndian.PutUint32(info, port)
	if _, err := ioctl(h, ioctlUSBNodeEx, info, info); err != nil || binary.LittleEndian.Uint32(info[31:]) != 1 { // 1 = verbunden
		return Link{}
	}
	v2 := make([]byte, 16) // …_EX_V2: Anschlussnummer, Länge, „ich kenne USB 3“
	binary.LittleEndian.PutUint32(v2, port)
	binary.LittleEndian.PutUint32(v2[4:], 16)
	binary.LittleEndian.PutUint32(v2[8:], 4)
	_, err = ioctl(h, ioctlUSBNodeExV2, v2, v2)
	return windowsUSBLink(info[23], binary.LittleEndian.Uint16(info[6:]), binary.LittleEndian.Uint32(v2[12:]), err == nil)
}

func nodeUint32(node uint32, pid uint32) uint32 {
	key := devPropKey{guidPCIDevice, pid}
	var typ, v uint32
	size := uint32(4)
	if r, _, _ := cmProp.Call(uintptr(node), uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&v)),
		uintptr(unsafe.Pointer(&size)), 0); r != 0 || size != 4 {
		return 0
	}
	return v
}

func windowsNVMe(disk uint32) Link {
	dev, ok := ancestor(disk, func(id string) bool { return strings.HasPrefix(id, `PCI\`) })
	// nur, wenn das wirklich der NVMe-Controller ist (Klasse 1, Unterklasse 8) und nicht etwa ein RAID-Controller davor
	if !ok || nodeUint32(dev, 3) != 1 || nodeUint32(dev, 4) != 8 {
		return Link{}
	}
	return windowsPCIeLink(nodeUint32(dev, 9), nodeUint32(dev, 10), nodeUint32(dev, 11), nodeUint32(dev, 12))
}
