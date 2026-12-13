//go:build !linux

package loopdev

import "fmt"

// Attach gibt es nur unter Linux.
func Attach(path string, off, size int64, readOnly bool) (string, error) {
	return "", fmt.Errorf("Loop-Geräte gibt es nur unter Linux (bzw. im fpt-Live-System)")
}

// Detach gibt es nur unter Linux.
func Detach(dev string) error { return nil }

// FlushBuffers gibt es nur unter Linux.
func FlushBuffers(dev string) {}
