package resize

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
)

// FAT16, FAT32 und exFAT verkleinert und vergrößert fpt selbst – auf jedem Betriebssystem, ohne fremde
// Werkzeuge. Das Verfahren ist für alle drei gleich:
//
//  1. Den ganzen Verzeichnisbaum lesen und für jede Datei, jedes Verzeichnis (bei exFAT auch Belegungs-
//     bitmap und Großbuchstabentabelle) die Cluster-Kette ermitteln. Querverweise, Ketten außerhalb des
//     Volumes oder Schleifen brechen ab, bevor etwas geschrieben wird.
//  2. Die neue Lage berechnen: Muss die FAT größer werden (beim Vergrößern), rückt der Datenbereich um
//     k ganze Cluster nach hinten; ein Cluster behält dann seinen Platz auf dem Laufwerk und bekommt die
//     Nummer c−k. Cluster, die danach im FAT-Bereich (Nummer < 2) oder hinter dem neuen Ende lägen,
//     werden in freie Cluster umgesetzt.
//  3. Schreiben, in dieser Reihenfolge: umgesetzte Cluster kopieren (nur in freie Ziele, die Quelle bleibt
//     unberührt), Verzeichniseinträge anpassen, (exFAT) Bitmap neu schreiben, FAT neu schreiben, zuletzt
//     den Bootsektor. Bis zum Bootsektor gilt für jedes andere Programm noch die alte Größe.

// maxFATClusters begrenzt den Speicherbedarf (FAT und Belegung liegen im Speicher).
const maxFATClusters = 64 << 20

var errFATBroken = errors.New("das Dateisystem ist fehlerhaft – erst mit chkdsk bzw. fsck.fat/fsck.exfat reparieren")

// NativeFS: Dateisysteme, die fpt selbst in der Größe ändert.
func NativeFS(fs string) bool {
	switch normFS(fs) {
	case "fat32", "fat16", "exfat", "vfat":
		return true
	}
	return false
}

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
		v.kind = "exFAT"
		if b[108] < 9 || b[108] > 12 || int(b[108])+int(b[109]) > 25 {
			return nil, fmt.Errorf("exFAT: unplausible Sektor-/Clustergröße")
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
			return nil, fmt.Errorf("exFAT: %d FATs werden nicht unterstützt", v.nfats)
		}
		if v.boot, err = v.io.read(base, int(12*v.bps)); err != nil {
			return nil, err
		}
	} else {
		if b[510] != 0x55 || b[511] != 0xAA || !looksFAT(b) {
			return nil, fmt.Errorf("kein FAT-Bootsektor")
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
			return nil, fmt.Errorf("FAT: unplausible Größen")
		}
		v.count = uint32((v.totSec - v.heap) / v.spc)
		switch {
		case v.count < 4085:
			return nil, fmt.Errorf("FAT12 wird beim Umbau nicht unterstützt (nur verschieben)")
		case v.count < 65525:
			v.kind = "FAT16"
		default:
			v.kind = "FAT32"
			v.rootClus = le32b(b, 44)
		}
		v.boot = b
	}
	v.csz = v.bps * v.spc
	if v.count == 0 || v.count > maxFATClusters {
		return nil, fmt.Errorf("%s mit %d Clustern: zu groß für den Umbau (höchstens %d)", v.kind, v.count, maxFATClusters)
	}
	if v.fatLen*v.bps/v.entSize() < int64(v.count)+2 {
		return nil, fmt.Errorf("%s: FAT zu klein für die Clusterzahl", v.kind)
	}
	raw, err := v.io.read(base+v.fatStart*v.bps, int((int64(v.count)+2)*v.entSize()))
	if err != nil {
		return nil, err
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
	return v, nil
}

// Objekte und Fundstellen im Verzeichnisbaum.
type fobj struct {
	chain  []uint32
	contig bool // exFAT: NoFatChain (Kette steht nicht in der FAT)
	stream bool // exFAT: hat einen Stream-Eintrag mit NoFatChain-Schalter
	isDir  bool
	size   int64 // Datenlänge (exFAT), Verzeichnisse: 0 = ganze Kette
	nchain []uint32
}

const (
	siteFATEntry  = iota // FAT-Verzeichniseintrag: Cluster in 0x14/0x1A
	siteExStream         // exFAT-Sekundäreintrag mit FirstCluster (0x14), Flags (0x01)
	siteExPrimary        // exFAT-Bitmap/Großbuchstaben: FirstCluster (0x14), Länge (0x18)
)

type fsite struct {
	kind     int
	dir      int   // Objektnummer des Verzeichnisses, -1 = FAT16-Wurzelbereich
	off      int64 // Byte im Verzeichnis
	obj      int   // Objekt, auf das der Eintrag zeigt (-1 = keins, z. B. „..“ auf die Wurzel)
	setStart int64 // exFAT: erster Eintrag der Gruppe (für die Prüfsumme)
	setCount int
}

type ftree struct {
	objs   []*fobj
	sites  []fsite
	owner  []int32 // Cluster → Objekt (−1 frei)
	root   int     // Objekt der Wurzel (−1 bei FAT16)
	bitmap int     // exFAT
	lost   int     // belegt laut FAT/Bitmap, aber von keiner Datei erreicht
}

// walk liest den ganzen Baum.
func (v *fatVol) walk() (*ftree, error) {
	t := &ftree{owner: make([]int32, v.count+2), root: -1, bitmap: -1}
	for i := range t.owner {
		t.owner[i] = -1
	}
	byFirst := map[uint32]int{}
	addChain := func(first uint32, length int64, contig, isDir bool) (int, error) {
		if first == 0 {
			return -1, nil
		}
		if _, ok := byFirst[first]; ok {
			return -1, fmt.Errorf("%w (zwei Einträge zeigen auf Cluster %d)", errFATBroken, first)
		}
		if first < 2 || first > v.count+1 {
			return -1, fmt.Errorf("%w (Cluster %d außerhalb)", errFATBroken, first)
		}
		o := &fobj{contig: contig, isDir: isDir, size: length}
		idx := len(t.objs)
		n := int64(-1)
		if length > 0 {
			n = (length + v.csz - 1) / v.csz
		}
		c := first
		for {
			if c < 2 || c > v.count+1 {
				return -1, fmt.Errorf("%w (Kette verlässt das Volume bei %d)", errFATBroken, c)
			}
			if t.owner[c] >= 0 {
				return -1, fmt.Errorf("%w (Cluster %d gehört zwei Dateien)", errFATBroken, c)
			}
			t.owner[c] = int32(idx)
			o.chain = append(o.chain, c)
			if n > 0 && int64(len(o.chain)) == n {
				break
			}
			if contig {
				c++
				continue
			}
			nx := v.fat[c]
			if nx >= v.bad() || (v.exfat() && nx == 0 && n > 0) {
				if nx == v.bad() {
					return -1, fmt.Errorf("%w (Kette enthält einen defekten Cluster)", errFATBroken)
				}
				if nx == 0 && v.exfat() {
					// exFAT ohne gepflegte FAT-Kette: zusammenhängend nach Länge
					o.contig = true
					c++
					continue
				}
				break
			}
			if nx == 0 {
				return -1, fmt.Errorf("%w (Kette endet in einem freien Cluster)", errFATBroken)
			}
			c = nx
		}
		byFirst[first] = idx
		t.objs = append(t.objs, o)
		return idx, nil
	}
	type pending struct {
		obj   int
		isEx  bool
		depth int
	}
	var queue []pending
	if v.exfat() || v.kind == "FAT32" {
		r, err := addChain(v.rootClus, 0, false, true)
		if err != nil {
			return nil, err
		}
		if r < 0 {
			return nil, fmt.Errorf("%w (kein Wurzelverzeichnis)", errFATBroken)
		}
		t.root = r
		queue = append(queue, pending{obj: r})
	}
	readDir := func(dir int) ([]byte, error) {
		if dir < 0 {
			return v.io.read(v.base+(v.fatStart+v.nfats*v.fatLen)*v.bps, int(v.rootSecs*v.bps))
		}
		o := t.objs[dir]
		out := make([]byte, 0, int64(len(o.chain))*v.csz)
		for i := 0; i < len(o.chain); {
			// zusammenhängende Cluster in einem Stück lesen
			j := i + 1
			for j < len(o.chain) && o.chain[j] == o.chain[j-1]+1 && j-i < 256 {
				j++
			}
			b, err := v.io.read(v.clusOff(o.chain[i]), int(int64(j-i)*v.csz))
			if err != nil {
				return nil, err
			}
			out = append(out, b...)
			i = j
		}
		if o.size > 0 && o.size < int64(len(out)) {
			out = out[:o.size]
		}
		return out, nil
	}
	if v.kind == "FAT16" {
		queue = append(queue, pending{obj: -1})
	}
	seen := map[int]bool{}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if p.obj >= 0 {
			if seen[p.obj] {
				continue
			}
			seen[p.obj] = true
		}
		if p.depth > 256 {
			return nil, fmt.Errorf("%w (Verzeichnisse zu tief verschachtelt)", errFATBroken)
		}
		b, err := readDir(p.obj)
		if err != nil {
			return nil, err
		}
		if v.exfat() {
			for i := 0; i+32 <= len(b); {
				e := b[i : i+32]
				typ := e[0]
				if typ == 0 {
					break
				}
				if typ&0x80 == 0 {
					i += 32
					continue
				}
				switch typ {
				case 0x81, 0x82:
					first := le32b(e, 20)
					ln := int64(binary.LittleEndian.Uint64(e[24:]))
					o, err := addChain(first, ln, false, false)
					if err != nil {
						return nil, err
					}
					if typ == 0x81 && t.bitmap < 0 {
						t.bitmap = o
					}
					t.sites = append(t.sites, fsite{kind: siteExPrimary, dir: p.obj, off: int64(i), obj: o})
					i += 32
				case 0x85:
					sc := int(e[1])
					if sc < 1 || i+32*(sc+1) > len(b) {
						return nil, fmt.Errorf("%w (unvollständige Eintragsgruppe)", errFATBroken)
					}
					isDir := le16b(e, 4)&0x10 != 0
					for j := 1; j <= sc; j++ {
						s := b[i+32*j : i+32*(j+1)]
						if s[0] != 0xC0 && s[0] != 0xE1 {
							continue
						}
						if s[1]&1 == 0 { // AllocationPossible
							continue
						}
						first := le32b(s, 20)
						ln := int64(binary.LittleEndian.Uint64(s[24:]))
						if first == 0 || ln == 0 {
							continue
						}
						d := isDir && s[0] == 0xC0
						o, err := addChain(first, ln, s[1]&2 != 0, d)
						if err != nil {
							return nil, err
						}
						t.objs[o].stream = true
						t.sites = append(t.sites, fsite{kind: siteExStream, dir: p.obj, off: int64(i + 32*j), obj: o, setStart: int64(i), setCount: sc + 1})
						if d {
							queue = append(queue, pending{obj: o, isEx: true, depth: p.depth + 1})
						}
					}
					i += 32 * (sc + 1)
				default:
					i += 32
				}
			}
			continue
		}
		for i := 0; i+32 <= len(b); i += 32 {
			e := b[i : i+32]
			if e[0] == 0 {
				break
			}
			if e[0] == 0xE5 || e[11] == 0x0F || e[11]&0x08 != 0 {
				continue
			}
			first := le16b(e, 26)
			if v.kind == "FAT32" {
				first |= le16b(e, 20) << 16
			}
			if first == 0 {
				continue
			}
			isDir := e[11]&0x10 != 0
			name := string(e[0:11])
			var o int
			if name == ".          " || name == "..         " {
				o2, ok := byFirst[first]
				if !ok {
					return nil, fmt.Errorf("%w (Verweis „%s“ zeigt ins Leere)", errFATBroken, strings.TrimSpace(name))
				}
				o = o2
			} else {
				size := int64(le32b(e, 28))
				if isDir {
					size = 0
				}
				var err error
				if o, err = addChain(first, size, false, isDir); err != nil {
					return nil, err
				}
				if isDir {
					queue = append(queue, pending{obj: o, depth: p.depth + 1})
				}
			}
			t.sites = append(t.sites, fsite{kind: siteFATEntry, dir: p.obj, off: int64(i), obj: o})
		}
	}
	// belegt, aber unerreichbar
	if v.exfat() {
		if t.bitmap < 0 {
			return nil, fmt.Errorf("%w (keine Belegungsbitmap)", errFATBroken)
		}
		bm, err := t.readBitmap(v)
		if err != nil {
			return nil, err
		}
		for c := uint32(2); c <= v.count+1; c++ {
			set := bm[(c-2)/8]&(1<<((c-2)%8)) != 0
			if set && t.owner[c] < 0 && v.fat[c] != v.bad() { // als defekt gesperrte Cluster gehören niemandem
				t.lost++
			}
		}
	} else {
		for c := uint32(2); c <= v.count+1; c++ {
			if v.fat[c] != 0 && v.fat[c] != v.bad() && t.owner[c] < 0 {
				t.lost++
			}
		}
	}
	return t, nil
}

func (t *ftree) readBitmap(v *fatVol) ([]byte, error) {
	o := t.objs[t.bitmap]
	out := make([]byte, 0, int64(len(o.chain))*v.csz)
	for _, c := range o.chain {
		b, err := v.io.read(v.clusOff(c), int(v.csz))
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	need := (int64(v.count) + 7) / 8
	if int64(len(out)) < need {
		return nil, fmt.Errorf("%w (Belegungsbitmap zu kurz)", errFATBroken)
	}
	return out[:need], nil
}

func (t *ftree) used() int64 {
	var n int64
	for _, o := range t.objs {
		n += int64(len(o.chain))
	}
	return n
}

// fatLayout ist die neue Lage.
type fatLayout struct {
	totSec int64
	fatLen int64
	heap   int64
	count  uint32
	k      int64 // Cluster, um die der Datenbereich nach hinten rückt
}

// layoutFor berechnet die Lage für newBytes (FAT wächst bei Bedarf; der Datenbereich rückt dann um ganze
// Cluster nach hinten). FAT16 kann den Wurzelbereich nicht verschieben und wächst daher nur, so weit die FAT reicht.
func (v *fatVol) layoutFor(newBytes int64) (fatLayout, error) {
	L := fatLayout{totSec: newBytes / v.bps, fatLen: v.fatLen, heap: v.heap}
	if v.exfat() {
		// VolumeLength muss ein Vielfaches der Clustergröße nicht sein, die Clusterzahl ergibt sich
		L.totSec = newBytes / v.bps
	}
	maxCount := uint32(0xFFFFFFF5)
	switch v.kind {
	case "FAT32":
		maxCount = 0x0FFFFFF5
	case "FAT16":
		maxCount = 65524
	}
	for i := 0; i < 64; i++ {
		if L.totSec <= L.heap {
			return L, fmt.Errorf("zu klein")
		}
		cnt := (L.totSec - L.heap) / v.spc
		if cnt > int64(maxCount) {
			cnt = int64(maxCount)
		}
		L.count = uint32(cnt)
		capa := L.fatLen*v.bps/v.entSize() - 2
		if int64(L.count) <= capa {
			break
		}
		if v.kind == "FAT16" {
			// FAT16: so weit die FAT reicht
			L.count = uint32(capa)
			break
		}
		needLen := ((int64(L.count)+2)*v.entSize() + v.bps - 1) / v.bps
		if v.exfat() {
			gap := v.heap - (v.fatStart + v.nfats*v.fatLen)
			if v.nfats*(needLen-v.fatLen) <= gap+(L.heap-v.heap) {
				L.fatLen = needLen
				continue
			}
			extra := v.nfats*(needLen-v.fatLen) - gap - (L.heap - v.heap)
			k := (extra + v.spc - 1) / v.spc
			L.heap += k * v.spc
			L.fatLen = needLen
			continue
		}
		// FAT32: zusätzliche FAT-Sektoren so wählen, dass der Datenbereich um ganze Cluster rückt
		add := needLen - v.fatLen
		for (v.nfats*add)%v.spc != 0 {
			add++
		}
		L.fatLen = v.fatLen + add
		L.heap = v.heap + v.nfats*add
	}
	if (L.totSec-L.heap)/v.spc > int64(L.count) {
		// FAT16/Höchstzahl: Volume endet nach dem letzten Cluster (sonst stimmt die Clusterzahl nicht mehr)
		L.totSec = L.heap + int64(L.count)*v.spc
	}
	L.k = (L.heap - v.heap) / v.spc
	if (L.heap-v.heap)%v.spc != 0 {
		return L, fmt.Errorf("interne Lage nicht clusterbündig")
	}
	switch v.kind {
	case "FAT32":
		if L.count < 65525 {
			return L, fmt.Errorf("FAT32 braucht mindestens 65525 Cluster (%s)", ui.SI((v.heap*v.bps)+65525*v.csz))
		}
	case "FAT16":
		if L.count < 4085 {
			return L, fmt.Errorf("FAT16 braucht mindestens 4085 Cluster")
		}
	}
	if L.count > maxFATClusters {
		return L, fmt.Errorf("zu viele Cluster für den Umbau")
	}
	return L, nil
}

// FATMinSize liefert die kleinste mögliche Größe in Byte.
func FATMinSize(d rw, base int64) (int64, error) {
	v, err := openFATVol(d, base)
	if err != nil {
		return 0, err
	}
	t, err := v.walk()
	if err != nil {
		return 0, err
	}
	used := t.used()
	// bei exFAT schrumpft die Bitmap mit; etwas Luft lassen
	cnt := used + used/100 + 16
	switch v.kind {
	case "FAT32":
		if cnt < 65525 {
			cnt = 65525
		}
	case "FAT16":
		if cnt < 4085 {
			cnt = 4085
		}
	}
	n := v.heap*v.bps + cnt*v.csz
	return (n + (1 << 20) - 1) &^ ((1 << 20) - 1), nil
}

// FATResize bringt das Volume ab base auf newBytes (kleiner oder größer).
func FATResize(d rw, base, newBytes int64, log func(string)) error {
	v, err := openFATVol(d, base)
	if err != nil {
		return err
	}
	t, err := v.walk()
	if err != nil {
		return err
	}
	if t.lost > 0 && log != nil {
		log(fmt.Sprintf(ui.T("%d Cluster waren belegt, gehören aber zu keiner Datei – sie werden freigegeben (wie chkdsk)."), t.lost))
	}
	L, err := v.layoutFor(newBytes)
	if err != nil {
		return err
	}
	if v.kind == "FAT16" && L.totSec < newBytes/v.bps-v.spc && log != nil {
		log(ui.T("FAT16: Die FAT reicht nicht für die ganze Partition – das Dateisystem wird so weit wie möglich vergrößert."))
	}
	if L.count == v.count && L.heap == v.heap && L.totSec == v.totSec {
		return nil
	}
	// exFAT: Bitmap auf die neue Clusterzahl bringen
	newMax := L.count + 1
	k := uint32(L.k)
	// Zielnummer: c−k, außer der Cluster muss umziehen
	isUsed := func(c uint32) bool { return c >= 2 && c <= v.count+1 && t.owner[c] >= 0 }
	isBad := func(c uint32) bool { return c >= 2 && c <= v.count+1 && v.fat[c] == v.bad() }
	freeSlot := func(n uint32) bool {
		c := n + k
		return !isUsed(c) && !isBad(c)
	}
	taken := make([]bool, int64(newMax)+1)
	next := uint32(2)
	alloc := func() (uint32, error) {
		for ; next <= newMax; next++ {
			if freeSlot(next) && !taken[next] {
				n := next
				taken[n] = true
				next++
				return n, nil
			}
		}
		return 0, fmt.Errorf("nicht genug freier Platz im Dateisystem für die neue Größe")
	}
	// zusammenhängender freier Bereich (exFAT-Bitmap und Großbuchstabentabelle liest Linux am Stück)
	findRun := func(n int) (uint32, error) {
		run := 0
		for c := uint32(2); c <= newMax; c++ {
			if freeSlot(c) && !taken[c] {
				run++
				if run == n {
					start := c - uint32(n) + 1
					for x := start; x <= c; x++ {
						taken[x] = true
					}
					return start, nil
				}
			} else {
				run = 0
			}
		}
		return 0, fmt.Errorf("kein zusammenhängender freier Bereich von %d Clustern für die exFAT-Verwaltungsdaten", n)
	}
	// Bitmap-Länge (exFAT)
	if v.exfat() {
		bmClusters := ((int64(L.count)+7)/8 + v.csz - 1) / v.csz
		o := t.objs[t.bitmap]
		if int64(len(o.chain)) > bmClusters {
			for _, c := range o.chain[bmClusters:] {
				t.owner[c] = -1
			}
			o.chain = o.chain[:bmClusters]
		}
		o.size = (int64(L.count) + 7) / 8
	}
	type move struct{ from, to uint32 }
	var moves []move
	var relocated int64
	// exFAT: Bitmap und Großbuchstabentabelle bleiben zusammenhängend
	if v.exfat() {
		for _, s := range t.sites {
			if s.kind != siteExPrimary || s.obj < 0 || t.objs[s.obj].nchain != nil {
				continue
			}
			o := t.objs[s.obj]
			want := len(o.chain)
			if s.obj == t.bitmap {
				want = int(((int64(L.count)+7)/8 + v.csz - 1) / v.csz)
			}
			keep := len(o.chain) >= want
			for i := 0; keep && i < want; i++ {
				n := int64(o.chain[i]) - int64(k)
				keep = n >= 2 && n <= int64(newMax) && (i == 0 || o.chain[i] == o.chain[i-1]+1)
			}
			if keep {
				o.nchain = make([]uint32, want)
				for i := range o.nchain {
					o.nchain[i] = o.chain[i] - k
				}
				continue
			}
			start, err := findRun(want)
			if err != nil {
				return err
			}
			o.nchain = make([]uint32, want)
			for i := range o.nchain {
				o.nchain[i] = start + uint32(i)
				if i < len(o.chain) && s.obj != t.bitmap {
					moves = append(moves, move{o.chain[i], o.nchain[i]})
					relocated++
				}
			}
		}
	}
	for _, o := range t.objs {
		if o.nchain != nil {
			continue
		}
		o.nchain = make([]uint32, len(o.chain))
		for i, c := range o.chain {
			n := int64(c) - int64(k)
			if n >= 2 && n <= int64(newMax) {
				o.nchain[i] = uint32(n)
				continue
			}
			to, err := alloc()
			if err != nil {
				return err
			}
			o.nchain[i] = to
			moves = append(moves, move{c, to})
			relocated++
		}
	}
	if log != nil && relocated > 0 {
		log(fmt.Sprintf(ui.T("%s: %d Cluster (%s) werden umgesetzt."), v.kind, relocated, ui.SI(relocated*v.csz)))
	}
	newOff := func(n uint32) int64 { return v.base + L.heap*v.bps + int64(n-2)*v.csz }
	// 1. Daten umsetzen (zusammenhängende Läufe in einem Stück)
	sort.Slice(moves, func(i, j int) bool { return moves[i].from < moves[j].from })
	for i := 0; i < len(moves); {
		j := i + 1
		for j < len(moves) && moves[j].from == moves[j-1].from+1 && moves[j].to == moves[j-1].to+1 && int64(j-i)*v.csz < 8<<20 {
			j++
		}
		buf, err := v.io.read(v.clusOff(moves[i].from), int(int64(j-i)*v.csz))
		if err != nil {
			return err
		}
		if err := v.io.write(newOff(moves[i].to), buf); err != nil {
			return err
		}
		i = j
	}
	if err := syncRW(d); err != nil {
		return err
	}
	// 2. Verzeichniseinträge anpassen
	dirPos := func(dir int, off int64) int64 {
		if dir < 0 {
			return v.base + (v.fatStart+v.nfats*v.fatLen)*v.bps + off
		}
		o := t.objs[dir]
		return newOff(o.nchain[off/v.csz]) + off%v.csz
	}
	contiguous := func(ch []uint32) bool {
		for i := 1; i < len(ch); i++ {
			if ch[i] != ch[i-1]+1 {
				return false
			}
		}
		return true
	}
	setsTouched := map[[2]int64]fsite{}
	for _, s := range t.sites {
		pos := dirPos(s.dir, s.off)
		var first uint32
		if s.obj >= 0 {
			first = t.objs[s.obj].nchain[0]
		}
		switch s.kind {
		case siteFATEntry:
			e, err := v.io.read(pos, 32)
			if err != nil {
				return err
			}
			if s.obj < 0 {
				continue
			}
			binary.LittleEndian.PutUint16(e[26:], uint16(first))
			if v.kind == "FAT32" {
				binary.LittleEndian.PutUint16(e[20:], uint16(first>>16))
			}
			if err := v.io.patch(pos, e); err != nil {
				return err
			}
		case siteExPrimary:
			e, err := v.io.read(pos, 32)
			if err != nil {
				return err
			}
			binary.LittleEndian.PutUint32(e[20:], first)
			if s.obj == t.bitmap {
				binary.LittleEndian.PutUint64(e[24:], uint64(t.objs[s.obj].size))
			}
			if err := v.io.patch(pos, e); err != nil {
				return err
			}
		case siteExStream:
			e, err := v.io.read(pos, 32)
			if err != nil {
				return err
			}
			o := t.objs[s.obj]
			binary.LittleEndian.PutUint32(e[20:], first)
			if !contiguous(o.nchain) {
				o.contig = false
			}
			if o.contig {
				e[1] |= 2
			} else {
				e[1] &^= 2
			}
			if err := v.io.patch(pos, e); err != nil {
				return err
			}
			setsTouched[[2]int64{int64(s.dir), s.setStart}] = s
		}
	}
	// exFAT: Prüfsummen der geänderten Eintragsgruppen
	for _, s := range setsTouched {
		set := make([]byte, 0, 32*s.setCount)
		for i := 0; i < s.setCount; i++ {
			e, err := v.io.read(dirPos(s.dir, s.setStart+int64(32*i)), 32)
			if err != nil {
				return err
			}
			set = append(set, e...)
		}
		var sum uint16
		for i, c := range set {
			if i == 2 || i == 3 {
				continue
			}
			sum = (sum>>1 | sum<<15) + uint16(c)
		}
		var cs [2]byte
		binary.LittleEndian.PutUint16(cs[:], sum)
		if err := v.io.patch(dirPos(s.dir, s.setStart)+2, cs[:]); err != nil {
			return err
		}
	}
	if err := v.io.flush(); err != nil {
		return err
	}
	// 3. exFAT-Bitmap neu
	if v.exfat() {
		bm := make([]byte, int64(len(t.objs[t.bitmap].nchain))*v.csz)
		for _, o := range t.objs {
			for _, n := range o.nchain {
				bm[(n-2)/8] |= 1 << ((n - 2) % 8)
			}
		}
		for c := uint32(2); c <= v.count+1; c++ { // gesperrte (defekte) Cluster bleiben belegt
			if n := int64(c) - int64(k); t.owner[c] < 0 && v.fat[c] == v.bad() && n >= 2 && n <= int64(newMax) {
				bm[(n-2)/8] |= 1 << ((n - 2) % 8)
			}
		}
		for i, n := range t.objs[t.bitmap].nchain {
			if err := v.io.write(newOff(n), bm[int64(i)*v.csz:int64(i+1)*v.csz]); err != nil {
				return err
			}
		}
	}
	// 4. FAT neu
	ents := L.fatLen * v.bps / v.entSize()
	nf := make([]uint32, ents)
	nf[0], nf[1] = v.fat01[0], v.fat01[1]
	for c := uint32(2); c <= v.count+1; c++ {
		if v.fat[c] == v.bad() {
			if n := int64(c) - int64(k); n >= 2 && n <= int64(newMax) {
				nf[n] = v.bad()
			}
		}
	}
	for _, o := range t.objs {
		if v.exfat() && o.contig && o.stream {
			continue
		}
		for i, n := range o.nchain {
			if i+1 < len(o.nchain) {
				nf[n] = o.nchain[i+1]
			} else {
				nf[n] = v.eoc()
			}
		}
	}
	raw := make([]byte, ents*v.entSize())
	for i, x := range nf {
		if v.kind == "FAT16" {
			binary.LittleEndian.PutUint16(raw[i*2:], uint16(x))
		} else {
			binary.LittleEndian.PutUint32(raw[i*4:], x)
		}
	}
	for i := int64(0); i < v.nfats; i++ {
		if err := v.io.write(v.base+(v.fatStart+i*L.fatLen)*v.bps, raw); err != nil {
			return err
		}
	}
	if err := syncRW(d); err != nil {
		return err
	}
	// 5. Bootsektor
	var free int64 = int64(L.count)
	for _, o := range t.objs {
		free -= int64(len(o.nchain))
	}
	if err := v.writeBoot(L, t, free); err != nil {
		return err
	}
	return syncRW(d)
}

func (v *fatVol) writeBoot(L fatLayout, t *ftree, free int64) error {
	if v.exfat() {
		boot := append([]byte(nil), v.boot...)
		binary.LittleEndian.PutUint64(boot[72:], uint64(L.totSec))
		binary.LittleEndian.PutUint32(boot[84:], uint32(L.fatLen))
		binary.LittleEndian.PutUint32(boot[88:], uint32(L.heap))
		binary.LittleEndian.PutUint32(boot[92:], L.count)
		binary.LittleEndian.PutUint32(boot[96:], t.objs[t.root].nchain[0])
		boot[112] = 0xFF
		sum := exfatBootChecksum(boot[:11*v.bps], v.bps)
		for i := int64(0); i < v.bps; i += 4 {
			binary.LittleEndian.PutUint32(boot[11*v.bps+i:], sum)
		}
		// Sicherung zuerst, dann das Original
		if err := v.io.write(v.base+12*v.bps, boot); err != nil {
			return err
		}
		return v.io.write(v.base, boot)
	}
	b := append([]byte(nil), v.boot...)
	if L.totSec < 65536 && v.kind == "FAT16" {
		binary.LittleEndian.PutUint16(b[19:], uint16(L.totSec))
		binary.LittleEndian.PutUint32(b[32:], 0)
	} else {
		binary.LittleEndian.PutUint16(b[19:], 0)
		binary.LittleEndian.PutUint32(b[32:], uint32(L.totSec))
	}
	if v.kind == "FAT32" {
		binary.LittleEndian.PutUint32(b[36:], uint32(L.fatLen))
		binary.LittleEndian.PutUint32(b[44:], t.objs[t.root].nchain[0])
		fsi := int64(binary.LittleEndian.Uint16(b[48:]))
		bk := int64(binary.LittleEndian.Uint16(b[50:]))
		if fsi > 0 && fsi < 32 {
			s, err := v.io.read(v.base+fsi*v.bps, int(v.bps))
			if err != nil {
				return err
			}
			if le32b(s, 0) == 0x41615252 && le32b(s, 484) == 0x61417272 {
				binary.LittleEndian.PutUint32(s[488:], uint32(free))
				binary.LittleEndian.PutUint32(s[492:], 0xFFFFFFFF)
				if err := v.io.write(v.base+fsi*v.bps, s); err != nil {
					return err
				}
				if bk > 0 && bk < 32 {
					if err := v.io.write(v.base+(bk+fsi)*v.bps, s); err != nil {
						return err
					}
				}
			}
		}
		if bk > 0 && bk < 32 {
			if err := v.io.write(v.base+bk*v.bps, b); err != nil {
				return err
			}
		}
	}
	return v.io.write(v.base, b)
}

// FATHoles sperrt im freien Platz je Eintrag in sizes ein zusammenhängendes Stück: Die Cluster werden als defekt
// markiert, kein System legt dort mehr etwas ab. Geliefert werden die Lagen (Byte ab Beginn des Dateisystems, auf 64 KiB
// ausgerichtet), über das Laufwerk verteilt. Dateien werden nicht angefasst.
func FATHoles(d rw, base int64, sizes []int64) ([]int64, error) {
	if err := FATCheck(d, base); err != nil {
		return nil, err
	}
	v, err := openFATVol(d, base)
	if err != nil {
		return nil, err
	}
	t, err := v.walk()
	if err != nil {
		return nil, err
	}
	const align = 64 << 10
	free := func(c uint32) bool { return t.owner[c] < 0 && v.fat[c] != v.bad() }
	heap, end := v.heap*v.bps, v.heap*v.bps+int64(v.count)*v.csz
	clus := func(off int64) uint32 { return uint32((off-heap)/v.csz) + 2 }
	// find: erste passende Lage ab from
	find := func(from, size int64) int64 {
		if from < heap {
			from = heap
		}
		for o := (from + align - 1) &^ (align - 1); o+size <= end; {
			next := int64(-1)
			for c := clus(o); c <= clus(o+size-1); c++ {
				if !free(c) {
					next = heap + int64(c-1)*v.csz // Ende dieses Clusters
				}
			}
			if next < 0 {
				return o
			}
			o = (next + align - 1) &^ (align - 1)
		}
		return -1
	}
	var out []int64
	for i, size := range sizes {
		at := find(heap+(end-heap)/int64(len(sizes)+1)*int64(i), size)
		if at < 0 {
			at = find(heap, size)
		}
		if at < 0 {
			return nil, fmt.Errorf("im Dateisystem ist nicht genug zusammenhängender Platz frei – ein paar Dateien löschen oder auslagern und noch einmal versuchen")
		}
		for c := clus(at); c <= clus(at+size-1); c++ {
			v.fat[c] = v.bad()
		}
		out = append(out, at)
	}
	var bm []byte
	if v.exfat() {
		if bm, err = t.readBitmap(v); err != nil {
			return nil, err
		}
	}
	marked := int64(0)
	for i, size := range sizes {
		for c := clus(out[i]); c <= clus(out[i]+size-1); c++ {
			marked++
			for f := int64(0); f < v.nfats; f++ {
				e := make([]byte, v.entSize())
				if v.kind == "FAT16" {
					binary.LittleEndian.PutUint16(e, uint16(v.bad()))
				} else {
					binary.LittleEndian.PutUint32(e, v.bad())
				}
				if err := v.io.patch(base+(v.fatStart+f*v.fatLen)*v.bps+int64(c)*v.entSize(), e); err != nil {
					return nil, err
				}
			}
			if bm != nil {
				i := int64(c-2) / 8
				bm[i] |= 1 << ((c - 2) % 8)
				if err := v.io.patch(v.clusOff(t.objs[t.bitmap].chain[i/v.csz])+i%v.csz, bm[i:i+1]); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := v.io.flush(); err != nil {
		return nil, err
	}
	if v.kind == "FAT32" { // freie Cluster im FSInfo-Sektor
		if o := int64(binary.LittleEndian.Uint16(v.boot[48:])); o > 0 && o < 32 {
			b, err := v.io.read(base+o*v.bps, 512)
			if err != nil {
				return nil, err
			}
			if n := int64(le32b(b, 488)); le32b(b, 484) == 0x61417272 && n != 0xFFFFFFFF && n >= marked {
				binary.LittleEndian.PutUint32(b[488:], uint32(n-marked))
				if err := v.io.write(base+o*v.bps, b); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := syncRW(d); err != nil {
		return nil, err
	}
	return out, FATCheck(d, base)
}

// FATCheck prüft Ketten, Querverweise und (exFAT) die Bitmap, nur lesend.
func FATCheck(d rw, base int64) error {
	v, err := openFATVol(d, base)
	if err != nil {
		return err
	}
	t, err := v.walk()
	if err != nil {
		return err
	}
	if v.exfat() {
		bm, err := t.readBitmap(v)
		if err != nil {
			return err
		}
		for c := uint32(2); c <= v.count+1; c++ {
			set := bm[(c-2)/8]&(1<<((c-2)%8)) != 0
			if !set && t.owner[c] >= 0 {
				return fmt.Errorf("%w (Cluster %d belegt, in der Bitmap aber frei)", errFATBroken, c)
			}
		}
	} else {
		for c := uint32(2); c <= v.count+1; c++ {
			if t.owner[c] >= 0 && v.fat[c] == 0 {
				return fmt.Errorf("%w (Cluster %d belegt, in der FAT aber frei)", errFATBroken, c)
			}
		}
	}
	if t.lost > 0 {
		return fmt.Errorf("%d verlorene Cluster (belegt, aber ohne Datei) – mit chkdsk bzw. fsck reparieren", t.lost)
	}
	return nil
}

func syncRW(d rw) error {
	if s, ok := d.(interface{ Sync() error }); ok {
		return s.Sync()
	}
	return nil
}
