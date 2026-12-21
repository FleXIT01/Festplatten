package fsx

import (
	"fmt"
	"io"
	"sort"
	"unicode/utf16"
)

// ReFS 3.x (Windows Server 2016 und neuer, Windows 10/11 „Dev Drive“): nur lesen.
//
// Aufbau, aus echten Abbildern von Windows Server 2025 (ReFS 3.14) ermittelt und
// prüfsummengenau gegengeprüft:
//
//   - Bootsektor: „ReFS“ ab 3, Sektoren ab 0x18, Bytes/Sektor 0x20,
//     Sektoren/Cluster 0x24, Version 0x28/0x29.
//   - Superblock „SUPB“ in Cluster 30 mit einer Liste von Checkpoints („CHKP“);
//     der Checkpoint mit der höchsten Uhr gilt.
//   - Der Checkpoint verweist auf die Wurzeln der Metadaten-Tabellen
//     (0 = Objekttabelle, 7 = Containertabelle, …). Jede Tabelle ist ein
//     B+-Baum aus Seiten „MSB+“ (16 KB bei 4-KB-Clustern).
//   - Fast alle Clusternummern sind virtuell: die oberen Bits wählen einen
//     Container, den die Containertabelle auf physische Cluster abbildet.
//   - Die Objekttabelle liefert zu jeder Verzeichnis-ID die Wurzel ihres Baums.
//     Einträge 0x30 sind Namen (Typ 1 Datei, 2 Verzeichnis); eine Datei ist dort
//     als eingebettete Tabelle mit Zeiten, Größe und Datenattribut abgelegt.
//
// Gelöschte Dateien findet fpt auf ReFS nicht: ReFS überschreibt Metadaten nie
// an Ort und Stelle, alte Baumstände werden aber sofort wiederverwendet. Für
// gelöschte Daten bleibt „Dateien nach Typ suchen“ (Carving).

const (
	refsRootDirID = 0x600
	refsMaxDepth  = 12
)

type ReFS struct {
	r        ReaderAt
	off      int64
	cl       int64 // Clustergröße
	pg       int64 // Seitengröße der Metadaten
	clusters uint64
	major    byte
	minor    byte
	cont     map[uint64][2]uint64 // Container → physischer Start, Anzahl Cluster
	shift    uint
	objs     map[uint64]uint64 // Objekt-ID → virtuelle Wurzel
	pages    int               // gelesene Seiten (Schutz gegen Schleifen)
}

type refsExt struct {
	vcn, phys, n int64
}

type refsEnt struct {
	key, val []byte
	flags    uint16
}

func (f *ReFS) Kind() string { return fmt.Sprintf("ReFS %d.%d", f.major, f.minor) }

// OpenReFS öffnet ein ReFS-Volume ab off.
func OpenReFS(r ReaderAt, off int64) (*ReFS, error) {
	b := read(r, off, 512)
	if len(b) < 512 || string(b[3:7]) != "ReFS" {
		return nil, fmt.Errorf("kein ReFS")
	}
	bps, spc := int64(le32(b, 0x20)), int64(le32(b, 0x24))
	f := &ReFS{r: r, off: off, cl: bps * spc, clusters: le64(b, 0x18) / uint64(maxI64(spc, 1)), major: b[0x28], minor: b[0x29]}
	if bps < 512 || bps > 4096 || f.cl < 4096 || f.cl > 65536 {
		return nil, fmt.Errorf("unplausible ReFS-Clustergröße")
	}
	if f.major < 2 {
		return nil, fmt.Errorf("ReFS %d.%d (Windows 8/Server 2012) wird nicht unterstützt – nur ReFS 3.x", f.major, f.minor)
	}
	f.pg = 16384
	if f.cl > f.pg {
		f.pg = f.cl
	}
	sb := f.phys(30, f.pg)
	if len(sb) < 0x80 || string(sb[:4]) != "SUPB" {
		return nil, fmt.Errorf("ReFS: Superblock nicht gefunden")
	}
	co, cc := int(le32(sb, 0x70)), int(le32(sb, 0x74))
	if cc < 1 || cc > 8 || co < 0 || co+8*cc > len(sb) {
		return nil, fmt.Errorf("ReFS: Checkpoint-Liste unplausibel")
	}
	var ck []byte
	for i := 0; i < cc; i++ {
		c := f.phys(le64(sb, co+8*i), f.pg)
		if len(c) >= 0xa0 && string(c[:4]) == "CHKP" && (ck == nil || le64(c, 0x10) > le64(ck, 0x10)) {
			ck = c
		}
	}
	if ck == nil {
		return nil, fmt.Errorf("ReFS: kein gültiger Checkpoint")
	}
	n, oo := int(le32(ck, 0x90)), int(le32(ck, 0x94))
	if n < 8 || n > 64 || oo < 0 || oo+4*n > len(ck) {
		return nil, fmt.Errorf("ReFS: Tabellenliste unplausibel")
	}
	ref := func(i int) uint64 {
		o := int(le32(ck, oo+4*i))
		if o < 0 || o+8 > len(ck) {
			return 0
		}
		return le64(ck, o)
	}
	// Containertabelle (physisch adressiert)
	f.cont = map[uint64][2]uint64{}
	f.walk(ref(7), false, 0, func(e refsEnt) {
		if len(e.key) >= 8 && len(e.val) >= 0xa0 {
			f.cont[le64(e.key, 0)] = [2]uint64{le64(e.val, 0x90), le64(e.val, 0x98)}
		}
	})
	if len(f.cont) == 0 {
		return nil, fmt.Errorf("ReFS: Containertabelle leer")
	}
	// Breite der Container-Adresse: die Variante, bei der die Wurzel der
	// Objekttabelle eine gültige Seite mit passender eigener Adresse ergibt
	obj := ref(0)
	for s := uint(10); s <= 24 && f.shift == 0; s++ {
		f.shift = s
		if p := f.vpage(obj); p == nil || le64(p, 0x20) != obj {
			f.shift = 0
		}
	}
	if f.shift == 0 {
		return nil, fmt.Errorf("ReFS: Objekttabelle nicht lesbar")
	}
	f.objs = map[uint64]uint64{}
	f.walk(obj, true, 0, func(e refsEnt) {
		if len(e.key) >= 16 && len(e.val) >= 0x28 {
			f.objs[le64(e.key, 8)] = le64(e.val, 0x20)
		}
	})
	if _, ok := f.objs[refsRootDirID]; !ok {
		return nil, fmt.Errorf("ReFS: Stammverzeichnis nicht gefunden")
	}
	return f, nil
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (f *ReFS) phys(lcn uint64, n int64) []byte {
	if lcn == 0 || (f.clusters > 0 && lcn >= f.clusters) {
		return nil
	}
	return read(f.r, f.off+int64(lcn)*f.cl, int(n))
}

// tr bildet eine virtuelle Clusternummer auf eine physische ab.
func (f *ReFS) tr(v uint64) (uint64, bool) {
	c, ok := f.cont[v>>f.shift]
	if !ok {
		return 0, false
	}
	o := v & (1<<f.shift - 1)
	if c[1] > 0 && o >= c[1] {
		return 0, false
	}
	return c[0] + o, true
}

func (f *ReFS) vpage(v uint64) []byte {
	p, ok := f.tr(v)
	if !ok {
		return nil
	}
	b := f.phys(p, f.pg)
	if len(b) < 0x60 || string(b[:4]) != "MSB+" {
		return nil
	}
	return b
}

// refsNode zerlegt einen Knoten ab base (Seiten: 0x50, eingebettet: 0).
func refsNode(b []byte, base int) (height byte, ents []refsEnt, ok bool) {
	if base < 0 || base+4 > len(b) {
		return 0, nil, false
	}
	ih := base + int(le32(b, base))
	if ih < base || ih+40 > len(b) {
		return 0, nil, false
	}
	ks, kc := int(le32(b, ih+16)), int(le32(b, ih+20))
	if kc < 0 || kc > 1<<16 || ks < 0 || ih+ks+4*kc > len(b) {
		return 0, nil, false
	}
	for i := 0; i < kc; i++ {
		e := ih + int(le32(b, ih+ks+4*i)&0xffff)
		if e+16 > len(b) {
			continue
		}
		ko, kl, fl, vo, vl := int(le16(b, e+4)), int(le16(b, e+6)), le16(b, e+8), int(le16(b, e+10)), int(le32(b, e+12))
		if e+ko+kl > len(b) || vl < 0 || e+vo+vl > len(b) || e+vo+vl < e {
			continue
		}
		ents = append(ents, refsEnt{key: b[e+ko : e+ko+kl], flags: fl, val: b[e+vo : e+vo+vl]})
	}
	return b[ih+12], ents, true
}

// walk besucht alle Blatteinträge eines Baums (virtuell oder physisch adressiert).
func (f *ReFS) walk(root uint64, virtual bool, depth int, fn func(refsEnt)) {
	if depth > refsMaxDepth || f.pages > 1<<22 {
		return
	}
	f.pages++
	var b []byte
	if virtual {
		b = f.vpage(root)
	} else if b = f.phys(root, f.pg); len(b) < 4 || string(b[:4]) != "MSB+" {
		b = nil
	}
	if b == nil {
		return
	}
	h, ents, ok := refsNode(b, 0x50)
	if !ok {
		return
	}
	for _, e := range ents {
		if h > 0 {
			if len(e.val) >= 8 {
				f.walk(le64(e.val, 0), virtual, depth+1, fn)
			}
			continue
		}
		fn(e)
	}
}

func refsName(k []byte) string {
	if len(k) < 4 {
		return ""
	}
	u := make([]uint16, (len(k)-4)/2)
	for i := range u {
		u[i] = le16(k, 4+2*i)
	}
	return string(utf16.Decode(u))
}

// List liefert alle vorhandenen Dateien. Gelöschte Dateien kennt fpt auf ReFS nicht.
func (f *ReFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	if deletedOnly {
		return nil, nil
	}
	var out []*FileEntry
	seen := map[uint64]bool{}
	var dir func(id uint64, path string, depth int)
	dir = func(id uint64, path string, depth int) {
		root, ok := f.objs[id]
		if !ok || seen[id] || depth > 256 {
			return
		}
		seen[id] = true
		f.walk(root, true, 0, func(e refsEnt) {
			if len(e.key) < 6 || le16(e.key, 0) != 0x30 {
				return
			}
			name := refsName(e.key)
			p := path + "/" + name
			switch le16(e.key, 2) {
			case 2:
				if len(e.val) >= 16 {
					d := &FileEntry{ID: le64(e.val, 8), Name: name, Path: p, Dir: true, Chance: "vorhanden", fs: f}
					out = append(out, d)
					dir(d.ID, p, depth+1)
				}
			case 1:
				if fe := f.file(e, name, p); fe != nil {
					out = append(out, fe)
				}
			}
			if progress != nil {
				progress(int64(len(out)), 0)
			}
		})
	}
	dir(refsRootDirID, "", 0)
	return out, nil
}

// file liest die eingebettete Tabelle einer Datei.
func (f *ReFS) file(e refsEnt, name, path string) *FileEntry {
	if e.flags&1 == 0 {
		return nil
	}
	_, ents, ok := refsNode(e.val, 0)
	if !ok || len(e.val) < 4 {
		return nil
	}
	root := e.val[:minInt(int(le32(e.val, 0)), len(e.val))]
	fe := &FileEntry{Name: name, Path: path, Chance: "vorhanden", fs: f}
	if len(root) >= 0x68 {
		fe.Created = filetime(le64(root, 0x28))
		fe.Modified = filetime(le64(root, 0x30))
		fe.Changed = filetime(le64(root, 0x38))
		fe.Accessed = filetime(le64(root, 0x40))
		fe.Size = int64(le64(root, 0x58))
		fe.ID = le64(root, 0x20)
	}
	if fe.Size < 0 || uint64(fe.Size) > f.clusters*uint64(f.cl) {
		fe.Size = 0
		fe.Chance = "unbekannt"
		return fe
	}
	for _, a := range ents {
		// unbenanntes Datenattribut ($DATA, Typ 0x80)
		if len(a.key) < 16 || a.key[12] != 0x80 {
			continue
		}
		if a.flags&1 == 0 && len(a.key) == 16 && len(a.val) >= 16 {
			o := int(le32(a.val, 8)) + int(le32(a.val, 12))
			if o >= 0 && o+int(fe.Size) <= len(a.val) {
				fe.Resident = append([]byte{}, a.val[o:o+int(fe.Size)]...)
				return fe
			}
		}
		if a.flags&1 != 0 {
			exts := f.extents(a.val)
			fe.extra = exts
			for _, x := range exts {
				if n := len(fe.Runs); n > 0 && fe.Runs[n-1].LCN+fe.Runs[n-1].Length == x.phys {
					fe.Runs[n-1].Length += x.n
				} else {
					fe.Runs = append(fe.Runs, Run{LCN: x.phys, Length: x.n})
				}
			}
			return fe
		}
	}
	if fe.Size > 0 {
		fe.Chance = "unbekannt"
		fe.Note = "ReFS: Datenattribut nicht gefunden"
	}
	return fe
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// extents liest die eingebettete Extent-Tabelle (kompakte Einträge über den
// Schlüsselindex: virtueller LCN @0, VCN @12, Anzahl @20) und übersetzt sie in
// physische Bereiche – über Containergrenzen hinweg geteilt.
func (f *ReFS) extents(v []byte) []refsExt {
	if len(v) < 4 {
		return nil
	}
	ih := int(le32(v, 0))
	if ih < 0 || ih+24 > len(v) {
		return nil
	}
	ks, kc := int(le32(v, ih+16)), int(le32(v, ih+20))
	if kc < 0 || kc > 1<<16 || ks < 0 || ih+ks+4*kc > len(v) {
		return nil
	}
	var out []refsExt
	for i := 0; i < kc; i++ {
		e := ih + int(le32(v, ih+ks+4*i)&0xffff)
		if e+24 > len(v) {
			continue
		}
		lcn, vcn, n := le64(v, e), int64(le64(v, e+12)), int64(le32(v, e+20))
		for n > 0 {
			p, ok := f.tr(lcn)
			if !ok {
				break
			}
			step := int64(1<<f.shift - lcn&(1<<f.shift-1))
			if step > n {
				step = n
			}
			out = append(out, refsExt{vcn: vcn, phys: int64(p), n: step})
			lcn += uint64(step)
			vcn += step
			n -= step
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].vcn < out[j].vcn })
	return out
}

// Recover schreibt den Inhalt einer Datei (Lücken als Nullen).
func (f *ReFS) Recover(fe *FileEntry, w io.Writer) error {
	if fe.Size < 0 || uint64(fe.Size) > f.clusters*uint64(f.cl) {
		return fmt.Errorf("unplausible Dateigröße")
	}
	if fe.Resident != nil {
		_, err := w.Write(fe.Resident)
		return err
	}
	exts, _ := fe.extra.([]refsExt)
	remaining := fe.Size
	buf := make([]byte, 1<<20)
	var pos int64
	zero := func(to int64) error {
		for pos < to && remaining > 0 {
			n := minI64(minI64(to-pos, remaining), int64(len(buf)))
			for i := range buf[:n] {
				buf[i] = 0
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			pos += n
			remaining -= n
		}
		return nil
	}
	for _, x := range exts {
		if err := zero(x.vcn * f.cl); err != nil {
			return err
		}
		if x.vcn*f.cl < pos {
			continue // überlappend: schon geschrieben
		}
		at := f.off + x.phys*f.cl
		left := x.n * f.cl
		for left > 0 && remaining > 0 {
			n := minI64(minI64(left, remaining), int64(len(buf)))
			k, _ := f.r.ReadAt(buf[:n], at)
			for i := k; i < int(n); i++ {
				buf[i] = 0
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			at += n
			left -= n
			pos += n
			remaining -= n
		}
	}
	return zero(pos + remaining)
}

func minI64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func init() {
	extraOpeners["ReFS"] = func(r ReaderAt, off int64) (Lister, error) { return OpenReFS(r, off) }
}
