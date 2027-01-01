package fsx

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"
)

// FATWriter schreibt Dateien und Ordner in ein (frisch formatiertes) FAT32,
// ohne dass das Betriebssystem es einhängen muss. Dateien werden zusammen-
// hängend abgelegt; Verzeichnisse werden beim Schließen geschrieben.
type FATWriter struct {
	w interface {
		ReaderAt
		WriterAt
	}
	off      int64
	bps      int64
	cluster  int64
	fatOff   int64
	fatSize  int64
	nfats    int64
	dataOff  int64
	clusters uint32
	fat      []uint32
	next     uint32
	dirs     map[string]*fatDir
	root     uint32
	label    [11]byte
}

type fatEntry struct {
	name string
	dir  bool
	clus uint32
	size uint32
}

type fatDir struct {
	path    string
	clus    uint32 // erster Cluster (Root: fest)
	parent  uint32
	entries []fatEntry
}

// NewFATWriter öffnet ein FAT32 ab off zum Beschreiben.
func NewFATWriter(dev interface {
	ReaderAt
	WriterAt
}, off int64) (*FATWriter, error) {
	b := read(dev, off, 512)
	inf := ParseBoot(b)
	if inf == nil || inf.Type != "FAT32" {
		return nil, fmt.Errorf("kein FAT32 bei Offset %d", off)
	}
	f := &FATWriter{w: dev, off: off, bps: int64(le16(b, 11)), dirs: map[string]*fatDir{}}
	f.cluster = f.bps * int64(b[13])
	res := int64(le16(b, 14))
	f.nfats = int64(b[16])
	f.fatSize = int64(le32(b, 36)) * f.bps
	f.fatOff = off + res*f.bps
	f.dataOff = f.fatOff + f.nfats*f.fatSize
	tot := int64(le32(b, 32))
	f.clusters = uint32((tot*f.bps - (f.dataOff - off)) / f.cluster)
	f.root = le32(b, 44)
	copy(f.label[:], b[0x47:0x52])
	raw := read(dev, f.fatOff, int(f.fatSize))
	f.fat = make([]uint32, f.clusters+2)
	for i := range f.fat {
		if 4*i+4 <= len(raw) {
			f.fat[i] = le32(raw, 4*i) & 0x0FFFFFFF
		}
	}
	f.next = 3
	for f.next < f.clusters+2 && f.fat[f.next] != 0 {
		f.next++
	}
	f.dirs["/"] = &fatDir{path: "/", clus: f.root}
	return f, nil
}

func (f *FATWriter) alloc(n uint32) (uint32, error) {
	if n == 0 {
		return 0, nil
	}
	start := f.next
	if uint64(start)+uint64(n) > uint64(f.clusters)+2 {
		return 0, fmt.Errorf("Auf dem Ziel ist zu wenig Platz")
	}
	for i := uint32(0); i < n; i++ {
		c := start + i
		if i == n-1 {
			f.fat[c] = 0x0FFFFFFF
		} else {
			f.fat[c] = c + 1
		}
	}
	f.next = start + n
	return start, nil
}

func (f *FATWriter) clusterOff(c uint32) int64 { return f.dataOff + int64(c-2)*f.cluster }

// Mkdir legt einen Ordner (mit Elternordnern) an.
func (f *FATWriter) Mkdir(path string) error {
	path = "/" + strings.Trim(strings.ReplaceAll(path, "\\", "/"), "/")
	if path == "/" || f.dirs[strings.ToLower(path)] != nil { // FAT: Groß-/Kleinschreibung egal
		return nil
	}
	parent := path[:strings.LastIndex(path, "/")]
	if parent == "" {
		parent = "/"
	}
	if err := f.Mkdir(parent); err != nil {
		return err
	}
	pd := f.dirs[strings.ToLower(parent)]
	d := &fatDir{path: path, parent: pd.clus}
	// Platzhalter-Cluster sofort reservieren (Größe wird beim Schließen angepasst)
	c, err := f.alloc(1)
	if err != nil {
		return err
	}
	d.clus = c
	f.dirs[strings.ToLower(path)] = d
	pd.entries = append(pd.entries, fatEntry{name: path[strings.LastIndex(path, "/")+1:], dir: true, clus: c})
	return nil
}

// WriteFile schreibt eine Datei aus r (size Bytes).
func (f *FATWriter) WriteFile(path string, r io.Reader, size int64) error {
	if size > 0xFFFFFFFF {
		return fmt.Errorf("%s: FAT32 erlaubt höchstens 4 GiB je Datei", path)
	}
	path = "/" + strings.Trim(strings.ReplaceAll(path, "\\", "/"), "/")
	dir := path[:strings.LastIndex(path, "/")]
	if dir == "" {
		dir = "/"
	}
	if err := f.Mkdir(dir); err != nil {
		return err
	}
	n := uint32((size + f.cluster - 1) / f.cluster)
	c, err := f.alloc(n)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	pos := int64(0)
	for pos < size {
		k := int64(len(buf))
		if size-pos < k {
			k = size - pos
		}
		if _, err := io.ReadFull(r, buf[:k]); err != nil {
			return fmt.Errorf("%s lesen: %v", path, err)
		}
		// Immer ganze Cluster: Windows und macOS nehmen auf Laufwerken nur ganze Sektoren an. Der Rest wird zu Nullen.
		full := (k + f.cluster - 1) / f.cluster * f.cluster
		for i := k; i < full; i++ {
			buf[i] = 0
		}
		if _, err := f.w.WriteAt(buf[:full], f.clusterOff(c)+pos); err != nil {
			return err
		}
		pos += k
	}
	d := f.dirs[strings.ToLower(dir)]
	name := path[strings.LastIndex(path, "/")+1:]
	for i, e := range d.entries {
		if !e.dir && strings.EqualFold(e.name, name) { // gleicher Name: neuere Datei ersetzt die ältere
			f.free(e.clus)
			d.entries[i] = fatEntry{name: name, clus: c, size: uint32(size)}
			return nil
		}
	}
	d.entries = append(d.entries, fatEntry{name: name, clus: c, size: uint32(size)})
	return nil
}

// free gibt eine Clusterkette wieder frei.
func (f *FATWriter) free(c uint32) {
	for i := 0; c >= 2 && c < uint32(len(f.fat)) && i < len(f.fat); i++ {
		n := f.fat[c]
		f.fat[c] = 0
		if n >= 0x0FFFFFF8 || n < 2 {
			break
		}
		c = n
	}
}

func shortName(name string, used map[string]bool) [11]byte {
	var sn [11]byte
	base, ext := name, ""
	if i := strings.LastIndex(name, "."); i > 0 {
		base, ext = name[:i], name[i+1:]
	}
	clean := func(s string, n int) string {
		var b strings.Builder
		for _, r := range strings.ToUpper(s) {
			if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("!#$%&'()-@^_`{}~", r) {
				b.WriteRune(r)
			}
			if b.Len() >= n {
				break
			}
		}
		return b.String()
	}
	b, e := clean(base, 8), clean(ext, 3)
	if b == "" {
		b = "DATEI"
	}
	cand := fmt.Sprintf("%-8s%-3s", b, e)
	if b != strings.ToUpper(base) || e != strings.ToUpper(ext) || used[cand] {
		for i := 1; ; i++ {
			suf := fmt.Sprintf("~%d", i)
			bb := b
			if len(bb)+len(suf) > 8 {
				bb = bb[:8-len(suf)]
			}
			cand = fmt.Sprintf("%-8s%-3s", bb+suf, e)
			if !used[cand] {
				break
			}
		}
	}
	used[cand] = true
	copy(sn[:], cand)
	return sn
}

func lfnChecksum(sn [11]byte) byte {
	var s byte
	for _, c := range sn {
		s = (s>>1 | s<<7) + c
	}
	return s
}

func fatDateTime(t time.Time) (uint16, uint16) {
	if t.Year() < 1980 {
		t = time.Date(1980, 1, 1, 0, 0, 0, 0, time.Local)
	}
	return uint16((t.Year()-1980)<<9 | int(t.Month())<<5 | t.Day()), uint16(t.Hour()<<11 | t.Minute()<<5 | t.Second()/2)
}

func (f *FATWriter) dirBytes(d *fatDir) []byte {
	var out []byte
	dd, tt := fatDateTime(time.Now())
	put := func(name [11]byte, attr byte, clus uint32, size uint32) {
		e := make([]byte, 32)
		copy(e, name[:])
		e[11] = attr
		binary.LittleEndian.PutUint16(e[14:], tt)
		binary.LittleEndian.PutUint16(e[16:], dd)
		binary.LittleEndian.PutUint16(e[18:], dd)
		binary.LittleEndian.PutUint16(e[20:], uint16(clus>>16))
		binary.LittleEndian.PutUint16(e[22:], tt)
		binary.LittleEndian.PutUint16(e[24:], dd)
		binary.LittleEndian.PutUint16(e[26:], uint16(clus))
		binary.LittleEndian.PutUint32(e[28:], size)
		out = append(out, e...)
	}
	if d.path == "/" && string(f.label[:]) != "NO NAME    " && f.label[0] != 0 {
		put(f.label, 0x08, 0, 0)
	}
	if d.path != "/" {
		var dot, dotdot [11]byte
		copy(dot[:], ".          ")
		copy(dotdot[:], "..         ")
		put(dot, 0x10, d.clus, 0)
		par := d.parent
		if par == f.root {
			par = 0
		}
		put(dotdot, 0x10, par, 0)
	}
	used := map[string]bool{}
	for _, e := range d.entries {
		sn := shortName(e.name, used)
		// lange Dateinamen (VFAT) für alle Namen
		u := utf16.Encode([]rune(e.name))
		u = append(u, 0)
		for len(u)%13 != 0 {
			u = append(u, 0xFFFF)
		}
		n := len(u) / 13
		sum := lfnChecksum(sn)
		for i := n; i >= 1; i-- {
			l := make([]byte, 32)
			l[0] = byte(i)
			if i == n {
				l[0] |= 0x40
			}
			l[11], l[13] = 0x0F, sum
			part := u[(i-1)*13 : i*13]
			for k, o := range []int{1, 3, 5, 7, 9, 14, 16, 18, 20, 22, 24, 28, 30} {
				binary.LittleEndian.PutUint16(l[o:], part[k])
			}
			out = append(out, l...)
		}
		attr := byte(0x20)
		if e.dir {
			attr = 0x10
		}
		put(sn, attr, e.clus, e.size)
	}
	return out
}

// Close schreibt Verzeichnisse, beide FATs und FSInfo.
func (f *FATWriter) Close() error {
	for _, d := range f.dirs {
		b := f.dirBytes(d)
		need := uint32((int64(len(b)) + f.cluster - 1) / f.cluster)
		if need == 0 {
			need = 1
		}
		// Kette verlängern, falls ein Cluster nicht reicht
		chain := []uint32{d.clus}
		for c := d.clus; f.fat[c] != 0 && f.fat[c] < 0x0FFFFFF8; c = f.fat[c] {
			chain = append(chain, f.fat[c])
		}
		for uint32(len(chain)) < need {
			c, err := f.alloc(1)
			if err != nil {
				return err
			}
			f.fat[chain[len(chain)-1]] = c
			chain = append(chain, c)
		}
		buf := make([]byte, int64(len(chain))*f.cluster)
		copy(buf, b)
		for i, c := range chain {
			if _, err := f.w.WriteAt(buf[int64(i)*f.cluster:int64(i+1)*f.cluster], f.clusterOff(c)); err != nil {
				return err
			}
		}
	}
	return f.writeFAT()
}

// writeFAT schreibt beide FATs und den FSInfo-Sektor samt Sicherung.
func (f *FATWriter) writeFAT() error {
	raw := make([]byte, f.fatSize)
	for i, v := range f.fat {
		if 4*i+4 <= len(raw) {
			binary.LittleEndian.PutUint32(raw[4*i:], v)
		}
	}
	binary.LittleEndian.PutUint32(raw[0:], 0x0FFFFFF8)
	binary.LittleEndian.PutUint32(raw[4:], 0x0FFFFFFF)
	for i := int64(0); i < f.nfats; i++ {
		if _, err := f.w.WriteAt(raw, f.fatOff+i*f.fatSize); err != nil {
			return err
		}
	}
	free := uint32(0)
	for c := uint32(2); c < f.clusters+2; c++ {
		if f.fat[c] == 0 {
			free++
		}
	}
	fi := make([]byte, f.bps)
	binary.LittleEndian.PutUint32(fi[0:], 0x41615252)
	binary.LittleEndian.PutUint32(fi[484:], 0x61417272)
	binary.LittleEndian.PutUint32(fi[488:], free)
	binary.LittleEndian.PutUint32(fi[492:], f.next)
	binary.LittleEndian.PutUint32(fi[508:], 0xAA550000)
	if _, err := f.w.WriteAt(fi, f.off+f.bps); err != nil {
		return err
	}
	_, err := f.w.WriteAt(fi, f.off+7*f.bps)
	return err
}
