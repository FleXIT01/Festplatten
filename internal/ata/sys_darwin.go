//go:build darwin

package ata

import (
	"fmt"
	"time"
)

// macOS erlaubt Pass-Through-Befehle nur über IOKit-Plugins mit
// Kernel-Erweiterungen. Für Hardware-Befehle den fpt-Live-Stick verwenden.

// Supported meldet, ob Pass-Through grundsätzlich verfügbar ist.
func Supported() bool { return false }

var errMac = fmt.Errorf("macOS sperrt direkte ATA/NVMe-Befehle: %w – fpt von einem Linux-Live-Stick starten", ErrUnsupported)

func scsiCmdOS(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, byte, error) {
	return nil, 0, errMac
}

// SCSI ist unter macOS nicht verfügbar.
func SCSI(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, error) {
	return nil, errMac
}

func ataCmdOS(fd uintptr, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration, ckCond bool) error {
	return errMac
}

// NVMeCmd Platzhalter.
type NVMeCmd struct {
	Opcode  uint8
	NSID    uint32
	Cdw10   uint32
	Cdw11   uint32
	Data    []byte
	Timeout time.Duration
}

// NVMeAdmin ist unter macOS nicht verfügbar.
func NVMeAdmin(fd uintptr, c *NVMeCmd) (uint32, error) { return 0, errMac }

func nvmeNSIDOS(fd uintptr) uint32                                       { return 1 }
func nvmeIdentifyOS(fd uintptr, cns uint32, nsid uint32) ([]byte, error) { return nil, errMac }
func nvmeGetLogOS(fd uintptr, lid uint8, nsid uint32, size int) ([]byte, error) {
	return nil, errMac
}
func nvmeSanitizeOS(fd uintptr, action uint32, owPasses uint32, pattern uint32, noDealloc bool) error {
	return errMac
}
func nvmeFormatOS(fd uintptr, nsid uint32, lbaf uint32, ses uint32) error { return errMac }
func nvmeSelfTest(fd uintptr, code uint32) error                          { return errMac }
func nvmeFwDownload(fd uintptr, img []byte, chunk int) error              { return errMac }
func nvmeFwCommit(fd uintptr, slot uint32, action uint32) error           { return errMac }
func reinitMedia(fd uintptr, method int, timeout time.Duration) error     { return errMac }

func ataReadDMAOS(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	return errMac
}
func scsiRead16OS(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	return errMac
}
func nvmeReadOS(fd uintptr, nsid uint32, lba uint64, n int, buf []byte, timeout time.Duration) error {
	return errMac
}
func resetDevice(fd uintptr) error { return errMac }
