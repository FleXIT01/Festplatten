//go:build windows

package ata

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/num"
)

const (
	ioctlATAPassThrough       = 0x0004D02C
	ioctlSCSIPassThrough      = 0x0004D004
	ioctlStorageQueryProperty = 0x002D1400
	ioctlStorageReinitMedia   = 0x002D9640

	ataFlagsDrdyRequired = 0x01
	ataFlagsDataIn       = 0x02
	ataFlagsDataOut      = 0x04
	ataFlags48Bit        = 0x08
)

type ataPassThroughEx struct {
	Length             uint16
	AtaFlags           uint16
	PathID             uint8
	TargetID           uint8
	Lun                uint8
	Reserved1          uint8
	DataTransferLength uint32
	TimeOutValue       uint32
	Reserved2          uint32
	DataBufferOffset   uintptr
	PreviousTaskFile   [8]byte
	CurrentTaskFile    [8]byte
}

type scsiPassThrough struct {
	Length             uint16
	ScsiStatus         uint8
	PathID             uint8
	TargetID           uint8
	Lun                uint8
	CdbLength          uint8
	SenseInfoLength    uint8
	DataIn             uint8
	DataTransferLength uint32
	TimeOutValue       uint32
	DataBufferOffset   uintptr
	SenseInfoOffset    uint32
	Cdb                [16]byte
}

// Supported meldet, ob Pass-Through grundsätzlich verfügbar ist.
func Supported() bool { return true }

func scsiCmdOS(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, byte, error) {
	hs := int(unsafe.Sizeof(scsiPassThrough{}))
	senseOff := hs
	dataOff := (senseOff + 32 + 7) / 8 * 8
	buf := make([]byte, dataOff+len(data))
	spt := (*scsiPassThrough)(unsafe.Pointer(&buf[0]))
	spt.Length = uint16(hs)
	spt.CdbLength = uint8(len(cdb))
	spt.SenseInfoLength = 32
	spt.SenseInfoOffset = uint32(senseOff)
	spt.DataBufferOffset = uintptr(dataOff)
	spt.DataTransferLength = uint32(len(data))
	t := uint32(timeout / time.Second)
	if t == 0 {
		t = 1
	}
	spt.TimeOutValue = t
	switch dir {
	case DirIn:
		spt.DataIn = 1
	case DirOut:
		spt.DataIn = 0
		copy(buf[dataOff:], data)
	default:
		spt.DataIn = 2
	}
	copy(spt.Cdb[:], cdb)
	_, err := disk.IOCTL(fd, ioctlSCSIPassThrough, buf, buf)
	if err != nil {
		return nil, 0, fmt.Errorf("SCSI-Pass-Through: %v", err)
	}
	if dir == DirIn {
		copy(data, buf[dataOff:])
	}
	sense := make([]byte, 32)
	copy(sense, buf[senseOff:senseOff+32])
	return sense, spt.ScsiStatus, nil
}

func ataCmdOS(fd uintptr, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration, ckCond bool) error {
	if dir != DirNone && r.Count == 0 {
		r.Count = uint16(len(data) / 512)
	}
	err := ataCmdNative(fd, r, ext, dir, data, timeout)
	if err == nil {
		return nil
	}
	if _, ok := err.(*ATAError); ok {
		return err
	}
	// Fallback: SAT über SCSI-Pass-Through (z. B. USB-SATA-Adapter)
	cdb := buildSAT16(r, ext, dir, len(data)/512, ckCond, false)
	sb, st, err2 := scsiCmd(fd, cdb, dir, data, timeout)
	if err2 != nil {
		return fmt.Errorf("%v; SAT: %v", err, err2)
	}
	var out Regs
	if parseATAReturn(sb, &out) {
		r.Status, r.Error = out.Status, out.Error
		if ckCond {
			r.Count, r.LBA, r.Device = out.Count, out.LBA, out.Device
		}
		if out.Status&0x01 != 0 {
			return &ATAError{Cmd: r.Command, Status: out.Status, Err: out.Error}
		}
		return nil
	}
	if st != 0 {
		k, asc, ascq := parseSense(sb)
		if k != 0 && k != 1 {
			return &SCSIError{Status: st, Key: k, ASC: asc, ASCQ: ascq}
		}
	}
	return nil
}

func ataCmdNative(fd uintptr, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration) error {
	hs := int(unsafe.Sizeof(ataPassThroughEx{}))
	buf := make([]byte, hs+len(data))
	apt := (*ataPassThroughEx)(unsafe.Pointer(&buf[0]))
	apt.Length = uint16(hs)
	apt.AtaFlags = ataFlagsDrdyRequired
	if ext {
		apt.AtaFlags |= ataFlags48Bit
	}
	switch dir {
	case DirIn:
		apt.AtaFlags |= ataFlagsDataIn
	case DirOut:
		apt.AtaFlags |= ataFlagsDataOut
		copy(buf[hs:], data)
	}
	apt.DataTransferLength = uint32(len(data))
	apt.DataBufferOffset = uintptr(hs)
	t := uint32(timeout / time.Second)
	if t == 0 {
		t = 1
	}
	apt.TimeOutValue = t
	cur := &apt.CurrentTaskFile
	cur[0] = byte(r.Feature)
	cur[1] = byte(r.Count)
	cur[2] = byte(r.LBA)
	cur[3] = byte(r.LBA >> 8)
	cur[4] = byte(r.LBA >> 16)
	cur[5] = r.Device
	cur[6] = r.Command
	if ext {
		prev := &apt.PreviousTaskFile
		prev[0] = byte(r.Feature >> 8)
		prev[1] = byte(r.Count >> 8)
		prev[2] = byte(r.LBA >> 24)
		prev[3] = byte(r.LBA >> 32)
		prev[4] = byte(r.LBA >> 40)
	} else {
		cur[5] |= byte(r.LBA>>24) & 0x0f
	}
	cmd := r.Command
	if _, err := disk.IOCTL(fd, ioctlATAPassThrough, buf, buf); err != nil {
		return fmt.Errorf("ATA-Pass-Through: %v", err)
	}
	if dir == DirIn {
		copy(data, buf[hs:])
	}
	r.Error = cur[0]
	r.Count = uint16(cur[1])
	r.LBA = uint64(cur[2]) | uint64(cur[3])<<8 | uint64(cur[4])<<16
	if ext {
		prev := &apt.PreviousTaskFile
		r.Count |= uint16(prev[1]) << 8
		r.LBA |= uint64(prev[2])<<24 | uint64(prev[3])<<32 | uint64(prev[4])<<40
	} else {
		r.LBA |= uint64(cur[5]&0x0f) << 24
	}
	r.Device = cur[5]
	r.Status = cur[6]
	if r.Status&0x01 != 0 {
		return &ATAError{Cmd: cmd, Status: r.Status, Err: r.Error}
	}
	return nil
}

// NVMeCmd (Windows: nur ausgewählte Befehle über Storage-IOCTLs).
type NVMeCmd struct {
	Opcode  uint8
	NSID    uint32
	Cdw10   uint32
	Cdw11   uint32
	Data    []byte
	Timeout time.Duration
}

// NVMeAdmin: Windows erlaubt keine beliebigen Admin-Befehle.
func NVMeAdmin(fd uintptr, c *NVMeCmd) (uint32, error) { return 0, ErrUnsupported }

func nvmeNSIDOS(fd uintptr) uint32 { return 1 }

func nvmeQuery(fd uintptr, dataType, value, sub uint32, size int) ([]byte, error) {
	const psdLen = 40
	buf := make([]byte, 8+psdLen+size)
	binary.LittleEndian.PutUint32(buf[0:], 50) // StorageDeviceProtocolSpecificProperty
	binary.LittleEndian.PutUint32(buf[4:], 0)  // PropertyStandardQuery
	p := buf[8:]
	binary.LittleEndian.PutUint32(p[0:], 3) // ProtocolTypeNvme
	binary.LittleEndian.PutUint32(p[4:], dataType)
	binary.LittleEndian.PutUint32(p[8:], value)
	binary.LittleEndian.PutUint32(p[12:], sub)
	binary.LittleEndian.PutUint32(p[16:], psdLen)
	binary.LittleEndian.PutUint32(p[20:], uint32(size))
	_, err := disk.IOCTL(fd, ioctlStorageQueryProperty, buf, buf)
	if err != nil {
		// Fallback: Adapter-Property (49)
		binary.LittleEndian.PutUint32(buf[0:], 49)
		if _, err2 := disk.IOCTL(fd, ioctlStorageQueryProperty, buf, buf); err2 != nil {
			return nil, fmt.Errorf("NVMe-Abfrage: %v: %w", err, ErrUnsupported)
		}
	}
	off := num.Len(binary.LittleEndian.Uint32(buf[8+16:]))
	ln := num.Len(binary.LittleEndian.Uint32(buf[8+20:]))
	start := 8 + off
	if start+ln > len(buf) || ln == 0 {
		return nil, fmt.Errorf("NVMe-Abfrage: ungültige Antwort")
	}
	out := make([]byte, size)
	copy(out, buf[start:start+ln])
	return out, nil
}

func nvmeIdentifyOS(fd uintptr, cns uint32, nsid uint32) ([]byte, error) {
	return nvmeQuery(fd, 1, cns, nsid, 4096)
}

func nvmeGetLogOS(fd uintptr, lid uint8, nsid uint32, size int) ([]byte, error) {
	return nvmeQuery(fd, 2, uint32(lid), 0, size)
}

// reinitMedia nutzt IOCTL_STORAGE_REINITIALIZE_MEDIA (ab Windows 10 1903):
// der Windows-NVMe-Treiber führt Sanitize/Format NVM aus.
func reinitMedia(fd uintptr, method int, timeout time.Duration) error {
	in := make([]byte, 16)
	binary.LittleEndian.PutUint32(in[0:], 16)
	binary.LittleEndian.PutUint32(in[4:], 16)
	binary.LittleEndian.PutUint32(in[8:], uint32(timeout/time.Second))
	binary.LittleEndian.PutUint32(in[12:], uint32(method&0xf))
	if _, err := disk.IOCTL(fd, ioctlStorageReinitMedia, in, nil); err != nil {
		return fmt.Errorf("IOCTL_STORAGE_REINITIALIZE_MEDIA: %v (Windows 10 1903+ und NVMe nötig)", err)
	}
	return nil
}

func nvmeSanitizeOS(fd uintptr, action uint32, owPasses uint32, pattern uint32, noDealloc bool) error {
	switch action {
	case 2:
		return reinitMedia(fd, 1, 6*time.Hour)
	case 4:
		return reinitMedia(fd, 2, 6*time.Hour)
	}
	return fmt.Errorf("Sanitize-Overwrite unter Windows: %w", ErrUnsupported)
}

func nvmeFormatOS(fd uintptr, nsid uint32, lbaf uint32, ses uint32) error {
	m := 0
	if ses == 2 {
		m = 2
	}
	return reinitMedia(fd, m, 6*time.Hour)
}

// nvmeSelfTest startet den Selbsttest oder bricht ihn ab (ab Windows 10, Version 1903).
func nvmeSelfTest(fd uintptr, code uint32) error {
	b := selfTestCommand(code)
	if _, err := disk.IOCTL(fd, ioctlStorageProtocolCommand, b, b); err != nil {
		return fmt.Errorf("Windows hat den Selbsttest nicht gestartet (%v). Er geht ab Windows 10, Version 1903, mit dem Windows-eigenen NVMe-Treiber", err)
	}
	return protocolResult(b)
}

func nvmeFwDownload(fd uintptr, img []byte, chunk int) error {
	return fmt.Errorf("NVMe-Firmware-Update unter Windows: %w (Live-Linux-Stick nutzen)", ErrUnsupported)
}
func nvmeFwCommit(fd uintptr, slot uint32, action uint32) error { return ErrUnsupported }

var _ = syscall.Handle(0)

func ataReadDMAOS(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	r := &Regs{Command: 0x25, LBA: lba, Count: uint16(n), Device: 0x40}
	return ataCmdDMA(fd, r, buf, timeout)
}

// ataCmdDMA: ATA-Pass-Through mit DMA-Flag.
func ataCmdDMA(fd uintptr, r *Regs, data []byte, timeout time.Duration) error {
	hs := int(unsafe.Sizeof(ataPassThroughEx{}))
	buf := make([]byte, hs+len(data))
	apt := (*ataPassThroughEx)(unsafe.Pointer(&buf[0]))
	apt.Length = uint16(hs)
	apt.AtaFlags = ataFlagsDrdyRequired | ataFlagsDataIn | ataFlags48Bit | 0x10 // USE_DMA
	apt.DataTransferLength = uint32(len(data))
	apt.DataBufferOffset = uintptr(hs)
	t := uint32(timeout / time.Second)
	if t == 0 {
		t = 1
	}
	apt.TimeOutValue = t
	cur, prev := &apt.CurrentTaskFile, &apt.PreviousTaskFile
	cur[1], cur[2], cur[3], cur[4], cur[5], cur[6] = byte(r.Count), byte(r.LBA), byte(r.LBA>>8), byte(r.LBA>>16), r.Device, r.Command
	prev[1], prev[2], prev[3], prev[4] = byte(r.Count>>8), byte(r.LBA>>24), byte(r.LBA>>32), byte(r.LBA>>40)
	if _, err := disk.IOCTL(fd, ioctlATAPassThrough, buf, buf); err != nil {
		return fmt.Errorf("ATA-Pass-Through: %v", err)
	}
	if cur[6]&0x01 != 0 {
		return &ATAError{Cmd: r.Command, Status: cur[6], Err: cur[0]}
	}
	copy(data, buf[hs:])
	return nil
}

func scsiRead16OS(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	cdb := make([]byte, 16)
	cdb[0] = 0x88
	for i := 0; i < 8; i++ {
		cdb[2+i] = byte(lba >> (56 - 8*uint(i)))
	}
	cdb[10], cdb[11], cdb[12], cdb[13] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
	_, err := SCSI(fd, cdb, DirIn, buf, timeout)
	return err
}

func nvmeReadOS(fd uintptr, nsid uint32, lba uint64, n int, buf []byte, timeout time.Duration) error {
	return ErrUnsupported // Windows: über SCSI-Übersetzung des NVMe-Treibers (scsiRead16)
}

func resetDevice(fd uintptr) error { return ErrUnsupported }
