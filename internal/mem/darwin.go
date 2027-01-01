//go:build darwin

package mem

import (
	"encoding/binary"
	"syscall"
)

// system: macOS nennt den freien Anteil in Prozent, samt allem, was es sofort hergeben kann.
func system() (state, bool) {
	b, err := syscall.Sysctl("hw.memsize") // die letzte Null schneidet Go ab
	if err != nil || len(b) > 8 {
		return state{}, false
	}
	var raw [8]byte
	copy(raw[:], b)
	total := int64(binary.LittleEndian.Uint64(raw[:]))
	level, err := syscall.SysctlUint32("kern.memorystatus_level")
	if err != nil || level > 100 || total <= 0 {
		return state{}, false
	}
	return state{total: total, avail: total / 100 * int64(level), swap: total}, true // macOS legt Auslagerungsdateien nach Bedarf an
}
