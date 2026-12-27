package photos

// Aufnahmedatum aus Dateien, die aus „Boxen“ bestehen (ISO-BMFF): HEIC/HEIF, Canon CR3, MP4 und MOV.
// Längen stammen aus der Datei: jede wird gegen das Ende geprüft, gelesen wird nur wenig.

import (
	"bytes"
	"encoding/binary"
	"io"
	"time"

	"github.com/flexit01/festplatten/internal/num"
)

const (
	maxExif  = 256 << 10 // so viel wird von einem Exif-Block höchstens gelesen
	maxIndex = 1 << 20   // ebenso von den Verzeichnissen (iinf, iloc)
	maxBoxes = 100000    // mehr Boxen hat keine echte Datei auf einer Ebene
)

// box ist der Inhalt einer Box: von body bis end.
type box struct {
	typ       string
	body, end int64
}

// walkBoxes ruft fn für jede Box zwischen off und end auf, bis fn false liefert. Eine abgeschnittene
// letzte Box (nach einer Rettung möglich) endet bei end.
func walkBoxes(r io.ReaderAt, off, end int64, fn func(box) bool) {
	var h [16]byte
	for i := 0; i < maxBoxes && off >= 0 && end-off >= 8; i++ {
		if _, err := r.ReadAt(h[:8], off); err != nil {
			return
		}
		size, hdr := uint64(binary.BigEndian.Uint32(h[:])), int64(8)
		switch size {
		case 0: // bis zum Ende
			size = uint64(end - off)
		case 1: // Länge als 64-Bit-Zahl dahinter
			if _, err := r.ReadAt(h[8:16], off+8); err != nil {
				return
			}
			size, hdr = binary.BigEndian.Uint64(h[8:]), 16
		}
		if size < uint64(hdr) {
			return
		}
		next := end
		if size < uint64(end-off) {
			next = off + int64(size)
		}
		if next-off < hdr || !fn(box{string(h[4:8]), off + hdr, next}) {
			return
		}
		off = next
	}
}

// findBox sucht die erste Box dieser Art zwischen off und end.
func findBox(r io.ReaderAt, off, end int64, typ string) (found box, ok bool) {
	walkBoxes(r, off, end, func(b box) bool {
		if b.typ == typ {
			found, ok = b, true
		}
		return !ok
	})
	return found, ok
}

// content liest den Inhalt der Box, höchstens max Bytes.
func (b box) content(r io.ReaderAt, max int64) []byte {
	return readRange(r, b.body, b.end-b.body, max)
}

// readRange liest n Bytes ab off, höchstens max; am Dateiende entsprechend weniger.
func readRange(r io.ReaderAt, off, n, max int64) []byte {
	if n > max {
		n = max
	}
	if off < 0 || n <= 0 {
		return nil
	}
	buf := make([]byte, n)
	got, _ := r.ReadAt(buf, off)
	return buf[:got]
}

// isBMFF sagt, ob eine Datei so anfängt: meist „ftyp“, ältere QuickTime-Filme auch ohne.
func isBMFF(typ string) bool {
	switch typ {
	case "ftyp", "moov", "mdat", "wide", "free", "skip", "pnot":
		return true
	}
	return false
}

// bmffTime liefert das Aufnahmedatum einer HEIC-, CR3-, MP4- oder MOV-Datei.
func bmffTime(r io.ReaderAt, size int64) (time.Time, bool) {
	if meta, ok := findBox(r, 0, size, "meta"); ok {
		if tiff := heifExif(r, meta); tiff != nil {
			return exifTime(exifDateTime(tiff))
		}
	}
	moov, ok := findBox(r, 0, size, "moov")
	if !ok {
		return time.Time{}, false
	}
	if t, ok := exifTime(canonDate(r, moov)); ok {
		return t, true
	}
	if t, ok := appleTime(r, moov); ok {
		return t, true
	}
	return movieTime(r, moov)
}

// canonUUID kennzeichnet in CR3-Dateien die Box mit den Aufnahmedaten.
var canonUUID = []byte{0x85, 0xc0, 0xb6, 0x87, 0x82, 0x0f, 0x11, 0xe0, 0x81, 0x11, 0xf4, 0xce, 0x46, 0x2b, 0x6a, 0x48}

// canonDate liest CMT2 (Aufnahmedaten), sonst CMT1 (Datum der Datei); beides sind TIFF-Strukturen.
func canonDate(r io.ReaderAt, moov box) string {
	var cmt1, cmt2 []byte
	walkBoxes(r, moov.body, moov.end, func(b box) bool {
		if b.typ != "uuid" || !bytes.Equal(readRange(r, b.body, 16, b.end-b.body), canonUUID) {
			return true
		}
		walkBoxes(r, b.body+16, b.end, func(c box) bool {
			switch c.typ {
			case "CMT1":
				cmt1 = c.content(r, maxExif)
			case "CMT2":
				cmt2 = c.content(r, maxExif)
			}
			return true
		})
		return false
	})
	if s := exifDateTime(cmt2); s != "" {
		return s
	}
	return exifDateTime(cmt1)
}

// heifExif liefert die TIFF-Struktur des Exif-Eintrags einer HEIF-Datei: iinf nennt seine Nummer,
// iloc die Stelle in der Datei.
func heifExif(r io.ReaderAt, meta box) []byte {
	start := meta.body + 4 // Version und Flags
	iinf, ok1 := findBox(r, start, meta.end, "iinf")
	iloc, ok2 := findBox(r, start, meta.end, "iloc")
	if !ok1 || !ok2 {
		return nil
	}
	id, ok := exifItem(r, iinf)
	if !ok {
		return nil
	}
	off, length, ok := itemLocation(iloc.content(r, maxIndex), id)
	if !ok {
		return nil
	}
	item := readRange(r, off, length, maxExif)
	if len(item) < 4 {
		return nil
	}
	skip := binary.BigEndian.Uint32(item) // Abstand bis zum TIFF-Kopf (meist „Exif\0\0“)
	if uint64(skip) >= uint64(len(item)-4) {
		return nil
	}
	return item[4+num.Len(skip):]
}

// exifItem sucht in iinf den Eintrag der Art „Exif“.
func exifItem(r io.ReaderAt, iinf box) (id uint32, ok bool) {
	head := readRange(r, iinf.body, 1, iinf.end-iinf.body)
	if len(head) == 0 {
		return 0, false
	}
	first := iinf.body + 6 // Version, Flags, Anzahl (16 Bit)
	if head[0] != 0 {
		first += 2 // Anzahl mit 32 Bit
	}
	walkBoxes(r, first, iinf.end, func(b box) bool {
		e := b.content(r, 16)
		switch {
		case b.typ != "infe" || len(e) < 12:
		case e[0] == 2 && string(e[8:12]) == "Exif":
			id, ok = uint32(binary.BigEndian.Uint16(e[4:])), true
		case e[0] == 3 && len(e) >= 14 && string(e[10:14]) == "Exif":
			id, ok = binary.BigEndian.Uint32(e[4:]), true
		}
		return !ok
	})
	return id, ok
}

// fields liest nacheinander Zahlen fester Breite; bad, sobald etwas fehlt oder nicht passt.
type fields struct {
	b   []byte
	bad bool
}

func (f *fields) uint(width int) uint64 {
	if width > 8 || width > len(f.b) {
		f.bad, f.b = true, nil
		return 0
	}
	var v uint64
	for _, c := range f.b[:width] {
		v = v<<8 | uint64(c)
	}
	f.b = f.b[width:]
	return v
}

// itemLocation sucht in iloc Stelle und Länge des Eintrags id (erstes Stück, Ablage in der Datei).
func itemLocation(iloc []byte, id uint32) (off, length int64, ok bool) {
	f := &fields{b: iloc}
	version := f.uint(1)
	f.uint(3)
	sizes := f.uint(2)
	offSize, lenSize, baseSize, indexSize := int(sizes>>12), int(sizes>>8&15), int(sizes>>4&15), int(sizes&15)
	countSize := 2
	if version >= 2 {
		countSize = 4
	}
	if version == 0 {
		indexSize = 0
	}
	count := f.uint(countSize)
	for i := uint64(0); i < count && !f.bad; i++ {
		item := f.uint(countSize)
		method := uint64(0)
		if version > 0 {
			method = f.uint(2) & 15
		}
		f.uint(2) // Datenverweis
		base := f.uint(baseSize)
		extents := f.uint(2)
		for e := uint64(0); e < extents && !f.bad; e++ {
			f.uint(indexSize)
			o, l := f.uint(offSize), f.uint(lenSize)
			if e == 0 && item == uint64(id) && method == 0 && !f.bad {
				pos := base + o
				if pos < base || pos > 1<<62 || l > 1<<62 {
					return 0, 0, false
				}
				return int64(pos), int64(l), true
			}
		}
	}
	return 0, 0, false
}
