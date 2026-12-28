package disk

import (
	"context"
	"os/exec"
	"path/filepath"
	"time"
)

// LinkOf fragt ioreg bzw. system_profiler, wie das Laufwerk angebunden ist. Beides liest nur.
func LinkOf(inf *Info) Link {
	if inf == nil {
		return Link{}
	}
	bsd := filepath.Base(inf.Path)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	run := func(name string, args ...string) []byte {
		out, err := exec.CommandContext(ctx, name, args...).Output()
		if err != nil {
			return nil // dann bleibt die Angabe leer
		}
		return out
	}
	switch inf.Transport {
	case "usb":
		return ioregUSBLink(run("ioreg", "-a", "-r", "-c", "IOUSBHostDevice", "-l"), bsd)
	case "sata", "ata":
		return profilerSATALink(run("system_profiler", "-json", "SPSerialATADataType"), bsd)
	case "nvme":
		return profilerNVMeLink(run("system_profiler", "-json", "SPNVMeDataType"), bsd)
	}
	return Link{}
}
