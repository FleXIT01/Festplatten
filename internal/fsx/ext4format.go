package fsx

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sort"
	"time"
)

const (
	extBlock    = 4096
	extPerGrp   = 8 * extBlock // Blöcke je Gruppe: ein Bitmap-Block
	extInodeLen = 256
	extDescLen  = 32
	extFirst    = 11 // erster freier Inode; 1–10 sind vergeben
	extJournal  = 8
)

// ext4Layout ist die Aufteilung eines neuen ext4.
type ext4Layout struct {
	w              WriterAt
	off            int64
	blocks, groups int64
	ipg            int64 // Inodes je Gruppe
	gdt            int64 // Blöcke der Gruppentabelle
	uuid           [16]byte
	now            uint32
	free           []int64 // je Gruppe: belegte Blöcke ab Gruppenanfang
	desc           []byte
}

// FormatExt4 legt ein leeres ext4 mit Journal an, auf allen Systemen gleich und ohne mkfs. files sind kleine Dateien
// (höchstens 4 KiB) für den Hauptordner.
func FormatExt4(w WriterAt, off, size int64, label string, files map[string]string) error {
	if size < 64<<20 {
		return fmt.Errorf("Für ext4 braucht es mindestens 64 MB")
	}
	if size > 8<<40 {
		return fmt.Errorf("ext4 geht in fpt nur bis 8 TB")
	}
	if len(label) > 16 {
		return fmt.Errorf("Der Name darf bei %s höchstens %d Zeichen haben", "ext4", 16)
	}
	l := &ext4Layout{w: w, off: off, blocks: size / extBlock, now: uint32(time.Now().Unix())}
	if _, err := rand.Read(l.uuid[:]); err != nil {
		return err
	}
	l.uuid[6], l.uuid[8] = l.uuid[6]&0x0F|0x40, l.uuid[8]&0x3F|0x80
	l.plan()
	journal := l.journalBlocks()
	first := l.free[0]
	names := make([]string, 0, len(files))
	for n, c := range files {
		if len(c) == 0 || len(c) > extBlock || len(n) > 200 {
			return fmt.Errorf("Für ext4 ist hier zu wenig Platz")
		}
		names = append(names, n)
	}
	sort.Strings(names)
	// Gruppe 0: Hauptordner, lost+found, Dateien, Journal
	l.free[0] += 2 + int64(len(names)) + journal
	if l.free[0] > extPerGrp || l.free[0] > l.blocks {
		return fmt.Errorf("Für ext4 ist hier zu wenig Platz")
	}
	if err := l.writeGroups(int64(len(names))); err != nil {
		return err
	}
	if err := l.writeInodes(first, journal, names, files); err != nil {
		return err
	}
	return l.writeSuper(label, first+2+int64(len(names)), journal, int64(len(names)))
}

func (l *ext4Layout) hasSuper(g int64) bool {
	if g <= 1 {
		return true
	}
	for _, b := range []int64{3, 5, 7} {
		for p := b; p <= g; p *= b {
			if p == g {
				return true
			}
		}
	}
	return false
}

// plan teilt in Gruppen auf; ein letzter Rest, der kaum mehr als seine Verwaltung fasst, bleibt frei.
func (l *ext4Layout) plan() {
	l.ipg = extPerGrp * extBlock / 16384
	if l.blocks < extPerGrp {
		l.ipg = (l.blocks/4 + 15) / 16 * 16
	}
	for {
		l.groups = (l.blocks + extPerGrp - 1) / extPerGrp
		l.gdt = (l.groups*extDescLen + extBlock - 1) / extBlock
		l.free = make([]int64, l.groups)
		for g := range l.free {
			l.free[g] = 2 + l.table()
			if l.hasSuper(int64(g)) {
				l.free[g] += 1 + l.gdt
			}
		}
		last := l.groups - 1
		if last == 0 || l.size(last) >= l.free[last]+64 {
			return
		}
		l.blocks = last * extPerGrp
	}
}

func (l *ext4Layout) table() int64 { return l.ipg * extInodeLen / extBlock }

func (l *ext4Layout) size(g int64) int64 {
	if n := l.blocks - g*extPerGrp; n < extPerGrp {
		return n
	}
	return extPerGrp
}

func (l *ext4Layout) journalBlocks() int64 {
	switch {
	case l.blocks < 1<<16: // unter 256 MB
		return 1024
	case l.blocks < 1<<18:
		return 4096
	case l.blocks < 1<<20:
		return 8192
	}
	return 16384
}

func (l *ext4Layout) put(block int64, b []byte) error {
	_, err := l.w.WriteAt(b, l.off+block*extBlock)
	return err
}

// zero nullt n Blöcke in großen Stücken.
func (l *ext4Layout) zero(block, n int64) error {
	z := make([]byte, 1<<20)
	for n > 0 {
		k := int64(len(z) / extBlock)
		if k > n {
			k = n
		}
		if err := l.put(block, z[:k*extBlock]); err != nil {
			return err
		}
		block, n = block+k, n-k
	}
	return nil
}

// writeGroups schreibt Bitmaps und Gruppentabelle.
func (l *ext4Layout) writeGroups(files int64) error {
	le := binary.LittleEndian
	l.desc = make([]byte, l.gdt*extBlock)
	for g := int64(0); g < l.groups; g++ {
		meta := g * extPerGrp
		if l.hasSuper(g) {
			meta += 1 + l.gdt
		}
		used, dirs := int64(0), 0
		d := l.desc[g*extDescLen : (g+1)*extDescLen]
		le.PutUint16(d[18:], 1) // Inodes dieser Gruppe sind noch nie benutzt
		if g == 0 {
			used, dirs = extFirst+files, 2
			le.PutUint16(d[18:], 4) // Inodetabelle ist genullt
		}
		le.PutUint32(d[0:], uint32(meta))
		le.PutUint32(d[4:], uint32(meta+1))
		le.PutUint32(d[8:], uint32(meta+2))
		le.PutUint16(d[12:], uint16(l.size(g)-l.free[g]))
		le.PutUint16(d[14:], uint16(l.ipg-used))
		le.PutUint16(d[16:], uint16(dirs))
		le.PutUint16(d[28:], uint16(l.ipg-used))
		var num [4]byte
		le.PutUint32(num[:], uint32(g))
		crc := crc16(0xFFFF, l.uuid[:])
		le.PutUint16(d[30:], crc16(crc16(crc, num[:]), d[:30]))

		maps := make([]byte, 2*extBlock)
		setBits(maps[:extBlock], 0, l.free[g])
		setBits(maps[:extBlock], l.size(g), extPerGrp)
		setBits(maps[extBlock:], 0, used)
		setBits(maps[extBlock:], l.ipg, extPerGrp)
		if err := l.put(meta, maps); err != nil {
			return err
		}
	}
	return l.zero(1+l.gdt+2, l.table())
}

func setBits(b []byte, from, to int64) {
	for i := from; i < to; i++ {
		b[i/8] |= 1 << uint(i%8)
	}
}

// crc16 wie im Linux-Kern (Polynom 0xA001).
func crc16(c uint16, b []byte) uint16 {
	for _, x := range b {
		c ^= uint16(x)
		for i := 0; i < 8; i++ {
			c = c>>1 ^ 0xA001*(c&1)
		}
	}
	return c
}

// inode baut einen Inode mit genau einem zusammenhängenden Bereich.
func (l *ext4Layout) inode(mode, links uint16, start, blocks, size int64) []byte {
	le := binary.LittleEndian
	b := make([]byte, extInodeLen)
	le.PutUint16(b[0:], mode)
	le.PutUint32(b[4:], uint32(size))
	for _, o := range []int{8, 12, 16, 0x90} {
		le.PutUint32(b[o:], l.now)
	}
	le.PutUint16(b[26:], links)
	le.PutUint32(b[28:], uint32(blocks*extBlock/512))
	le.PutUint32(b[32:], 0x80000) // Extents
	e := b[40:]
	le.PutUint16(e[0:], 0xF30A)
	le.PutUint16(e[2:], 1)
	le.PutUint16(e[4:], 4)
	le.PutUint16(e[16:], uint16(blocks))
	le.PutUint32(e[20:], uint32(start))
	le.PutUint16(b[0x80:], 32)
	return b
}

type extDirName struct {
	ino  uint32
	kind byte // 1 Datei, 2 Ordner
	name string
}

func dirBlock(list []extDirName) []byte {
	b := make([]byte, extBlock)
	o := 0
	for i, e := range list {
		n := (8 + len(e.name) + 3) / 4 * 4
		if i == len(list)-1 {
			n = extBlock - o
		}
		binary.LittleEndian.PutUint32(b[o:], e.ino)
		binary.LittleEndian.PutUint16(b[o+4:], uint16(n))
		b[o+6], b[o+7] = byte(len(e.name)), e.kind
		copy(b[o+8:], e.name)
		o += n
	}
	return b
}

// writeInodes legt Hauptordner, lost+found, die Dateien und das Journal an.
func (l *ext4Layout) writeInodes(first, journal int64, names []string, files map[string]string) error {
	table := make([]byte, 2*extBlock) // Inodes 1–32
	set := func(ino int, b []byte) { copy(table[(ino-1)*extInodeLen:], b) }
	if extFirst+len(names) > len(table)/extInodeLen {
		return fmt.Errorf("Für ext4 ist hier zu wenig Platz")
	}
	root := []extDirName{{2, 2, "."}, {2, 2, ".."}, {extFirst, 2, "lost+found"}}
	set(2, l.inode(0x41ED, 3, first, 1, extBlock))
	set(extFirst, l.inode(0x41C0, 2, first+1, 1, extBlock))
	if err := l.put(first+1, dirBlock([]extDirName{{extFirst, 2, "."}, {2, 2, ".."}})); err != nil {
		return err
	}
	for i, n := range names {
		ino := extFirst + 1 + i
		root = append(root, extDirName{uint32(ino), 1, n})
		set(ino, l.inode(0x81A4, 1, first+2+int64(i), 1, int64(len(files[n]))))
		b := make([]byte, extBlock)
		copy(b, files[n])
		if err := l.put(first+2+int64(i), b); err != nil {
			return err
		}
	}
	if err := l.put(first, dirBlock(root)); err != nil {
		return err
	}
	start := first + 2 + int64(len(names))
	set(extJournal, l.inode(0x8180, 1, start, journal, journal*extBlock))
	// Alte Reste im Journal könnten sonst später als echte Einträge gelten.
	if err := l.zero(start, journal); err != nil {
		return err
	}
	be := binary.BigEndian
	j := make([]byte, extBlock)
	for i, v := range map[int]uint32{0: 0xC03B3998, 4: 4, 12: extBlock, 16: uint32(journal), 20: 1, 24: 1, 0x40: 1} {
		be.PutUint32(j[i:], v)
	}
	copy(j[0x30:], l.uuid[:])
	if err := l.put(start, j); err != nil {
		return err
	}
	return l.put(1+l.gdt+2, table)
}

// writeSuper schreibt Superblock und Gruppentabelle, zuerst die Sicherungen: Bricht es ab, ist der Anfang noch leer.
func (l *ext4Layout) writeSuper(label string, jstart, journal, files int64) error {
	le := binary.LittleEndian
	free := int64(0)
	for g := range l.free {
		free += l.size(int64(g)) - l.free[g]
	}
	s := make([]byte, 1024)
	for o, v := range map[int]uint32{
		0: uint32(l.groups * l.ipg), 4: uint32(l.blocks), 12: uint32(free), 16: uint32(l.groups*l.ipg - extFirst - files),
		24: 2, 28: 2, 32: extPerGrp, 36: extPerGrp, 40: uint32(l.ipg), 48: l.now, 64: l.now,
		76: 1, 84: extFirst,
		0x5C: 0x4 | 0x8,       // Journal, erweiterte Attribute
		0x60: 0x2 | 0x40,      // Dateityp im Ordner, Extents
		0x64: 1 | 2 | 16 | 64, // wenige Sicherungen, große Dateien, Prüfsummen der Gruppen, große Inodes
		0xE0: extJournal, 0x108: l.now,
	} {
		le.PutUint32(s[o:], v)
	}
	le.PutUint16(s[54:], 0xFFFF)
	le.PutUint16(s[56:], 0xEF53)
	le.PutUint16(s[58:], 1)
	le.PutUint16(s[60:], 1)
	le.PutUint16(s[88:], extInodeLen)
	copy(s[0x68:], l.uuid[:])
	copy(s[0x78:0x88], label)
	s[0xFD] = 1 // Kopie des Journal-Inodes folgt
	copy(s[0x10C:], l.inode(0, 0, jstart, journal, 0)[40:100])
	le.PutUint32(s[0x10C+64:], uint32(journal*extBlock))
	le.PutUint16(s[0x15C:], 32)
	le.PutUint16(s[0x15E:], 32)
	for g := l.groups - 1; g >= 0; g-- {
		if !l.hasSuper(g) {
			continue
		}
		b := make([]byte, extBlock+len(l.desc))
		at := 0
		if g == 0 {
			at = 1024
		}
		copy(b[at:], s)
		le.PutUint16(b[at+90:], uint16(g))
		copy(b[extBlock:], l.desc)
		if err := l.put(g*extPerGrp, b); err != nil {
			return err
		}
	}
	return nil
}
