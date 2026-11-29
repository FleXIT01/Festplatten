package disk

import (
	"encoding/binary"
	"syscall"
)

const ioctlDiskSetDiskAttributes = 0x0007c0f4
const ioctlDiskGetDiskAttributes = 0x000700f0

// SetReadOnly setzt das Schreibschutz-Attribut des Datenträgers (IOCTL_DISK_SET_DISK_ATTRIBUTES,
// nicht dauerhaft – gilt bis zum Neustart bzw. Zurücksetzen).
func SetReadOnly(path string, ro bool) ([]string, error) {
	p := ResolvePath(path)
	h, err := syscall.CreateFile(syscall.StringToUTF16Ptr(p), syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)
	// SET_DISK_ATTRIBUTES: Version, Persist, Reserved1[3], Attributes, AttributesMask, Reserved2[4]
	in := make([]byte, 40)
	binary.LittleEndian.PutUint32(in[0:], 40)
	var attr uint64
	if ro {
		attr = 2 // DISK_ATTRIBUTE_READ_ONLY
	}
	binary.LittleEndian.PutUint64(in[8:], attr)
	binary.LittleEndian.PutUint64(in[16:], 2)
	if _, err := ioctl(h, ioctlDiskSetDiskAttributes, in, nil); err != nil {
		return nil, err
	}
	return []string{p}, nil
}

// IsReadOnly meldet das Schreibschutz-Attribut.
func IsReadOnly(path string) (bool, error) {
	h, err := syscall.CreateFile(syscall.StringToUTF16Ptr(ResolvePath(path)), syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false, err
	}
	defer syscall.CloseHandle(h)
	out := make([]byte, 16) // GET_DISK_ATTRIBUTES: Version, Reserved1, Attributes
	if _, err := ioctl(h, ioctlDiskGetDiskAttributes, nil, out); err != nil {
		return false, err
	}
	return binary.LittleEndian.Uint64(out[8:])&2 != 0, nil
}
