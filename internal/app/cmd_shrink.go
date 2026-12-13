package app

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// losetupRegion bindet einen Bereich eines Laufwerks als Loop-Gerät ein.
func losetupRegion(path string, off, size int64) (string, error) {
	out, err := exec.Command("losetup", "-f", "--show", "-o", strconv.FormatInt(off, 10), "--sizelimit", strconv.FormatInt(size, 10), path).Output()
	if err != nil {
		return "", fmt.Errorf("losetup: %v", err)
	}
	return strings.TrimSpace(string(out)), nil
}
