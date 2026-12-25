package disk

import (
	"errors"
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

// lost: Solange der Griff offen ist, nennt macOS auch nach dem Abstecken weiter die alte Größe. Erst beim Lesen
// kommt sofort ENXIO („kein Medium“), ein defekter Sektor meldet dagegen EIO. Anfang und Ende müssen es melden,
// denn einzelne Laufwerke antworten auch auf eine kaputte Stelle mit ENXIO.
func (d *dev) lost() bool {
	var cnt uint64
	if ioctlPtr(d.f.Fd(), dkiocGetBlockCount, unsafe.Pointer(&cnt)) != nil || cnt == 0 && d.size > 0 {
		return true
	}
	b := AlignedBuf(d.sector)
	for _, off := range []int64{0, d.size - int64(d.sector)} {
		if _, err := d.f.ReadAt(b, off); !errors.Is(err, syscall.ENXIO) && !errors.Is(err, syscall.ENODEV) {
			return false
		}
	}
	return true
}
