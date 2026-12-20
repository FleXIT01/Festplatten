//go:build !windows

package app

import "github.com/flexit01/festplatten/internal/disk"

// liveSnapshot: nur unter Windows (Schattenkopien). Unter Linux/macOS wird direkt gelesen – für das
// laufende System empfiehlt sich das Live-System oder LVM-/APFS-Snapshots.
func liveSnapshot(src disk.Device, path string) (disk.Device, func(), error) {
	return src, func() {}, nil
}
