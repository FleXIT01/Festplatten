package fsx

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// FAT ist ein geöffnetes FAT12/16/32- oder exFAT-Volume.
type FAT struct {
	r        ReaderAt
	off      int64
	kind     string
	bps      int64
	cluster  int64
	fatOff   int64
	fatSize  int64
	dataOff  int64 // Byte-Offset von Cluster 2
	rootOff  int64 // FAT12/16 fester Root-Bereich
	rootLen  int64
	rootClus uint32
	clusters uint32
	fat      []byte
	bitmap   []byte // exFAT-Belegungsbitmap
}

// OpenFAT öffnet FAT12/16/32 oder exFAT ab off.
func OpenFAT(r ReaderAt, off int64) (*FAT, error) {
	f, err := openFATHeader(r, off)
	if err != nil {
		return nil, err
	}
	f.fat = read(r, f.fatOff, int(f.fatSize))
	return f, nil
}

// openFATHeader liest nur den Bootsektor, nicht die FAT.
func openFATHeader(r ReaderAt, off int64) (*FAT, error) {
	b := read(r, off, 512)
	inf := ParseBoot(b)
	if inf == nil {
		return nil, fmt.Errorf("kein FAT/exFAT-Bootsektor bei Offset %d", off)
	}
	f := &FAT{r: r, off: off, kind: inf.Type}
	switch inf.Type {
	case "exFAT":
		f.bps = 1 << b[108]
		f.cluster = f.bps << b[109]
		f.fatOff = off + int64(le32(b, 80))*f.bps
		f.fatSize = int64(le32(b, 84)) * f.bps
		f.dataOff = off + int64(le32(b, 88))*f.bps
		f.clusters = le32(b, 92)
		f.rootClus = le32(b, 96)
	case "FAT12", "FAT16", "FAT32":
		f.bps = int64(le16(b, 11))
		f.cluster = f.bps * int64(b[13])
		res := int64(le16(b, 14))
		nf := int64(b[16])
		rootEnt := int64(le16(b, 17))
		fatsz := int64(le16(b, 22))
		if fatsz == 0 {
			fatsz = int64(le32(b, 36))
		}
		tot := int64(le16(b, 19))
		if tot == 0 {
			tot = int64(le32(b, 32))
		}
		f.fatOff = off + res*f.bps
		f.fatSize = fatsz * f.bps
		f.rootOff = f.fatOff + nf*f.fatSize
		f.rootLen = rootEnt * 32
		rootSecs := (f.rootLen + f.bps - 1) / f.bps
		f.dataOff = f.rootOff + rootSecs*f.bps
		f.clusters = uint32((tot - res - nf*fatsz - rootSecs) / int64(b[13]))
		if inf.Type == "FAT32" {
			f.rootClus = le32(b, 44)
			f.rootLen = 0
		}
	default:
		return nil, fmt.Errorf("%s wird hier nicht unterstützt", inf.Type)
	}
	if f.cluster <= 0 || f.cluster > 32<<20 || f.fatSize <= 0 || f.fatSize > 512<<20 || f.dataOff <= off || int32(f.clusters) <= 0 {
		return nil, fmt.Errorf("unplausible FAT-Parameter")
	}
	if f.bps != 512 && f.bps != 1024 && f.bps != 2048 && f.bps != 4096 {
		return nil, fmt.Errorf("unplausible Sektorgröße")
	}
	return f, nil
}

// Kind liefert den Dateisystemtyp.
func (f *FAT) Kind() string { return f.kind }

func (f *FAT) next(c uint32) uint32 {
	switch f.kind {
	case "FAT12":
		o := int(int64(c) * 3 / 2)
		if int64(c)*3/2 > int64(len(f.fat)) {
			return 0xFFFFFFFF
		}
		if o+1 >= len(f.fat) {
			return 0xFFFFFFFF
		}
		v := uint32(le16(f.fat, o))
		if c&1 != 0 {
			v >>= 4
		}
		v &= 0xFFF
		if v >= 0xFF8 {
			return 0xFFFFFFFF
		}
		return v
	case "FAT16":
		if int64(c)*2+2 > int64(len(f.fat)) {
			return 0xFFFFFFFF
		}
		o := int(c) * 2
		if o+2 > len(f.fat) {
			return 0xFFFFFFFF
		}
		v := uint32(le16(f.fat, o))
		if v >= 0xFFF8 {
			return 0xFFFFFFFF
		}
		return v
	default:
		if int64(c)*4+4 > int64(len(f.fat)) {
			return 0xFFFFFFFF
		}
		o := int(c) * 4
		if o+4 > len(f.fat) {
			return 0xFFFFFFFF
		}
		v := le32(f.fat, o)
		if f.kind == "FAT32" {
			v &= 0x0FFFFFFF
			if v >= 0x0FFFFFF8 {
				return 0xFFFFFFFF
			}
		} else if v >= 0xFFFFFFF7 {
			return 0xFFFFFFFF
		}
		return v
	}
}

func (f *FAT) free(c uint32) bool {
	if f.kind == "exFAT" {
		i := int(c - 2)
		if f.bitmap == nil || i < 0 || i/8 >= len(f.bitmap) {
			return true
		}
		return f.bitmap[i/8]&(1<<(uint(i)%8)) == 0
	}
	return f.next(c) == 0
}

func (f *FAT) clusterOff(c uint32) int64 { return f.dataOff + int64(c-2)*f.cluster }

func (f *FAT) chain(start uint32, max int) []uint32 {
	var out []uint32
	seen := map[uint32]bool{}
	for c := start; c >= 2 && c < f.clusters+2 && len(out) < max; c = f.next(c) {
		if seen[c] {
			break
		}
		seen[c] = true
		out = append(out, c)
		if f.kind == "exFAT" && f.fat == nil {
			break
		}
	}
	return out
}

func (f *FAT) readDir(start uint32, contiguous bool, size int64) []byte {
	if start == 0 && f.rootLen > 0 {
		return read(f.r, f.rootOff, int(f.rootLen))
	}
	var b []byte
	if contiguous {
		n := size
		if n <= 0 {
			n = f.cluster
		}
		if n > 64<<20 {
			n = 64 << 20
		}
		return read(f.r, f.clusterOff(start), int(n))
	}
	for _, c := range f.chain(start, 65536) {
		b = append(b, read(f.r, f.clusterOff(c), int(f.cluster))...)
	}
	return b
}

// FAT speichert die Ortszeit der Kamera/des Rechners ohne Zeitzone. Sie wird als Ortszeit des
// auswertenden Rechners gelesen – wie Windows, Linux (mount) und The Sleuth Kit (fls ohne -z) es tun.
// So zeigen Oberfläche, Zeitachse und wiederhergestellte Dateien die Uhrzeit, die auf dem Gerät stand.
func fatTime(d, t uint16) time.Time { return fatTimeIn(d, t, time.Local) }

func fatTimeIn(d, t uint16, loc *time.Location) time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Date(1980+int(d>>9), time.Month((d>>5)&0xf), int(d&0x1f), int(t>>11), int((t>>5)&0x3f), int(t&0x1f)*2, 0, loc)
}

func lfnPart(e []byte) []uint16 {
	var u []uint16
	for _, o := range []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30} {
		u = append(u, le16(e, o))
	}
	return u
}

// List liefert Dateien (deletedOnly: nur gelöschte).
func (f *FAT) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	if f.kind == "exFAT" {
		return f.listExFAT(deletedOnly)
	}
	var out []*FileEntry
	type job struct {
		clus    uint32
		path    string
		deleted bool
		depth   int
	}
	queue := []job{{f.rootClus, "", false, 0}}
	if f.kind != "FAT32" {
		queue[0].clus = 0
	}
	visited := map[uint32]bool{}
	for len(queue) > 0 {
		j := queue[0]
		queue = queue[1:]
		if j.depth > 32 || (j.clus != 0 && visited[j.clus]) {
			continue
		}
		visited[j.clus] = true
		dir := f.readDir(j.clus, j.deleted, 0)
		var lfn []uint16
		var lfnParts [][]uint16
		for i := 0; i+32 <= len(dir); i += 32 {
			e := dir[i : i+32]
			if e[0] == 0 {
				break
			}
			attr := e[11]
			if attr == 0x0F {
				lfnParts = append([][]uint16{lfnPart(e)}, lfnParts...)
				continue
			}
			for _, p := range lfnParts {
				lfn = append(lfn, p...)
			}
			lfnParts = nil
			name := ""
			if len(lfn) > 0 {
				for k, c := range lfn {
					if c == 0 || c == 0xFFFF {
						lfn = lfn[:k]
						break
					}
				}
				name = string(utf16Decode(lfn))
			}
			lfn = nil
			if attr&0x08 != 0 {
				continue // Datenträgername
			}
			del := e[0] == 0xE5
			base := append([]byte(nil), e[0:8]...)
			if del {
				base[0] = '_'
			}
			short := strings.TrimSpace(string(base))
			if e[12]&0x08 != 0 { // NT: Basisname klein
				short = strings.ToLower(short)
			}
			if ext := strings.TrimSpace(string(e[8:11])); ext != "" {
				if e[12]&0x10 != 0 { // NT: Endung klein
					ext = strings.ToLower(ext)
				}
				short += "." + ext
			}
			if name == "" {
				name = short
			}
			if name == "." || name == ".." || strings.HasPrefix(short, ".") && len(short) <= 2 {
				continue
			}
			clus := uint32(le16(e, 26))
			if f.kind == "FAT32" {
				clus |= uint32(le16(e, 20)) << 16
			}
			size := int64(le32(e, 28))
			isDir := attr&0x10 != 0
			p := j.path + "/" + name
			fe := &FileEntry{ID: uint64(clus), Name: name, Path: p, Size: size, Dir: isDir, Deleted: del || j.deleted,
				Modified: fatTime(le16(e, 24), le16(e, 22)), Created: fatTime(le16(e, 16), le16(e, 14)), Accessed: fatTime(le16(e, 18), 0), fs: f}
			if isDir {
				if clus >= 2 {
					queue = append(queue, job{clus, p, fe.Deleted, j.depth + 1})
				}
			}
			if fe.Deleted {
				fe.Runs = []Run{{LCN: int64(clus), Length: (size + f.cluster - 1) / f.cluster}}
				fe.Chance = f.chance(clus, size)
				fe.Note = "zusammenhängend angenommen (FAT-Kette gelöscht)"
			} else {
				fe.Chance = "vorhanden"
			}
			out = append(out, fe)
		}
	}
	return f.aroundOlder(out, deletedOnly), nil
}

func utf16Decode(u []uint16) []rune {
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return []rune(UTF16(b))
}

func (f *FAT) chance(clus uint32, size int64) string {
	if size == 0 {
		return "gut (leer)"
	}
	if clus < 2 {
		return "unbekannt"
	}
	if size < 0 || size > int64(f.clusters)*f.cluster {
		return "unbekannt (Größe unplausibel)"
	}
	n := uint32((size + f.cluster - 1) / f.cluster)
	used := 0
	for c := clus; c < clus+n && c < f.clusters+2; c++ {
		if !f.free(c) {
			used++
		}
	}
	switch {
	case used == 0:
		return "gut"
	case used == int(n):
		return "überschrieben"
	}
	return "teilweise überschrieben"
}

// Recover schreibt die Datei.
func (f *FAT) Recover(fe *FileEntry, w io.Writer) error {
	if fe.Dir {
		return fmt.Errorf("Ordner")
	}
	if fe.Size < 0 || fe.Size > int64(f.clusters)*f.cluster {
		return fmt.Errorf("unplausible Dateigröße %d (beschädigter Eintrag)", fe.Size)
	}
	c := newContent(w, fe.Size)
	c.valid -= fe.tail
	if fe.Deleted && len(fe.Runs) > 1 {
		for _, r := range fe.Runs {
			if err := c.copy(f.r, f.clusterOff(uint32(r.LCN)), r.Length*f.cluster); err != nil || c.full() {
				break
			}
		}
		return c.finish(false)
	}
	if fe.Deleted || len(fe.Runs) > 0 && fe.Runs[0].Length > 0 && f.kind == "exFAT" {
		start := uint32(fe.ID)
		if len(fe.Runs) > 0 {
			start = uint32(fe.Runs[0].LCN)
		}
		if err := c.copy(f.r, f.clusterOff(start), fe.Size); err != nil {
			return err
		}
		return c.finish(false)
	}
	// aufeinanderfolgende Cluster in einem Zug lesen
	ch := f.chain(uint32(fe.ID), int(fe.Size/f.cluster)+2)
	for i := 0; i < len(ch) && !c.full(); {
		n := 1
		for i+n < len(ch) && ch[i+n] == ch[i]+uint32(n) {
			n++
		}
		if err := c.copy(f.r, f.clusterOff(ch[i]), int64(n)*f.cluster); err != nil {
			return err
		}
		i += n
	}
	return c.finish(false)
}

func (f *FAT) listExFAT(deletedOnly bool) ([]*FileEntry, error) {
	var out []*FileEntry
	type job struct {
		clus   uint32
		contig bool
		size   int64
		path   string
		del    bool
		depth  int
	}
	queue := []job{{f.rootClus, false, 0, "", false, 0}}
	visited := map[uint32]bool{}
	for len(queue) > 0 {
		j := queue[0]
		queue = queue[1:]
		if j.depth > 32 || visited[j.clus] {
			continue
		}
		visited[j.clus] = true
		dir := f.readDir(j.clus, j.contig, j.size)
		for i := 0; i+32 <= len(dir); i += 32 {
			e := dir[i : i+32]
			t := e[0]
			if t == 0 {
				break
			}
			if t == 0x81 && f.bitmap == nil { // Belegungsbitmap
				bc := le32(e, 20)
				bl := int64(le64(e, 24))
				if bl > 0 && bl < 512<<20 {
					f.bitmap = read(f.r, f.clusterOff(bc), int(bl))
				}
				continue
			}
			if t != 0x85 && t != 0x05 {
				continue
			}
			sec := int(e[1])
			if i+32*(sec+1) > len(dir) || sec < 2 {
				continue
			}
			attr := le16(e, 4)
			mt := fatTime(le16(e, 14), le16(e, 12))
			ct, at := fatTime(le16(e, 10), le16(e, 8)), fatTime(le16(e, 18), le16(e, 16))
			st := dir[i+32 : i+64]
			if st[0]&0x7F != 0x40 {
				continue
			}
			flags := st[1]
			nameLen := int(st[3])
			first := le32(st, 20)
			size := int64(le64(st, 24))
			var u []uint16
			for k := 2; k <= sec; k++ {
				ne := dir[i+32*k : i+32*k+32]
				if ne[0]&0x7F != 0x41 {
					break
				}
				for o := 2; o < 32; o += 2 {
					u = append(u, le16(ne, o))
				}
			}
			if len(u) > nameLen {
				u = u[:nameLen]
			}
			name := string(utf16Decode(u))
			del := t == 0x05 || j.del
			isDir := attr&0x10 != 0
			contig := flags&0x02 != 0
			p := j.path + "/" + name
			fe := &FileEntry{ID: uint64(first), Name: name, Path: p, Size: size, Dir: isDir, Deleted: del, Modified: mt, Created: ct, Accessed: at, fs: f}
			// ValidDataLength: Was dahinter liegt, wurde nie geschrieben. Bei gelöschten Einträgen zählt nur ein sinnvoller Wert.
			if v := int64(le64(st, 8)); v >= 0 && v < size && (v > 0 || !del) {
				fe.tail = size - v
			}
			if contig || del {
				fe.Runs = []Run{{LCN: int64(first), Length: (size + f.cluster - 1) / f.cluster}}
			}
			if del {
				fe.Chance = f.chance(first, size)
				if !contig && !f.keptChain(fe) {
					fe.Note = "fragmentiert gewesen – zusammenhängend angenommen"
				}
			} else {
				fe.Chance = "vorhanden"
			}
			if isDir && first >= 2 {
				queue = append(queue, job{first, contig || del, size, p, del, j.depth + 1})
			}
			i += 32 * sec
			out = append(out, fe)
		}
	}
	return f.aroundOlder(out, deletedOnly), nil
}

// Lister ist ein Dateisystem mit Auflistung gelöschter/vorhandener Dateien.
type Lister interface {
	List(bool, func(int64, int64)) ([]*FileEntry, error)
	Kind() string
}

// OpenAny öffnet NTFS, FAT12/16/32, exFAT, ext2/3/4, XFS, btrfs, ZFS, HFS+ oder APFS automatisch.
func OpenAny(r ReaderAt, off int64) (Lister, error) {
	inf := Detect(r, off)
	if inf == nil {
		return nil, fmt.Errorf("Hier ist kein Dateisystem, das fpt kennt (Offset %d)", off)
	}
	switch inf.Type {
	case "NTFS":
		return OpenNTFS(r, off)
	case "FAT12", "FAT16", "FAT32", "exFAT":
		return OpenFAT(r, off)
	case "ext2", "ext3", "ext4":
		return OpenExt(r, off)
	}
	if o, ok := extraOpeners[inf.Type]; ok {
		return o(r, off)
	}
	switch {
	case inf.Type == "GPT-Laufwerk":
		return nil, fmt.Errorf("hier beginnt eine Partitionstabelle, kein Dateisystem – Partition wählen (--part N) oder „Verlorene Partitionen suchen“")
	case inf.Type == "LVM2-PV":
		return nil, fmt.Errorf("LVM-Mitglied – als Quelle lvm:GERÄT verwenden (fpt lvm show zeigt die Volumes)")
	case inf.Type == "Linux-RAID":
		return nil, fmt.Errorf("RAID-Mitglied – als Quelle raid:md:MITGLIED1,MITGLIED2,… verwenden")
	case inf.Encrypted:
		return nil, fmt.Errorf("%s-verschlüsselt – Kennwort angeben bzw. als Quelle crypt:GERÄT verwenden", inf.Type)
	}
	return nil, fmt.Errorf("Wiederherstellung für %s nicht unterstützt", inf.Type)
}

// extraOpeners wird von weiteren Dateisystem-Modulen ergänzt.
var extraOpeners = map[string]func(ReaderAt, int64) (Lister, error){}
