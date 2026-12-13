//go:build !linux

package resize

import "fmt"

// ProbeNeed schätzt den Platzbedarf des Probelaufs.
func ProbeNeed(pl *Plan) int64 { return 0 }

// ProbeAvailable: Probelauf gibt es nur unter Linux (device-mapper).
func ProbeAvailable(pl *Plan, dir string) error {
	return fmt.Errorf("Probelauf gibt es nur unter Linux bzw. im fpt-Live-System")
}

// Probe: nur Linux.
func Probe(path string, size int64, pl *Plan, dir string, opt Options) error {
	return ProbeAvailable(pl, dir)
}
