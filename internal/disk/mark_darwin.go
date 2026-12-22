package disk

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// Mark liefert eine Kennung aller angeschlossenen Laufwerke und Partitionen; sie ändert sich beim An- und
// Abstecken. Dafür genügen die Einträge in /dev – kein Laufwerk wird geöffnet oder aufgeweckt.
func Mark() string {
	ents, _ := os.ReadDir("/dev")
	var b strings.Builder
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "disk") {
			continue
		}
		var st syscall.Stat_t
		if syscall.Stat("/dev/"+e.Name(), &st) == nil {
			fmt.Fprintf(&b, "%s %d %d\n", e.Name(), st.Rdev, st.Ino)
		}
	}
	return b.String()
}
