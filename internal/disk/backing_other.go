//go:build !linux

package disk

// DropBackingCache: Außer unter Linux genügt das Öffnen ohne Zwischenspeicher.
func DropBackingCache(string) bool { return true }
