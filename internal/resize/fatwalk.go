package resize

import (
	"encoding/binary"
	"fmt"
	"strings"
)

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

// fatWalker liest den Verzeichnisbaum eines Volumes in einen ftree.
type fatWalker struct {
	v       *fatVol
	t       *ftree
	byFirst map[uint32]int // erster Cluster → Objekt
	queue   []fatDirJob
}

type fatDirJob struct{ obj, depth int }

// walk liest den ganzen Baum.
func (v *fatVol) walk() (*ftree, error) {
	t := &ftree{owner: make([]int32, v.count+2), root: -1, bitmap: -1}
	for i := range t.owner {
		t.owner[i] = -1
	}
	w := &fatWalker{v: v, t: t, byFirst: map[uint32]int{}}
	if v.kind == "FAT16" {
		w.queue = append(w.queue, fatDirJob{obj: -1})
	} else {
		r, err := w.addChain(v.rootClus, 0, false, true)
		if err != nil {
			return nil, err
		}
		if r < 0 {
			return nil, fmt.Errorf("%w (kein Wurzelverzeichnis)", errFATBroken)
		}
		t.root = r
		w.queue = append(w.queue, fatDirJob{obj: r})
	}
	seen := map[int]bool{}
	for len(w.queue) > 0 {
		p := w.queue[0]
		w.queue = w.queue[1:]
		if p.obj >= 0 {
			if seen[p.obj] {
				continue
			}
			seen[p.obj] = true
		}
		if p.depth > 256 {
			return nil, fmt.Errorf("%w (Verzeichnisse zu tief verschachtelt)", errFATBroken)
		}
		b, err := w.readDir(p.obj)
		if err != nil {
			return nil, err
		}
		if v.exfat() {
			err = w.scanExFAT(p, b)
		} else {
			err = w.scanFAT(p, b)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := t.countLost(v); err != nil {
		return nil, err
	}
	return t, nil
}

// addChain folgt der Kette ab first und legt dafür ein Objekt an (−1 bei leerer Datei). length 0 heißt: bis zum
// Ende der Kette. Jeder Cluster darf nur einmal vorkommen.
func (w *fatWalker) addChain(first uint32, length int64, contig, isDir bool) (int, error) {
	v, t := w.v, w.t
	if first == 0 {
		return -1, nil
	}
	if _, ok := w.byFirst[first]; ok {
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
	w.byFirst[first] = idx
	t.objs = append(t.objs, o)
	return idx, nil
}

// readDir liest den Inhalt eines Verzeichnisses (−1 = Wurzelbereich von FAT16).
func (w *fatWalker) readDir(dir int) ([]byte, error) {
	v := w.v
	if dir < 0 {
		return v.io.read(v.base+(v.fatStart+v.nfats*v.fatLen)*v.bps, int(v.rootSecs*v.bps))
	}
	o := w.t.objs[dir]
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

// scanExFAT wertet den Inhalt b eines exFAT-Verzeichnisses aus.
func (w *fatWalker) scanExFAT(p fatDirJob, b []byte) error {
	t := w.t
	for i := 0; i+32 <= len(b); {
		e := b[i : i+32]
		typ := e[0]
		if typ == 0 {
			break
		}
		switch typ {
		case 0x81, 0x82:
			first := le32b(e, 20)
			ln := int64(binary.LittleEndian.Uint64(e[24:]))
			o, err := w.addChain(first, ln, false, false)
			if err != nil {
				return err
			}
			if typ == 0x81 && t.bitmap < 0 {
				t.bitmap = o
			}
			t.sites = append(t.sites, fsite{kind: siteExPrimary, dir: p.obj, off: int64(i), obj: o})
			i += 32
		case 0x85:
			sc := int(e[1])
			if sc < 1 || i+32*(sc+1) > len(b) {
				return fmt.Errorf("%w (unvollständige Eintragsgruppe)", errFATBroken)
			}
			if err := w.addExFATSet(p, b[i:i+32*(sc+1)], int64(i)); err != nil {
				return err
			}
			i += 32 * (sc + 1)
		default: // auch gelöschte Einträge (Bit 7 nicht gesetzt)
			i += 32
		}
	}
	return nil
}

// addExFATSet nimmt die Eintragsgruppe set (Datei oder Verzeichnis) ab Byte start des Verzeichnisses auf.
func (w *fatWalker) addExFATSet(p fatDirJob, set []byte, start int64) error {
	isDir := le16b(set, 4)&0x10 != 0
	n := len(set) / 32
	for j := 1; j < n; j++ {
		s := set[32*j : 32*(j+1)]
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
		o, err := w.addChain(first, ln, s[1]&2 != 0, d)
		if err != nil {
			return err
		}
		w.t.objs[o].stream = true
		w.t.sites = append(w.t.sites, fsite{kind: siteExStream, dir: p.obj, off: start + int64(32*j), obj: o, setStart: start, setCount: n})
		if d {
			w.queue = append(w.queue, fatDirJob{obj: o, depth: p.depth + 1})
		}
	}
	return nil
}

// scanFAT wertet den Inhalt b eines Verzeichnisses von FAT16 oder FAT32 aus.
func (w *fatWalker) scanFAT(p fatDirJob, b []byte) error {
	for i := 0; i+32 <= len(b); i += 32 {
		e := b[i : i+32]
		if e[0] == 0 {
			break
		}
		if e[0] == 0xE5 || e[11] == 0x0F || e[11]&0x08 != 0 {
			continue
		}
		first := le16b(e, 26)
		if w.v.kind == "FAT32" {
			first |= le16b(e, 20) << 16
		}
		if first == 0 {
			continue
		}
		isDir := e[11]&0x10 != 0
		name := string(e[0:11])
		var o int
		if name == ".          " || name == "..         " {
			o2, ok := w.byFirst[first]
			if !ok {
				return fmt.Errorf("%w (Verweis „%s“ zeigt ins Leere)", errFATBroken, strings.TrimSpace(name))
			}
			o = o2
		} else {
			size := int64(le32b(e, 28))
			if isDir {
				size = 0
			}
			var err error
			if o, err = w.addChain(first, size, false, isDir); err != nil {
				return err
			}
			if isDir {
				w.queue = append(w.queue, fatDirJob{obj: o, depth: p.depth + 1})
			}
		}
		w.t.sites = append(w.t.sites, fsite{kind: siteFATEntry, dir: p.obj, off: int64(i), obj: o})
	}
	return nil
}

// countLost zählt Cluster, die belegt, aber von keiner Datei aus erreichbar sind.
func (t *ftree) countLost(v *fatVol) error {
	if !v.exfat() {
		for c := uint32(2); c <= v.count+1; c++ {
			if v.fat[c] != 0 && v.fat[c] != v.bad() && t.owner[c] < 0 {
				t.lost++
			}
		}
		return nil
	}
	if t.bitmap < 0 {
		return fmt.Errorf("%w (keine Belegungsbitmap)", errFATBroken)
	}
	bm, err := t.readBitmap(v)
	if err != nil {
		return err
	}
	for c := uint32(2); c <= v.count+1; c++ {
		set := bm[(c-2)/8]&(1<<((c-2)%8)) != 0
		if set && t.owner[c] < 0 && v.fat[c] != v.bad() { // als defekt gesperrte Cluster gehören niemandem
			t.lost++
		}
	}
	return nil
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
