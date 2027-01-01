package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/usb"
)

// liveDataPart sucht den Bereich FPT-DATEN auf einem angesteckten Live-Stick; leer, wenn es keinen gibt.
func liveDataPart() string {
	list, err := disk.List()
	if err != nil {
		return ""
	}
	for _, d := range list {
		if d.Path != "" && hasDataArea(d.Path) {
			for _, p := range d.Partitions {
				if p.Start == usb.DataStart {
					return p.Path
				}
			}
		}
	}
	return ""
}

func hasDataArea(path string) bool {
	d, err := openRead(path, false)
	if err != nil {
		return false
	}
	defer d.Close()
	return liveMediumArch(d) != "" && usb.DataArea(d)
}

func saveToLiveStick(todo [][2]string) (int, error) {
	dev := liveDataPart()
	if dev == "" {
		return 0, fmt.Errorf("kein fpt-Stick mit dem Bereich %s angesteckt", usb.DataLabel)
	}
	dir, err := os.MkdirTemp("", "fpt-daten-")
	if err != nil {
		return 0, err
	}
	defer os.Remove(dir)
	if err := syscall.Mount(dev, dir, "vfat", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, "iocharset=utf8"); err != nil {
		return 0, fmt.Errorf("%s: %v", dev, err)
	}
	n := 0
	for _, q := range todo {
		folder := filepath.Join(dir, q[0])
		if q[0] != stickReports { // jede Sitzung hat ihre eigene Prüfkette
			folder = filepath.Join(folder, liveSession())
		}
		if err = copyChecked(q[1], folder); err != nil {
			break
		}
		n++
	}
	syscall.Sync()
	if uerr := syscall.Unmount(dir, 0); err == nil {
		err = uerr
	}
	return n, err
}

// liveSession ist der Ordnername dieses Starts: Datum und Kennung, auch wenn die Uhr des Rechners falsch geht.
func liveSession() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	boot := strings.TrimSpace(string(id))
	if len(boot) > 8 {
		boot = boot[:8]
	}
	started := time.Now()
	if st, err := os.Stat("/proc/1"); err == nil {
		started = st.ModTime()
	}
	return started.Format("2006-01-02") + "-" + boot
}
