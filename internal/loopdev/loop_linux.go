// Package loopdev bindet einen Bereich einer Datei oder eines Laufwerks als Loop-Gerät ein – direkt über
// die Kernel-Schnittstelle, ohne „losetup“. Busybox-losetup (Live-System) kennt keine Größenbegrenzung,
// und Dateisystem-Werkzeuge wie resize2fs oder ntfsresize sollen genau die Partition sehen.
package loopdev

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	loopSetFD       = 0x4C00
	loopClrFD       = 0x4C01
	loopSetStatus64 = 0x4C04
	loopConfigure   = 0x4C0A // ab Linux 5.8
	loopCtlGetFree  = 0x4C82
	loFlagsReadOnly = 1
	blkFlsBuf       = 0x1261
)

// loopInfo64 entspricht struct loop_info64 (linux/loop.h), 232 Byte auf allen Architekturen.
type loopInfo64 struct {
	Device         uint64
	Inode          uint64
	Rdevice        uint64
	Offset         uint64
	SizeLimit      uint64
	Number         uint32
	EncryptType    uint32
	EncryptKeySize uint32
	Flags          uint32
	FileName       [64]byte
	CryptName      [64]byte
	EncryptKey     [32]byte
	Init           [2]uint64
}

// loopConfig entspricht struct loop_config: Datei, Bereich und Schreibschutz in einem Schritt.
type loopConfig struct {
	Fd, BlockSize uint32
	Info          loopInfo64
	_             [8]uint64
}

func ioctl(fd uintptr, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

// Attach bindet [off, off+size) von path als Loop-Gerät ein und liefert dessen Pfad.
func Attach(path string, off, size int64, readOnly bool) (string, error) {
	flag := os.O_RDWR
	if readOnly {
		flag = os.O_RDONLY
	}
	backing, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return "", err
	}
	defer backing.Close()
	for try := 0; try < 10; try++ {
		ctl, err := os.OpenFile("/dev/loop-control", os.O_RDWR, 0)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		n, _, e := syscall.Syscall(syscall.SYS_IOCTL, ctl.Fd(), loopCtlGetFree, 0)
		ctl.Close()
		if e != 0 {
			return "", fmt.Errorf("kein freies Loop-Gerät: %v", e)
		}
		dev := fmt.Sprintf("/dev/loop%d", n)
		var lf *os.File
		for i := 0; i < 50; i++ { // der Knoten erscheint ggf. erst kurz nach LOOP_CTL_GET_FREE
			if lf, err = os.OpenFile(dev, flag, 0); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			return "", err
		}
		info := loopInfo64{Offset: uint64(off), SizeLimit: uint64(size)}
		if readOnly {
			info.Flags = loFlagsReadOnly
		}
		copy(info.FileName[:], path)
		if err := setup(lf.Fd(), backing.Fd(), info); err != nil {
			lf.Close()
			if err == syscall.EBUSY { // gleichzeitig von jemand anderem belegt
				continue
			}
			return "", fmt.Errorf("%s: %v", dev, err)
		}
		lf.Close()
		return dev, nil
	}
	return "", fmt.Errorf("kein freies Loop-Gerät (alle belegt)")
}

// setup bindet Datei und Bereich in einem Schritt ein. In zwei Schritten (nur für Kernel vor 5.8) ist kurz die ganze
// Datei sichtbar: Liest udev in diesem Moment mit, bleibt deren Anfang im Zwischenspeicher, und fsck sieht statt der
// Partition den Anfang des Laufwerks.
func setup(loop, backing uintptr, info loopInfo64) error {
	cfg := loopConfig{Fd: uint32(backing), Info: info}
	err := ioctl(loop, loopConfigure, uintptr(unsafe.Pointer(&cfg)))
	if err != syscall.EINVAL && err != syscall.ENOTTY && err != syscall.ENOSYS {
		return err
	}
	if err := ioctl(loop, loopSetFD, backing); err != nil {
		return err
	}
	if err := ioctl(loop, loopSetStatus64, uintptr(unsafe.Pointer(&info))); err != nil {
		_ = ioctl(loop, loopClrFD, 0)
		return fmt.Errorf("Bereich setzen: %v", err)
	}
	_ = ioctl(loop, blkFlsBuf, 0)
	return nil
}

// Detach löst ein Loop-Gerät wieder.
func Detach(dev string) error {
	f, err := os.OpenFile(dev, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_ = ioctl(f.Fd(), blkFlsBuf, 0)
	var last error
	for i := 0; i < 50; i++ { // kurz nach Programmende kann das Gerät noch belegt sein
		if last = ioctl(f.Fd(), loopClrFD, 0); last == nil || last == syscall.ENXIO {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%s lösen: %v", dev, last)
}

// FlushBuffers verwirft den Seitencache eines Blockgeräts (nach Schreiben an anderer Stelle).
func FlushBuffers(dev string) {
	if f, err := os.OpenFile(dev, os.O_RDONLY, 0); err == nil {
		_ = ioctl(f.Fd(), blkFlsBuf, 0)
		f.Close()
	}
}
