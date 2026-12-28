package disk

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"os"
	"syscall"
	"unsafe"
)

var (
	setupapi                   = syscall.NewLazyDLL("setupapi.dll")
	procGetClassDevs           = setupapi.NewProc("SetupDiGetClassDevsW")
	procEnumInterfaces         = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	procInterfaceDetail        = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procDeviceProperty         = setupapi.NewProc("SetupDiGetDevicePropertyW")
	procDestroyInfoList        = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	guidDisk                   = [16]byte{0x07, 0x63, 0xf5, 0x53, 0xbf, 0xb6, 0xd0, 0x11, 0x94, 0xf2, 0x00, 0xa0, 0xc9, 0x1e, 0xfb, 0x8b}
	propLastArrival            = devPropKey{guid: [16]byte{0x26, 0x63, 0xda, 0x83, 0xa6, 0x97, 0x88, 0x40, 0x94, 0x53, 0xa1, 0x92, 0x3f, 0x57, 0x3b, 0x29}, pid: 102}
	ioctlGetDeviceNr    uint32 = 0x2D1080
)

type devPropKey struct {
	guid [16]byte
	pid  uint32
}

type devInfoData struct {
	size     uint32
	class    [16]byte
	inst     uint32
	reserved uintptr
}

type devInterfaceData struct {
	size     uint32
	class    [16]byte
	flags    uint32
	reserved uintptr
}

// arrivals liefert je Laufwerksnummer die Kennung dieses einen Ansteckens (siehe Info.Instance): Gerätepfad und
// Zeitpunkt, zu dem Windows das Laufwerk zuletzt erkannt hat (ab Windows 8). Kein Laufwerk wird dafür gelesen.
func arrivals() map[int]string {
	out := map[int]string{}
	if procDeviceProperty.Find() != nil {
		return out
	}
	eachDisk(func(h uintptr, info *devInfoData, path string, nr int) {
		var typ, need uint32
		var ft [8]byte
		if r, _, _ := procDeviceProperty.Call(h, uintptr(unsafe.Pointer(info)), uintptr(unsafe.Pointer(&propLastArrival)), uintptr(unsafe.Pointer(&typ)),
			uintptr(unsafe.Pointer(&ft[0])), uintptr(len(ft)), uintptr(unsafe.Pointer(&need)), 0); r == 0 {
			return
		}
		sum := fnv.New64a()
		sum.Write([]byte(path))
		sum.Write(ft[:])
		out[nr] = fmt.Sprintf("w%x", sum.Sum64())
	})
	return out
}

// eachDisk ruft f für jedes vorhandene Laufwerk auf: Geräteliste, Eintrag darin, Pfad und Nummer (PhysicalDriveN).
func eachDisk(f func(h uintptr, info *devInfoData, path string, nr int)) {
	const presentInterfaces = 0x2 | 0x10
	h, _, _ := procGetClassDevs.Call(uintptr(unsafe.Pointer(&guidDisk)), 0, 0, presentInterfaces)
	if h == 0 || h == ^uintptr(0) {
		return
	}
	defer procDestroyInfoList.Call(h)
	for i := uintptr(0); i < 1024; i++ {
		ifd := devInterfaceData{}
		ifd.size = uint32(unsafe.Sizeof(ifd))
		if r, _, _ := procEnumInterfaces.Call(h, 0, uintptr(unsafe.Pointer(&guidDisk)), i, uintptr(unsafe.Pointer(&ifd))); r == 0 {
			break
		}
		info := devInfoData{}
		info.size = uint32(unsafe.Sizeof(info))
		// SP_DEVICE_INTERFACE_DETAIL_DATA_W: uint32 Größe des festen Teils, danach der Pfad
		var detail [1024]uint16
		fixed := uint32(8)
		if unsafe.Sizeof(uintptr(0)) == 4 {
			fixed = 6
		}
		*(*uint32)(unsafe.Pointer(&detail[0])) = fixed
		if r, _, _ := procInterfaceDetail.Call(h, uintptr(unsafe.Pointer(&ifd)), uintptr(unsafe.Pointer(&detail[0])), uintptr(len(detail)*2), 0,
			uintptr(unsafe.Pointer(&info))); r == 0 {
			continue
		}
		path := syscall.UTF16ToString(detail[2:])
		if nr, ok := diskNumber(path); ok {
			f(h, &info, path, nr)
		}
	}
}

func diskNumber(path string) (int, bool) {
	h, err := openHandle(path, 0, 0)
	if err != nil {
		return 0, false
	}
	defer syscall.CloseHandle(h)
	b := make([]byte, 12) // Geräteart, Nummer, Partition
	if _, err := ioctl(h, ioctlGetDeviceNr, nil, b); err != nil {
		return 0, false
	}
	return int(int32(binary.LittleEndian.Uint32(b[4:]))), true
}

func openMark(*os.File) uint64 { return 0 }

// lost: Nach dem Abstecken beantwortet Windows keine Abfragen mehr über den alten Griff.
func (d *dev) lost() bool {
	h := syscall.Handle(d.f.Fd())
	if _, err := ioctl(h, ioctlDiskGetLengthInfo, nil, make([]byte, 8)); err == nil {
		return false
	}
	_, err := ioctl(h, ioctlDiskGetDriveGeometryEx, nil, make([]byte, 256))
	return err != nil
}
