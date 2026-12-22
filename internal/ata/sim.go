package ata

import (
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// Simulator ersetzt ein echtes Laufwerk auf Befehlsebene: alle ATA-, SCSI- und
// NVMe-Befehle an dessen Handle gehen an den Simulator statt an das Betriebssystem.
// Genutzt von Tests und vom Trockenlauf des Hardware-Prüfprogramms (fpt hwtest --sim).
type Simulator interface {
	SimATA(r *Regs, ext bool, dir Dir, data []byte) error
	SimSCSI(cdb []byte, dir Dir, data []byte) ([]byte, error)
	SimNVMeIdentify(cns, nsid uint32) ([]byte, error)
	SimNVMeGetLog(lid uint8, nsid uint32, size int) ([]byte, error)
	SimNVMeSanitize(action, owPasses, pattern uint32, noDealloc bool) error
	SimNVMeFormat(nsid, lbaf, ses uint32) error
	// SimRead beantwortet die direkten Lesebefehle (READ DMA EXT, NVMe Read, SCSI READ(16)).
	SimRead(lba uint64, n int, buf []byte) error
}

var sims sync.Map // uintptr → Simulator

// RegisterSimulator leitet alle Befehle an fd an s; die Rückgabe hebt das wieder auf.
func RegisterSimulator(fd uintptr, s Simulator) func() {
	sims.Store(fd, s)
	return func() { sims.Delete(fd) }
}

func init() { disk.SimulatedFd = func(fd uintptr) bool { return simFor(fd) != nil } }

func simFor(fd uintptr) Simulator {
	if fd == 0 {
		return nil
	}
	if s, ok := sims.Load(fd); ok {
		return s.(Simulator)
	}
	return nil
}

// Wartezeiten beim Abfragen des Sanitize-Fortschritts (für Tests/Simulation verkürzbar).
var (
	SanitizeInitialWait  = 2 * time.Second
	SanitizePollInterval = 3 * time.Second
)

func ataCmd(fd uintptr, r *Regs, ext bool, dir Dir, data []byte, timeout time.Duration, ckCond bool) error {
	if s := simFor(fd); s != nil {
		return s.SimATA(r, ext, dir, data)
	}
	return ataCmdOS(fd, r, ext, dir, data, timeout, ckCond)
}

func scsiCmd(fd uintptr, cdb []byte, dir Dir, data []byte, timeout time.Duration) ([]byte, byte, error) {
	if s := simFor(fd); s != nil {
		sense, err := s.SimSCSI(cdb, dir, data)
		st := byte(0)
		if err != nil {
			st = 2 // CHECK CONDITION
		}
		return sense, st, err
	}
	return scsiCmdOS(fd, cdb, dir, data, timeout)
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

func nvmeNSID(fd uintptr) uint32 {
	if simFor(fd) != nil {
		return 1
	}
	return nvmeNSIDOS(fd)
}

func nvmeIdentify(fd uintptr, cns uint32, nsid uint32) ([]byte, error) {
	if s := simFor(fd); s != nil {
		return s.SimNVMeIdentify(cns, nsid)
	}
	return nvmeIdentifyOS(fd, cns, nsid)
}

func nvmeGetLog(fd uintptr, lid uint8, nsid uint32, size int) ([]byte, error) {
	if s := simFor(fd); s != nil {
		return s.SimNVMeGetLog(lid, nsid, size)
	}
	return nvmeGetLogOS(fd, lid, nsid, size)
}

func nvmeSanitize(fd uintptr, action uint32, owPasses uint32, pattern uint32, noDealloc bool) error {
	if s := simFor(fd); s != nil {
		return s.SimNVMeSanitize(action, owPasses, pattern, noDealloc)
	}
	return nvmeSanitizeOS(fd, action, owPasses, pattern, noDealloc)
}

func nvmeFormat(fd uintptr, nsid uint32, lbaf uint32, ses uint32) error {
	if s := simFor(fd); s != nil {
		return s.SimNVMeFormat(nsid, lbaf, ses)
	}
	return nvmeFormatOS(fd, nsid, lbaf, ses)
}

func ataReadDMA(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	if s := simFor(fd); s != nil {
		return s.SimRead(lba, n, buf)
	}
	return ataReadDMAOS(fd, lba, n, buf, timeout)
}

func scsiRead16(fd uintptr, lba uint64, n int, buf []byte, timeout time.Duration) error {
	if s := simFor(fd); s != nil {
		return s.SimRead(lba, n, buf)
	}
	return scsiRead16OS(fd, lba, n, buf, timeout)
}

func nvmeRead(fd uintptr, nsid uint32, lba uint64, n int, buf []byte, timeout time.Duration) error {
	if s := simFor(fd); s != nil {
		return s.SimRead(lba, n, buf)
	}
	return nvmeReadOS(fd, nsid, lba, n, buf, timeout)
}
