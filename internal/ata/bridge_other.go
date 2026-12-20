//go:build !linux

package ata

// usbIDOf: Unter Windows und macOS ist die USB-Kennung des Gehäuses über den Laufwerkspfad nicht
// direkt erreichbar; NVMe-SSDs in USB-Gehäusen werden dort über das Live-System oder Linux ausgelesen.
func usbIDOf(dev string) (uint16, uint16, bool) { return 0, 0, false }
