package disk

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	macPartition = regexp.MustCompile(`^r?disk\d+s\d+`)
	winVolume    = regexp.MustCompile(`(?i)^(\\\\[.?]\\)?([a-z]:|volume\{[^}]*\}|harddisk\d+partition\d+)\\?$`)
)

// IsPartition: Der Pfad meint eine Partition, ein Volume oder ein logisches Laufwerk (LVM), nicht das ganze Laufwerk. Wichtig vor allem, was die
// Firmware erledigt: Das trifft immer das ganze Laufwerk, auch wenn nur eine Partition angegeben war.
var IsPartition = func(path string) bool {
	path = ResolvePath(path)
	if runtime.GOOS != "windows" {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real // z. B. /dev/disk/by-id/…-part1
		}
	}
	return partitionPath(runtime.GOOS, path, func(name string) bool { return linuxPart("/sys/class/block/", name) })
}

// linuxPart: name ist eine Partition oder ein logisches Laufwerk (LVM, bcache). Auch dort reicht der Kernel
// Firmware-Befehle an das Laufwerk darunter durch – sie träfen es ganz, samt allem, was sonst noch darauf liegt.
// Mehrwege-Laufwerke (multipath) sind dagegen das Laufwerk selbst, nur über mehrere Kabel.
func linuxPart(sys, name string) bool {
	has := func(what string) bool {
		_, err := os.Stat(filepath.Join(sys, name, what))
		return err == nil
	}
	if has("dm") {
		id, _ := os.ReadFile(filepath.Join(sys, name, "dm", "uuid"))
		return !strings.HasPrefix(string(id), "mpath-")
	}
	return has("partition") || strings.HasPrefix(name, "bcache")
}

func partitionPath(goos, path string, sysfs func(string) bool) bool {
	switch goos {
	case "windows":
		return winVolume.MatchString(path)
	case "darwin":
		return macPartition.MatchString(path[strings.LastIndex(path, "/")+1:])
	}
	return sysfs(filepath.Base(path))
}
