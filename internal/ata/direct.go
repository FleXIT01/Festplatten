package ata

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
)

// DirectDevice liest Sektoren direkt per Laufwerksbefehl (ATA READ DMA EXT,
// NVMe Read mit Limited Retry oder SCSI READ(16)) – mit eigenem, kurzem
// Timeout und ohne die langen Wiederholungsschleifen des Betriebssystems.
// So bleibt eine sterbende Platte nicht minutenlang an einem Sektor hängen.
type DirectDevice struct {
	// 64-Bit-Zähler zuerst: atomare Zugriffe brauchen auf 32-Bit-Systemen 8-Byte-Ausrichtung
	Timeouts int64
	Resets   int64
	Errors   int64
	disk.Device
	mode    string // ata, nvme, scsi
	nsid    uint32
	Timeout time.Duration
	// test: ersetzt den Laufwerksbefehl (nur für Tests)
	test func(lba uint64, n int, b []byte) error
}

// NewDirect wählt den passenden Lesebefehl für das Gerät.
func NewDirect(d disk.Device, timeout time.Duration) (*DirectDevice, error) {
	if d.IsFile() || d.Fd() == 0 {
		return nil, fmt.Errorf("direkter Modus nur für echte Laufwerke")
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	x := &DirectDevice{Device: d, Timeout: timeout}
	ss := d.SectorSize()
	buf := disk.AlignedBuf(ss)
	switch {
	case func() bool { _, err := NVMeIdentifyController(d); return err == nil }():
		x.mode, x.nsid = "nvme", nvmeNSID(d.Fd())
		if nvmeRead(d.Fd(), x.nsid, 0, 1, buf, timeout) != nil {
			x.mode = "scsi"
		}
	case func() bool { _, err := IdentifyATA(d); return err == nil }():
		x.mode = "ata"
		if ataReadDMA(d.Fd(), 0, 1, buf, timeout) != nil {
			x.mode = "scsi"
		}
	default:
		x.mode = "scsi"
	}
	if x.mode == "scsi" {
		if err := scsiRead16(d.Fd(), 0, 1, buf, timeout); err != nil {
			return nil, fmt.Errorf("kein direkter Lesebefehl nutzbar: %v", err)
		}
	}
	return x, nil
}

// Mode liefert den verwendeten Befehlssatz.
func (x *DirectDevice) Mode() string { return x.mode }

func (x *DirectDevice) cmd(lba uint64, n int, b []byte) error {
	if x.test != nil {
		return x.test(lba, n, b)
	}
	switch x.mode {
	case "ata":
		return ataReadDMA(x.Fd(), lba, n, b, x.Timeout)
	case "nvme":
		return nvmeRead(x.Fd(), x.nsid, lba, n, b, x.Timeout)
	}
	return scsiRead16(x.Fd(), lba, n, b, x.Timeout)
}

// ReadAt liest sektor-ausgerichtet in Häppchen bis 128 Sektoren.
func (x *DirectDevice) ReadAt(p []byte, off int64) (int, error) {
	ss := int64(x.SectorSize())
	if off%ss != 0 || int64(len(p))%ss != 0 {
		return x.Device.ReadAt(p, off)
	}
	done := 0
	for done < len(p) {
		n := len(p) - done
		if n > 128*int(ss) {
			n = 128 * int(ss)
		}
		b := disk.AlignedBuf(n)
		t0 := time.Now()
		err := x.cmd(uint64(off+int64(done))/uint64(ss), n/int(ss), b)
		if err != nil {
			atomic.AddInt64(&x.Errors, 1)
			if time.Since(t0) >= x.Timeout-50*time.Millisecond {
				atomic.AddInt64(&x.Timeouts, 1)
				if resetDevice(x.Fd()) == nil {
					atomic.AddInt64(&x.Resets, 1)
				}
			}
			return done, err
		}
		copy(p[done:], b)
		done += n
	}
	return done, nil
}
