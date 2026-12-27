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

// IsPartition: Der Pfad meint eine Partition bzw. ein Volume, nicht das ganze Laufwerk. Wichtig vor allem, was die
// Firmware erledigt: Das trifft immer das ganze Laufwerk, auch wenn nur eine Partition angegeben war.
var IsPartition = func(path string) bool {
	path = ResolvePath(path)
	if runtime.GOOS != "windows" {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real // z. B. /dev/disk/by-id/…-part1
		}
	}
	return partitionPath(runtime.GOOS, path, func(name string) bool {
		_, err := os.Stat("/sys/class/block/" + name + "/partition")
		return err == nil
	})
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
