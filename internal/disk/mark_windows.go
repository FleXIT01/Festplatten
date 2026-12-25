package disk

import (
	"encoding/binary"
	"fmt"
	"strings"
	"syscall"
)

// Mark liefert eine Kennung aller angeschlossenen Laufwerke; sie ändert sich beim An- und Abstecken.
// Abgefragt werden nur Angaben, die Windows schon im Speicher hat (Gerätebeschreibung, Laufwerksbuchstaben) –
// die Laufwerke werden ohne Lese-/Schreibrecht geöffnet, schlafende Platten schlafen weiter.
func Mark() string {
	var b strings.Builder
	misses := 0
	for n := 0; n < 128 && misses < 16; n++ {
		h, err := openHandle(fmt.Sprintf(`\\.\PhysicalDrive%d`, n), 0, 0)
		if err != nil {
			misses++
			continue
		}
		misses = 0
		desc := queryProperty(h, 0, 1024)
		fmt.Fprintf(&b, "%d %x\n", n, desc)
		if len(desc) >= 36 && desc[10] != 0 { // Kartenleser: eine neue Karte ändert nur die Größe
			geo := make([]byte, 256)
			if _, err := ioctl(h, ioctlDiskGetDriveGeometryEx, nil, geo); err == nil {
				fmt.Fprintf(&b, " %d\n", binary.LittleEndian.Uint64(geo[24:]))
			}
		}
		syscall.CloseHandle(h)
	}
	fmt.Fprintf(&b, "%v\n", arrivals()) // dasselbe Laufwerk kurz ab- und wieder angesteckt
	letters, _, _ := k32.NewProc("GetLogicalDrives").Call()
	fmt.Fprintf(&b, "%x\n", letters)
	return b.String()
}
