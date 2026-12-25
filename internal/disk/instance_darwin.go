package disk

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// nodeInstance liefert die Kennung dieses einen Ansteckens (siehe Info.Instance): macOS legt den Eintrag in
// /dev bei jedem Anstecken neu an und zählt dabei seine Nummer hoch.
func nodeInstance(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return ""
	}
	return fmt.Sprintf("i%d", st.Ino)
}

func openMark(*os.File) uint64 { return 0 }

// lost: Nach dem Abstecken beantwortet macOS keine Abfragen mehr über den alten Griff.
func (d *dev) lost() bool {
	var cnt uint64
	return ioctlPtr(d.f.Fd(), dkiocGetBlockCount, unsafe.Pointer(&cnt)) != nil || cnt == 0 && d.size > 0
}
