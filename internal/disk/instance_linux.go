package disk

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const blkGetDiskSeq = 0x80081280 // ab Linux 5.15

// instanceOf liefert die Kennung dieses einen Ansteckens (siehe Info.Instance). Der Kernel zählt jedes neu
// erschienene Laufwerk und jede neue Karte im Kartenleser hoch; ältere Kernel legen wenigstens den Eintrag
// in /dev jedes Mal neu an.
func instanceOf(name string) string {
	if s := readStr("/sys/block/" + name + "/diskseq"); s != "" {
		return "s" + s
	}
	return nodeInstance("/dev/" + name)
}

func nodeInstance(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return ""
	}
	return fmt.Sprintf("i%d", st.Ino)
}

// openMark merkt sich beim Öffnen, welches Anstecken hinter dem Griff steckt (0: Kernel zu alt).
func openMark(f *os.File) uint64 {
	var seq uint64
	if ioctlPtr(f.Fd(), blkGetDiskSeq, unsafe.Pointer(&seq)) != nil {
		return 0
	}
	return seq
}

// lost: Der Griff bleibt nach dem Abstecken gültig, der Kernel setzt nur die Größe auf 0. Eine getauschte
// Karte im selben Kartenleser zählt diskseq hoch.
func (d *dev) lost() bool {
	var size uint64
	if ioctlPtr(d.f.Fd(), blkGetSize64, unsafe.Pointer(&size)) != nil { // 32 Bit: andere Nummer
		end, err := d.f.Seek(0, 2)
		if err != nil {
			return true
		}
		size = uint64(end)
	}
	return size == 0 && d.size > 0 || d.mark != 0 && openMark(d.f) != d.mark
}
