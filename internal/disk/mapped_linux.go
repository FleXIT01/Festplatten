package disk

import (
	"os"
	"path/filepath"
	"strings"
)

// mappedInfo beschreibt ein logisches Laufwerk (LVM, geöffnete Verschlüsselung: /dev/dm-0). Die Liste der Laufwerke
// enthält sie nicht; ohne eigene Beschreibung gälten sie als Image-Datei, und der Schutz des laufenden Systems griffe
// nicht. nil: path ist kein logisches Laufwerk.
func mappedInfo(list []Info, path string) *Info {
	name := filepath.Base(path)
	sys := "/sys/class/block/" + name
	if !strings.HasPrefix(path, "/dev/") {
		return nil
	}
	if _, err := os.Stat(sys + "/dm"); err != nil {
		return nil
	}
	mounts := readMounts()
	inf := &Info{Path: path, Name: name, Size: readInt(sys+"/size") * 512, Transport: "unbekannt",
		LogicalSector: int(readInt(sys + "/queue/logical_block_size")), PhysicalSector: int(readInt(sys + "/queue/physical_block_size")),
		Mounts: collectMounts(name, mounts), Holders: holdersOf(name)}
	inf.Model = "Logisches Laufwerk " + readStr(sys+"/dm/name")
	if inf.LogicalSector == 0 {
		inf.LogicalSector = 512
	}
	if inf.PhysicalSector == 0 {
		inf.PhysicalSector = inf.LogicalSector
	}
	if _, err := os.Stat(sys + "/queue/rotational"); err == nil {
		inf.RotationalKnown, inf.Rotational = true, readInt(sys+"/queue/rotational") == 1
	}
	exeMount := ""
	if exe, err := os.Executable(); err == nil {
		exeMount = longestMountFor(exe, mounts)
	}
	inf.markSystem(exeMount)
	inf.inheritSystem(list, func(disk string) bool { return holdsDevice(disk, name) })
	return inf
}

// inheritSystem: Was auf einem gesperrten Laufwerk liegt, ist ebenfalls gesperrt – wie bei Partitionen.
func (inf *Info) inheritSystem(list []Info, below func(disk string) bool) {
	for i := range list {
		if d := &list[i]; !inf.System && d.System && below(d.Name) {
			inf.System, inf.SystemReason = true, "auf dem Systemlaufwerk "+d.Path+": "+d.SystemReason
		}
	}
}
