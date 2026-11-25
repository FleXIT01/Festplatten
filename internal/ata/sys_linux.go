//go:build linux

package ata

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

const (
	sgIO            = 0x2285
	sgDxferNone     = -1
	sgDxferToDev    = -2
	sgDxferFromDev  = -3
	nvmeIoctlAdmin  = 0xC0484E41
	nvmeIoctlID     = 0x4E40
	nvmeIoctlReset  = 0x4E44
	nvmeIoctlRescan = 0x4E46
)

type sgIOHdr struct {
	InterfaceID    int32
	DxferDirection int32
	CmdLen         uint8
	MxSbLen        uint8
	IovecCount     uint16
	DxferLen       uint32
	Dxferp         uintptr
	Cmdp           uintptr
	Sbp            uintptr
	Timeout        uint32
	Flags          uint32
	PackID         int32
	UsrPtr         uintptr
	Status         uint8
	MaskedStatus   uint8
	MsgStatus      uint8
	SbLenWr        uint8
	HostStatus     uint16
	DriverStatus   uint16
	Resid          int32
	Duration       uint32
	Info           uint32
}

// Supported meldet, ob Pass-Through grundsätzlich verfügbar ist.
func Supported() bool { return true }

func scsiCmdOS(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, byte, error) {
	sense := make([]byte, 64)
	h := sgIOHdr{InterfaceID: 'S', CmdLen: uint8(len(cdb)), MxSbLen: uint8(len(sense)),
		Cmdp: uintptr(unsafe.Pointer(&cdb[0])), Sbp: uintptr(unsafe.Pointer(&sense[0])), Timeout: uint32(timeout / time.Millisecond)}
	if timeout/time.Millisecond > 0xFFFFFFFF {
		h.Timeout = 0xFFFFFFFF
	}
	switch dir {
	case DirNone:
		h.DxferDirection = sgDxferNone
	case DirIn:
		h.DxferDirection = sgDxferFromDev
	case DirOut:
		h.DxferDirection = sgDxferToDev
	}
	if len(data) > 0 {
		h.DxferLen = uint32(len(data))
		h.Dxferp = uintptr(unsafe.Pointer(&data[0]))
	}
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, sgIO, uintptr(unsafe.Pointer(&h)))
	if e != 0 {
		if e == syscall.EINVAL || e == syscall.ENOTTY {
			return nil, 0, fmt.Errorf("SG_IO nicht verfügbar (%v): %w", e, ErrUnsupported)
		}
		return nil, 0, fmt.Errorf("SG_IO: %v", e)
	}
	sb := sense[:h.SbLenWr]
	if h.HostStatus != 0 || (h.DriverStatus&0x0f != 0 && h.DriverStatus&0x0f != 0x08) {
		return sb, h.Status, fmt.Errorf("Übertragungsfehler (host 0x%x, driver 0x%x)", h.HostStatus, h.DriverStatus)
	}
	return sb, h.Status, nil
}

// SCSI führt einen beliebigen SCSI-Befehl aus.
func SCSI(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, error) {
	sb, st, err := scsiCmd(fd, cdb, dir, data, timeout)
	if err != nil {
		return sb, err
	}
	if st != 0 {
		k, asc, ascq := parseSense(sb)
		if k != 0 && k != 1 {
			return sb, &SCSIError{Status: st, Key: k, ASC: asc, ASCQ: ascq}
		}
	}
	return sb, nil
}

func ataCmdOS(fd uintptr, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration, ckCond bool) error {
	sectors := len(data) / 512
	if dir != DirNone && r.Count == 0 {
		r.Count = uint16(sectors)
	}
	cdb := buildSAT16(r, ext, dir, sectors, ckCond, false)
	cmd := r.Command
	sb, st, err := scsiCmd(fd, cdb, dir, data, timeout)
	if err != nil {
		return err
	}
	var out Regs
	got := parseATAReturn(sb, &out)
	if got {
		r.Status, r.Error = out.Status, out.Error
		if ckCond {
			r.Count, r.LBA, r.Device = out.Count, out.LBA, out.Device
		}
		if out.Status&0x01 != 0 {
			return &ATAError{Cmd: cmd, Status: out.Status, Err: out.Error}
		}
		return nil
	}
	if st != 0 {
		k, asc, ascq := parseSense(sb)
		if k == 0x5 && asc == 0x20 {
			return fmt.Errorf("Gerät/Adapter unterstützt kein ATA-Pass-Through: %w", ErrUnsupported)
		}
		if k != 0 && k != 1 {
			return &SCSIError{Status: st, Key: k, ASC: asc, ASCQ: ascq}
		}
	}
	return nil
}

type nvmePassthru struct {
	Opcode      uint8
	Flags       uint8
	Rsvd1       uint16
	NSID        uint32
	Cdw2        uint32
	Cdw3        uint32
	Metadata    uint64
	Addr        uint64
	MetadataLen uint32
	DataLen     uint32
	Cdw10       uint32
	Cdw11       uint32
	Cdw12       uint32
	Cdw13       uint32
	Cdw14       uint32
	Cdw15       uint32
	TimeoutMs   uint32
	Result      uint32
}

// NVMeCmd ist ein NVMe-Admin-Befehl.
type NVMeCmd struct {
	Opcode  uint8
	NSID    uint32
	Cdw10   uint32
	Cdw11   uint32
	Cdw12   uint32
	Cdw13   uint32
	Cdw14   uint32
	Cdw15   uint32
	Data    []byte
	Timeout time.Duration
}

// NVMeStatusError ist ein vom Controller gemeldeter Status.
type NVMeStatusError struct{ Status int }

func (e *NVMeStatusError) Error() string {
	sc := e.Status & 0xff
	sct := (e.Status >> 8) & 0x7
	return fmt.Sprintf("NVMe-Status SCT=%d SC=0x%02X %s", sct, sc, nvmeStatusText(sct, sc))
}

func nvmeStatusText(sct, sc int) string {
	switch {
	case sct == 0 && sc == 0x01:
		return "(ungültiger Opcode – nicht unterstützt)"
	case sct == 0 && sc == 0x02:
		return "(ungültiges Feld)"
	case sct == 0 && sc == 0x1D:
		return "(Sanitize fehlgeschlagen)"
	case sct == 0 && sc == 0x1E:
		return "(Sanitize läuft bereits)"
	case sct == 1 && sc == 0x0A:
		return "(ungültiges LBA-Format)"
	case sct == 1 && sc == 0x15:
		return "(Namespace unzureichend)"
	case sct == 1 && sc == 0x0B:
		return "(Firmware-Aktivierung erfordert Reset)"
	case sct == 1 && sc == 0x07:
		return "(ungültiges Firmware-Image)"
	}
	return ""
}

func nvmeAdmin(fd uintptr, c *NVMeCmd) (uint32, error) {
	p := nvmePassthru{Opcode: c.Opcode, NSID: c.NSID, Cdw10: c.Cdw10, Cdw11: c.Cdw11, Cdw12: c.Cdw12,
		Cdw13: c.Cdw13, Cdw14: c.Cdw14, Cdw15: c.Cdw15, TimeoutMs: uint32(c.Timeout / time.Millisecond)}
	if c.Timeout/time.Millisecond > 0xFFFFFFFF {
		p.TimeoutMs = 0
	}
	if len(c.Data) > 0 {
		p.Addr = uint64(uintptr(unsafe.Pointer(&c.Data[0])))
		p.DataLen = uint32(len(c.Data))
	}
	r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, nvmeIoctlAdmin, uintptr(unsafe.Pointer(&p)))
	if e != 0 {
		if e == syscall.ENOTTY || e == syscall.EINVAL {
			return 0, fmt.Errorf("kein NVMe-Gerät (%v): %w", e, ErrUnsupported)
		}
		return 0, fmt.Errorf("NVMe-Admin-ioctl: %v", e)
	}
	if int(r) > 0 {
		return p.Result, &NVMeStatusError{Status: int(r)}
	}
	return p.Result, nil
}

// NVMeAdmin führt einen NVMe-Admin-Befehl aus (Linux).
func NVMeAdmin(fd uintptr, c *NVMeCmd) (uint32, error) { return nvmeAdmin(fd, c) }

func nvmeNSIDOS(fd uintptr) uint32 {
	r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, nvmeIoctlID, 0)
	if e != 0 || int(r) <= 0 {
		return 1
	}
	return uint32(r)
}

// NVMe-Primitive (Linux: direkte Admin-Befehle)

func nvmeIdentifyOS(fd uintptr, cns uint32, nsid uint32) ([]byte, error) {
	buf := make([]byte, 4096)
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x06, NSID: nsid, Cdw10: cns, Data: buf, Timeout: shortTimeout})
	return buf, err
}

func nvmeGetLogOS(fd uintptr, lid uint8, nsid uint32, size int) ([]byte, error) {
	buf := make([]byte, size)
	numd := uint32(size/4 - 1)
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x02, NSID: nsid, Cdw10: (numd&0xffff)<<16 | uint32(lid), Cdw11: numd >> 16, Data: buf, Timeout: shortTimeout})
	return buf, err
}

func nvmeSanitizeOS(fd uintptr, action uint32, owPasses uint32, pattern uint32, noDealloc bool) error {
	cdw10 := action & 0x7
	if owPasses > 0 {
		cdw10 |= (owPasses & 0xf) << 4
	}
	if noDealloc {
		cdw10 |= 1 << 9
	}
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x84, Cdw10: cdw10, Cdw11: pattern, Timeout: 2 * time.Minute})
	return err
}

func nvmeFormatOS(fd uintptr, nsid uint32, lbaf uint32, ses uint32) error {
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x80, NSID: nsid, Cdw10: (lbaf & 0xf) | (ses&0x7)<<9, Timeout: longTimeout})
	return err
}

func nvmeSelfTest(fd uintptr, code uint32) error {
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x14, NSID: 0xFFFFFFFF, Cdw10: code, Timeout: shortTimeout})
	return err
}

func nvmeFwDownload(fd uintptr, img []byte, chunk int) error {
	for off := 0; off < len(img); off += chunk {
		end := off + chunk
		if end > len(img) {
			end = len(img)
		}
		part := make([]byte, end-off)
		copy(part, img[off:end])
		if _, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x11, Cdw10: uint32(len(part)/4 - 1), Cdw11: uint32(off / 4), Data: part, Timeout: time.Minute}); err != nil {
			return fmt.Errorf("Firmware-Download bei Offset %d: %v", off, err)
		}
	}
	return nil
}

func nvmeFwCommit(fd uintptr, slot uint32, action uint32) error {
	_, err := nvmeAdmin(fd, &NVMeCmd{Opcode: 0x10, Cdw10: (action&0x7)<<3 | (slot & 0x7), Timeout: 2 * time.Minute})
	return err
}

func reinitMedia(fd uintptr, method int, timeout time.Duration) error { return ErrUnsupported }

const (
	sgSCSIReset       = 0x2284
	sgSCSIResetDevice = 1
	nvmeIoctlIOCmd    = 0xC0484E43
)

// ataReadDMA liest per READ DMA EXT (0x25) mit eigenem Timeout, ohne Kernel-Wiederholungen.
func ataReadDMAOS(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	r := &Regs{Command: 0x25, LBA: lba, Count: uint16(n), Device: 0x40}
	if n == 65536 {
		r.Count = 0
	}
	cdb := buildSAT16(r, true, DirIn, n, false, true)
	sb, st, err := scsiCmd(fd, cdb, DirIn, buf, timeout)
	if err != nil {
		return err
	}
	var out Regs
	if parseATAReturn(sb, &out) && out.Status&0x01 != 0 {
		return &ATAError{Cmd: 0x25, Status: out.Status, Err: out.Error}
	}
	if st != 0 {
		k, asc, ascq := parseSense(sb)
		if k != 0 && k != 1 {
			return &SCSIError{Status: st, Key: k, ASC: asc, ASCQ: ascq}
		}
	}
	return nil
}

// scsiRead16 liest per SCSI READ(16).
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

// nvmeRead liest per NVMe-Read mit „Limited Retry“ (das Laufwerk gibt schneller auf).
func nvmeReadOS(fd uintptr, nsid uint32, lba uint64, n int, buf []byte, timeout time.Duration) error {
	p := nvmePassthru{Opcode: 0x02, NSID: nsid, Cdw10: uint32(lba), Cdw11: uint32(lba >> 32),
		Cdw12: uint32(n-1) | 1<<31, TimeoutMs: uint32(timeout / time.Millisecond)}
	p.Addr = uint64(uintptr(unsafe.Pointer(&buf[0])))
	p.DataLen = uint32(len(buf))
	r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, nvmeIoctlIOCmd, uintptr(unsafe.Pointer(&p)))
	if e != 0 {
		return fmt.Errorf("NVMe-Read: %v", e)
	}
	if int(r) > 0 {
		return &NVMeStatusError{Status: int(r)}
	}
	return nil
}

// resetDevice setzt das Gerät nach einem Hänger zurück.
func resetDevice(fd uintptr) error {
	v := int32(sgSCSIResetDevice)
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, sgSCSIReset, uintptr(unsafe.Pointer(&v)))
	if e != 0 {
		return e
	}
	return nil
}
