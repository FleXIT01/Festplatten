package resize

import (
	"encoding/binary"
	"fmt"
	"sort"

	"github.com/flexit01/festplatten/internal/disk"
)

// rw ist der Zugriff auf das Laufwerk (disk.Device oder Testdatei).
type rw interface {
	ReadAt(p []byte, off int64) (int, error)
	WriteAt(p []byte, off int64) (int, error)
}

const blk = 4096

// bio liest und schreibt beliebige Bereiche in ausgerichteten 4-KiB-Blöcken (O_DIRECT, 4Kn-Laufwerke).
type bio struct {
	d     rw
	dirty map[int64][]byte // Schreibpuffer für kleine Änderungen (Verzeichniseinträge)
}

func (b *bio) read(off int64, n int) ([]byte, error) {
	start := off &^ (blk - 1)
	end := (off + int64(n) + blk - 1) &^ (blk - 1)
	buf := disk.AlignedBuf(int(end - start))
	if _, err := b.d.ReadAt(buf, start); err != nil {
		return nil, err
	}
	// gepufferte, noch nicht geschriebene Änderungen einblenden
	for o := start; o < end; o += blk {
		if p, ok := b.dirty[o]; ok {
			copy(buf[o-start:], p)
		}
	}
	out := make([]byte, n)
	copy(out, buf[off-start:])
	return out, nil
}

// write schreibt sofort (Lesen-Ändern-Schreiben an den Rändern).
func (b *bio) write(off int64, p []byte) error {
	start := off &^ (blk - 1)
	end := (off + int64(len(p)) + blk - 1) &^ (blk - 1)
	buf := disk.AlignedBuf(int(end - start))
	if start != off || end != off+int64(len(p)) {
		if _, err := b.d.ReadAt(buf, start); err != nil {
			return err
		}
	}
	copy(buf[off-start:], p)
	_, err := b.d.WriteAt(buf, start)
	for o := start; o < end; o += blk {
		delete(b.dirty, o)
	}
	return err
}

// patch ändert wenige Bytes gepuffert; flush schreibt alle geänderten Blöcke.
func (b *bio) patch(off int64, p []byte) error {
	for len(p) > 0 {
		blkOff := off &^ (blk - 1)
		cur, ok := b.dirty[blkOff]
		if !ok {
			c, err := b.read(blkOff, blk)
			if err != nil {
				return err
			}
			cur = c
			b.dirty[blkOff] = cur
		}
		n := copy(cur[off-blkOff:], p)
		p, off = p[n:], off+int64(n)
	}
	return nil
}

func (b *bio) flush() error {
	keys := make([]int64, 0, len(b.dirty))
	for k := range b.dirty {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		buf := disk.AlignedBuf(blk)
		copy(buf, b.dirty[k])
		if _, err := b.d.WriteAt(buf, k); err != nil {
			return err
		}
	}
	b.dirty = map[int64][]byte{}
	return nil
}

// fatVol ist ein geöffnetes FAT16/FAT32/exFAT-Volume.
type fatVol struct {
	io       *bio
	base     int64 // Byte-Offset des Volumes
	kind     string
	bps      int64 // Byte je Sektor
	spc      int64 // Sektoren je Cluster
	csz      int64 // Byte je Cluster
	fatStart int64 // Sektor (relativ zum Volume)
	fatLen   int64 // Sektoren je FAT
	nfats    int64
	rootSecs int64 // FAT16: fester Wurzelbereich
	heap     int64 // Sektor von Cluster 2
	count    uint32
	totSec   int64
	rootClus uint32
	fat      []uint32
	fat01    [2]uint32
	boot     []byte // Sektor 0 (bzw. exFAT: Sektoren 0–11)
}

func (v *fatVol) exfat() bool { return v.kind == "exFAT" }

func (v *fatVol) eoc() uint32 {
	switch v.kind {
	case "FAT16":
		return 0xFFFF
	case "FAT32":
		return 0x0FFFFFFF
	}
	return 0xFFFFFFFF
}

func (v *fatVol) bad() uint32 {
	switch v.kind {
	case "FAT16":
		return 0xFFF7
	case "FAT32":
		return 0x0FFFFFF7
	}
	return 0xFFFFFFF7
}

func (v *fatVol) entSize() int64 {
	if v.kind == "FAT16" {
		return 2
	}
	return 4
}

func (v *fatVol) clusOff(c uint32) int64 { return v.base + v.heap*v.bps + int64(c-2)*v.csz }

func le16b(b []byte, o int) uint32 { return uint32(binary.LittleEndian.Uint16(b[o:])) }
func le32b(b []byte, o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }

// openFATVol liest Bootsektor und FAT.
func openFATVol(d rw, base int64) (*fatVol, error) {
	v := &fatVol{io: &bio{d: d, dirty: map[int64][]byte{}}, base: base}
	b, err := v.io.read(base, 512)
	if err != nil {
		return nil, err
	}
	if string(b[3:11]) == "EXFAT   " {
		err = v.parseExFATBoot(b)
	} else {
		err = v.parseFATBoot(b)
	}
	if err != nil {
		return nil, err
	}
	v.csz = v.bps * v.spc
	if v.count == 0 || v.count > maxFATClusters {
		return nil, fmt.Errorf("%s mit %d Clustern: zu groß für den Umbau (höchstens %d)", v.kind, v.count, maxFATClusters)
	}
	if v.fatLen*v.bps/v.entSize() < int64(v.count)+2 {
		return nil, fmt.Errorf("%s: FAT zu klein für die Clusterzahl", v.kind)
	}
	if err := v.readFAT(); err != nil {
		return nil, err
	}
	return v, nil
}

// parseExFATBoot übernimmt die Lage aus dem exFAT-Bootsektor b und liest den ganzen Bootbereich.
func (v *fatVol) parseExFATBoot(b []byte) error {
	v.kind = "exFAT"
	if b[108] < 9 || b[108] > 12 || int(b[108])+int(b[109]) > 25 {
		return fmt.Errorf("exFAT: unplausible Sektor-/Clustergröße")
	}
	v.bps = 1 << b[108]
	v.spc = 1 << b[109]
	v.fatStart = int64(le32b(b, 80))
	v.fatLen = int64(le32b(b, 84))
	v.heap = int64(le32b(b, 88))
	v.count = le32b(b, 92)
	v.rootClus = le32b(b, 96)
	v.nfats = int64(b[110])
	v.totSec = int64(binary.LittleEndian.Uint64(b[72:]))
	if v.nfats != 1 && v.nfats != 2 {
		return fmt.Errorf("exFAT: %d FATs werden nicht unterstützt", v.nfats)
	}
	var err error
	v.boot, err = v.io.read(v.base, int(12*v.bps))
	return err
}

// parseFATBoot übernimmt die Lage aus dem Bootsektor b von FAT16 oder FAT32.
func (v *fatVol) parseFATBoot(b []byte) error {
	if b[510] != 0x55 || b[511] != 0xAA || !looksFAT(b) {
		return fmt.Errorf("kein FAT-Bootsektor")
	}
	v.bps = int64(binary.LittleEndian.Uint16(b[11:]))
	v.spc = int64(b[13])
	res := int64(binary.LittleEndian.Uint16(b[14:]))
	v.nfats = int64(b[16])
	rootEnt := int64(binary.LittleEndian.Uint16(b[17:]))
	v.fatLen = int64(binary.LittleEndian.Uint16(b[22:]))
	if v.fatLen == 0 {
		v.fatLen = int64(le32b(b, 36))
	}
	v.totSec = int64(binary.LittleEndian.Uint16(b[19:]))
	if v.totSec == 0 {
		v.totSec = int64(le32b(b, 32))
	}
	v.fatStart = res
	v.rootSecs = (rootEnt*32 + v.bps - 1) / v.bps
	v.heap = res + v.nfats*v.fatLen + v.rootSecs
	if v.spc == 0 || v.totSec <= v.heap {
		return fmt.Errorf("FAT: unplausible Größen")
	}
	v.count = uint32((v.totSec - v.heap) / v.spc)
	switch {
	case v.count < 4085:
		return fmt.Errorf("FAT12 wird beim Umbau nicht unterstützt (nur verschieben)")
	case v.count < 65525:
		v.kind = "FAT16"
	default:
		v.kind = "FAT32"
		v.rootClus = le32b(b, 44)
	}
	v.boot = b
	return nil
}

// readFAT liest die erste FAT in den Speicher.
func (v *fatVol) readFAT() error {
	raw, err := v.io.read(v.base+v.fatStart*v.bps, int((int64(v.count)+2)*v.entSize()))
	if err != nil {
		return err
	}
	v.fat = make([]uint32, v.count+2)
	for i := range v.fat {
		if v.kind == "FAT16" {
			v.fat[i] = uint32(binary.LittleEndian.Uint16(raw[i*2:]))
		} else {
			v.fat[i] = binary.LittleEndian.Uint32(raw[i*4:])
			if v.kind == "FAT32" {
				v.fat[i] &= 0x0FFFFFFF
			}
		}
	}
	v.fat01 = [2]uint32{v.fat[0], v.fat[1]}
	return nil
}

func syncRW(d rw) error {
	if s, ok := d.(interface{ Sync() error }); ok {
		return s.Sync()
	}
	return nil
}
