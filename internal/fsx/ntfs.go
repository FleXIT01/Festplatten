package fsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

// Run ist ein zusammenhängender Clusterbereich (LCN < 0 = sparse).
type Run struct {
	LCN    int64 `json:"lcn"`
	Length int64 `json:"length"`
}

// FileEntry ist eine (gelöschte oder vorhandene) Datei.
type FileEntry struct {
	ID       uint64    `json:"id"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Dir      bool      `json:"dir"`
	Deleted  bool      `json:"deleted"`
	Modified time.Time `json:"modified"`
	// weitere Zeitstempel (für Zeitachsen/Bodyfile; leer, wenn das Dateisystem sie nicht führt)
	Accessed      time.Time `json:"accessed,omitempty"`
	Changed       time.Time `json:"changed,omitempty"` // Metadaten geändert (ctime / MFT-Änderung)
	Created       time.Time `json:"created,omitempty"`
	Resident      []byte    `json:"-"`
	Runs          []Run     `json:"-"`
	Chance        string    `json:"chance"` // gut / teilweise überschrieben / überschrieben / unbekannt
	Note          string    `json:"note,omitempty"`
	fs            Recoverer
	xfsExt        []xfsExt
	extra         interface{} // dateisystemspezifisch (z. B. APFS: Kompression, Verschlüsselung)
	tail          int64       // so viele Bytes am Ende wurden nie geschrieben und zählen als Nullen
	ntfsDataKnown bool        // das unbenannte Datenattribut wurde gefunden
}

// setInit übernimmt die beschriebene Länge. Bei gelöschten Einträgen zählt nur ein sinnvoller Wert.
func (f *FileEntry) setInit(n int64) {
	f.tail = 0
	if n >= 0 && n < f.Size && (n > 0 || !f.Deleted) {
		f.tail = f.Size - n
	}
}

// Recoverer stellt Dateien eines Dateisystems wieder her.
type Recoverer interface {
	Recover(f *FileEntry, w io.Writer) error
	Kind() string
}

// RecoverTo schreibt die Datei nach dst. Bei *GapError ist sie vollständig angelegt, hat aber Lücken.
func (f *FileEntry) RecoverTo(dst string) error {
	if f.fs == nil {
		return fmt.Errorf("kein Dateisystem zugeordnet")
	}
	if err := os.MkdirAll(path.Dir(toSlash(dst)), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	rerr := f.fs.Recover(f, out)
	var gap *GapError
	if rerr != nil && !errors.As(rerr, &gap) {
		out.Close()
		return rerr
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !f.Modified.IsZero() {
		_ = os.Chtimes(dst, f.Modified, f.Modified)
	}
	return rerr
}

// errLimit beendet eine begrenzte Wiederherstellung (Vorschau) ohne Fehler.
var errLimit = fmt.Errorf("Grenze erreicht")

type limitWriter struct {
	w io.Writer
	n int64
}

func (l *limitWriter) Write(b []byte) (int, error) {
	if l.n <= 0 {
		return 0, errLimit
	}
	if int64(len(b)) > l.n {
		k, err := l.w.Write(b[:l.n])
		l.n -= int64(k)
		if err == nil {
			err = errLimit
		}
		return k, err
	}
	k, err := l.w.Write(b)
	l.n -= int64(k)
	return k, err
}

// WriteContent schreibt den Dateiinhalt nach w (z. B. zum Hashen, ohne Zwischendatei).
func (f *FileEntry) WriteContent(w io.Writer) error {
	if f.fs == nil {
		return fmt.Errorf("kein Dateisystem zugeordnet")
	}
	return f.fs.Recover(f, w)
}

// RecoverLimited schreibt höchstens limit Bytes der Datei nach dst (z. B. für eine Vorschau).
func (f *FileEntry) RecoverLimited(dst string, limit int64) error {
	if limit <= 0 {
		return f.RecoverTo(dst)
	}
	if f.fs == nil {
		return fmt.Errorf("kein Dateisystem zugeordnet")
	}
	if err := os.MkdirAll(path.Dir(toSlash(dst)), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	err = f.fs.Recover(f, &limitWriter{w: out, n: limit})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil && !errors.Is(err, errLimit) && !strings.Contains(err.Error(), errLimit.Error()) {
		return err
	}
	return nil
}

func toSlash(p string) string { return strings.ReplaceAll(p, "\\", "/") }

// NTFS ist ein geöffnetes NTFS-Volume.
type NTFS struct {
	r           ReaderAt
	off         int64
	bps         int64
	cluster     int64
	recSize     int64
	mftRuns     []Run
	totalClust  int64
	bitmap      []byte
	records     int64
	initRecords int64                  // so viele Datensätze sind beschrieben
	dirPath     func(id uint64) string // Pfad eines Ordners (nach List), z. B. für das Änderungsjournal
}

func filetime(v uint64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, (int64(v)-116444736000000000)*100)
}

// OpenBrowse öffnet ein Dateisystem zum gezielten Lesen; bei NTFS ohne die Belegungstabelle (32 MB je TB).
func OpenBrowse(r ReaderAt, off int64) (Lister, error) {
	if inf := Detect(r, off); inf != nil && inf.Type == "NTFS" {
		return openNTFSHeader(r, off)
	}
	l, err := OpenAny(r, off)
	if err == nil {
		LiveOnly(l)
	}
	return l, err
}

// OpenNTFS öffnet das NTFS-Volume ab Offset off.
func OpenNTFS(r ReaderAt, off int64) (*NTFS, error) {
	n, err := openNTFSHeader(r, off)
	if err != nil {
		return nil, err
	}
	// $Bitmap (Datensatz 6) für Überschreibungsprüfung
	if rb, err := n.record(6); err == nil {
		for _, a := range attrs(rb) {
			if a.typ == 0x80 {
				want := n.totalClust/8 + 1
				if a.realSize < want {
					want = a.realSize
				}
				if want > 0 && want < 1<<30 {
					var buf strings.Builder
					a.runs = n.validRuns(a.runs)
					_ = n.readAttr(&a, &writerFunc{func(p []byte) { buf.Write(p) }}, want)
					n.bitmap = []byte(buf.String())
				}
			}
		}
	}
	return n, nil
}

// openNTFSHeader liest nur Bootsektor und Lage der MFT, nicht die Belegung.
func openNTFSHeader(r ReaderAt, off int64) (*NTFS, error) {
	b := read(r, off, 512)
	if len(b) < 512 || string(b[3:11]) != "NTFS    " {
		return nil, fmt.Errorf("kein NTFS-Bootsektor bei Offset %d", off)
	}
	n := &NTFS{r: r, off: off, bps: int64(le16(b, 11))}
	if n.bps != 512 && n.bps != 1024 && n.bps != 2048 && n.bps != 4096 {
		return nil, fmt.Errorf("unplausible NTFS-Sektorgröße %d", n.bps)
	}
	spc := int64(b[13])
	if spc > 128 {
		if 256-spc > 21 {
			return nil, fmt.Errorf("unplausible NTFS-Clustergröße")
		}
		spc = 1 << uint(256-spc)
	}
	if spc == 0 || spc&(spc-1) != 0 {
		return nil, fmt.Errorf("unplausible NTFS-Clustergröße")
	}
	n.cluster = n.bps * spc
	tot := int64(le64(b, 0x28))
	if tot <= 0 {
		return nil, fmt.Errorf("unplausible NTFS-Volumegröße")
	}
	n.totalClust = tot / spc
	mftLCN := int64(le64(b, 0x30))
	cpr := int8(b[0x40])
	if cpr > 0 {
		n.recSize = int64(cpr) * n.cluster
	} else if cpr > -20 {
		n.recSize = 1 << uint(-cpr)
	}
	if n.recSize < 512 || n.recSize > 65536 || n.cluster == 0 {
		return nil, fmt.Errorf("unplausible NTFS-Parameter")
	}
	if mftLCN <= 0 || mftLCN >= n.totalClust+1 {
		return nil, fmt.Errorf("MFT-Position außerhalb des Volumes")
	}
	// Datensatz 0 ($MFT) lesen, um alle MFT-Fragmente zu kennen
	rec, err := n.readRecordAt(off + mftLCN*n.cluster)
	if err != nil {
		return nil, fmt.Errorf("$MFT lesen: %v", err)
	}
	for _, a := range attrs(rec) {
		if a.typ == 0x80 && a.nonRes && a.name == "" {
			n.mftRuns = n.validRuns(a.runs)
			n.records = a.realSize / n.recSize
			n.initRecords = a.initSize / n.recSize
		}
	}
	if len(n.mftRuns) == 0 {
		return nil, fmt.Errorf("$MFT ohne Datenattribut")
	}
	var mftBytes int64
	for _, r := range n.mftRuns {
		mftBytes += r.Length * n.cluster
	}
	if lim := mftBytes / n.recSize; n.records > lim || n.records < 0 {
		n.records = lim
	}
	if n.initRecords > n.records || n.initRecords <= 0 {
		n.initRecords = n.records
	}
	return n, nil
}

type writerFunc struct{ f func([]byte) }

func (w *writerFunc) Write(p []byte) (int, error) { w.f(p); return len(p), nil }

func (n *NTFS) applyFixup(b []byte) error { return ntfsFixup(b, "FILE") }

func ntfsFixup(b []byte, magic string) error {
	if string(b[0:4]) != magic {
		return fmt.Errorf("keine %s-Signatur", magic)
	}
	uo := int(le16(b, 4))
	uc := int(le16(b, 6))
	if uo+2*uc > len(b) || uc == 0 {
		return fmt.Errorf("Fixup ungültig")
	}
	usn := b[uo : uo+2]
	for i := 1; i < uc; i++ {
		end := i*512 - 2
		if end+2 > len(b) {
			break
		}
		if b[end] != usn[0] || b[end+1] != usn[1] {
			return fmt.Errorf("Fixup-Fehler (beschädigter Datensatz)")
		}
		b[end], b[end+1] = b[uo+2*i], b[uo+2*i+1]
	}
	return nil
}

func (n *NTFS) readRecordAt(off int64) ([]byte, error) {
	b := read(n.r, off, int(n.recSize))
	if int64(len(b)) < n.recSize {
		return nil, fmt.Errorf("kurzer Lesevorgang")
	}
	return b, n.applyFixup(b)
}

// recordOffset liefert die Byte-Position eines MFT-Datensatzes.
func (n *NTFS) recordOffset(idx int64) (int64, bool) {
	pos := idx * n.recSize
	var vcnBytes int64
	for _, r := range n.mftRuns {
		l := r.Length * n.cluster
		if pos < vcnBytes+l {
			if r.LCN < 0 {
				return 0, false
			}
			return n.off + r.LCN*n.cluster + (pos - vcnBytes), true
		}
		vcnBytes += l
	}
	return 0, false
}

func (n *NTFS) record(idx int64) ([]byte, error) {
	off, ok := n.recordOffset(idx)
	if !ok {
		return nil, fmt.Errorf("Datensatz %d außerhalb der MFT", idx)
	}
	return n.readRecordAt(off)
}

type attr struct {
	typ      uint32
	name     string
	nonRes   bool
	flags    uint16
	value    []byte
	runs     []Run
	realSize int64
	initSize int64 // so weit ist die Datei beschrieben, dahinter gelten Nullen
	startVCN int64
	compUnit int // log2 der Kompressionseinheit in Clustern (nicht resident)
}

// ntfsCompressed markiert eine NTFS-komprimierte Datei (FileEntry.extra).
type ntfsCompressed struct{ unitClusters int64 }

func attrs(rec []byte) []attr {
	var out []attr
	p := int(le16(rec, 20))
	for p+16 <= len(rec) {
		t := le32(rec, p)
		if t == 0xFFFFFFFF || t == 0 {
			break
		}
		l64 := int64(le32(rec, p+4))
		if l64 < 16 || int64(p)+l64 > int64(len(rec)) {
			break
		}
		l := int(l64)
		a := attr{typ: t, nonRes: rec[p+8] != 0, flags: le16(rec, p+12)}
		if nl := int(rec[p+9]); nl > 0 {
			no := int(le16(rec, p+10))
			if p+no+2*nl <= len(rec) {
				a.name = UTF16(rec[p+no : p+no+2*nl])
			}
		}
		if !a.nonRes {
			if l < 24 {
				break
			}
			vl := int64(le32(rec, p+16))
			vo := int64(le16(rec, p+20))
			if vo+vl <= l64 {
				a.value = rec[p+int(vo) : p+int(vo+vl)]
			}
			a.realSize = int64(len(a.value))
		} else if l >= 64 {
			a.startVCN = int64(le64(rec, p+16))
			a.compUnit = int(le16(rec, p+34))
			ro := int(le16(rec, p+32))
			a.realSize = int64(le64(rec, p+48))
			if a.realSize < 0 {
				a.realSize = 0
			}
			a.initSize = int64(le64(rec, p+56))
			if ro < l {
				a.runs = decodeRuns(rec[p+ro : p+l])
			}
		}
		out = append(out, a)
		p += l
	}
	return out
}

func decodeRuns(b []byte) []Run {
	var out []Run
	var lcn int64
	for i := 0; i < len(b) && b[i] != 0; {
		h := b[i]
		ls, os_ := int(h&0xf), int(h>>4)
		i++
		if i+ls+os_ > len(b) || ls == 0 || ls > 8 || os_ > 8 {
			break
		}
		var length int64
		for k := ls - 1; k >= 0; k-- {
			length = length<<8 | int64(b[i+k])
		}
		i += ls
		if length <= 0 || length > 1<<40 {
			break
		}
		if os_ == 0 {
			out = append(out, Run{LCN: -1, Length: length})
			continue
		}
		var delta int64
		for k := os_ - 1; k >= 0; k-- {
			delta = delta<<8 | int64(b[i+k])
		}
		if b[i+os_-1]&0x80 != 0 { // Vorzeichen erweitern
			delta -= 1 << (8 * uint(os_))
		}
		i += os_
		lcn += delta
		out = append(out, Run{LCN: lcn, Length: length})
	}
	return out
}

// validRuns verwirft Runs außerhalb des Volumes (beschädigte Metadaten).
func (n *NTFS) validRuns(runs []Run) []Run {
	out := make([]Run, 0, len(runs))
	for _, r := range runs {
		if r.Length <= 0 || r.Length > n.totalClust+1 {
			break
		}
		if r.LCN >= 0 && r.LCN+r.Length > n.totalClust+1 {
			break
		}
		out = append(out, r)
		if len(out) > 1<<16 {
			break
		}
	}
	return out
}

func (n *NTFS) readAttr(a *attr, w io.Writer, size int64) error {
	if !a.nonRes {
		v := a.value
		if int64(len(v)) > size {
			v = v[:size]
		}
		_, err := w.Write(v)
		return err
	}
	return n.readRuns(a.runs, w, size, 0)
}

func (n *NTFS) readRuns(runs []Run, w io.Writer, size, tail int64) error {
	c := newContent(w, size)
	c.valid -= tail
	for _, r := range runs {
		var err error
		if r.LCN < 0 {
			err = c.zero(r.Length * n.cluster)
		} else {
			err = c.copy(n.r, n.off+r.LCN*n.cluster, r.Length*n.cluster)
		}
		if err != nil {
			return err
		}
	}
	return c.finish(false)
}

func (n *NTFS) clusterUsed(lcn int64) (bool, bool) {
	if n.bitmap == nil || lcn < 0 || lcn/8 >= int64(len(n.bitmap)) {
		return false, false
	}
	return n.bitmap[lcn/8]&(1<<(uint(lcn)%8)) != 0, true
}

// Kind liefert "NTFS".
func (n *NTFS) Kind() string { return "NTFS" }

// Recover schreibt den Dateiinhalt.
func (n *NTFS) Recover(f *FileEntry, w io.Writer) error {
	if f.Size < 0 || f.Size > (n.totalClust+1)*n.cluster {
		return fmt.Errorf("unplausible Dateigröße %d (beschädigter Eintrag)", f.Size)
	}
	if f.Resident != nil {
		v := f.Resident
		if int64(len(v)) > f.Size {
			v = v[:f.Size]
		}
		_, err := w.Write(v)
		return err
	}
	if c, ok := f.extra.(ntfsCompressed); ok {
		return n.readCompressed(n.validRuns(f.Runs), c.unitClusters, w, f.Size, f.tail)
	}
	return n.readRuns(n.validRuns(f.Runs), w, f.Size, f.tail)
}

type ntfsNode struct {
	name    string
	parent  uint64
	pseq    uint16
	seq     uint16
	inUse   bool
	dir     bool
	hasName bool
}

// List liest alle Datensätze und liefert Dateien (deletedOnly: nur gelöschte).
func (n *NTFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	return n.list(context.Background(), deletedOnly, true, progress)
}

// ListExisting liefert vorhandene Einträge für die Untersuchung eines Abbilds.
func (n *NTFS) ListExisting(ctx context.Context) ([]*FileEntry, error) {
	return n.list(ctx, false, false, nil)
}

// ntfsPart ist ein Teil des $DATA-Attributs aus einem Erweiterungsdatensatz.
type ntfsPart struct {
	runs     []Run
	vcn      int64
	size     int64 // nur im ersten Teil (VCN 0) gültig, wie init
	init     int64
	flags    uint16
	compUnit int
}

// addParts fügt Erweiterungsdatensätze an. Bei stark fragmentierten Dateien (Attributliste) kann auch der erste Teil des
// $DATA-Attributs (VCN 0, mit der Dateigröße) in einem Erweiterungsdatensatz liegen.
func (f *FileEntry) addParts(xs []ntfsPart) {
	sort.Slice(xs, func(a, b int) bool { return xs[a].vcn < xs[b].vcn })
	hasFirst := len(f.Runs) > 0
	for _, x := range xs {
		switch {
		case x.vcn == 0 && !hasFirst:
			f.Runs = append([]Run(nil), x.runs...)
			f.Size = x.size
			f.setInit(x.init)
			f.ntfsDataKnown = true
			hasFirst = true
			if x.flags&0x0001 != 0 && x.compUnit > 0 && x.compUnit < 16 {
				f.extra = ntfsCompressed{int64(1) << uint(x.compUnit)}
				f.Note = "NTFS-komprimiert, stark fragmentiert"
			}
		case x.vcn > 0:
			f.Runs = append(f.Runs, x.runs...)
		}
	}
}

func (n *NTFS) list(ctx context.Context, deletedOnly, includeDeleted bool, progress func(done, total int64)) ([]*FileEntry, error) {
	hint := n.records
	if hint > 1<<20 {
		hint = 1 << 20
	}
	nodes := make(map[uint64]*ntfsNode, hint)
	extData := map[uint64][]ntfsPart{}
	var files []*FileEntry
	for idx := int64(0); idx < n.records; idx++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if progress != nil && idx%4096 == 0 {
			progress(idx, n.records)
		}
		rec, err := n.record(idx)
		if err != nil {
			continue
		}
		flags := le16(rec, 22)
		inUse := flags&1 != 0
		isDir := flags&2 != 0
		seq := le16(rec, 16)
		base := le64(rec, 32) & 0xFFFFFFFFFFFF
		as := attrs(rec)
		if base != 0 {
			for _, a := range as {
				if a.typ == 0x80 && a.name == "" && a.nonRes {
					extData[base] = append(extData[base], ntfsPart{a.runs, a.startVCN, a.realSize, a.initSize, a.flags, a.compUnit})
				}
			}
			continue
		}
		node, fe, dataAttr := ntfsRecord(as, inUse, isDir, seq)
		nodes[uint64(idx)] = node
		if !node.hasName || idx < 16 {
			continue
		}
		if deletedOnly && inUse || !includeDeleted && !inUse {
			continue
		}
		fe.ID, fe.Name, fe.fs = uint64(idx), node.name, n
		fe.setNTFSData(dataAttr)
		files = append(files, fe)
	}
	for _, f := range files {
		if xs, ok := extData[f.ID]; ok && f.Resident == nil {
			f.addParts(xs)
		}
	}
	paths := ntfsPaths{nodes: nodes, cache: map[uint64]string{}}
	n.dirPath = func(id uint64) string {
		if p, ok := paths.of(id, 0); ok {
			return p
		}
		return "/$Verwaist"
	}
	for _, f := range files {
		nd := nodes[f.ID]
		pp, ok := paths.of(nd.parent, 0)
		if pn, exists := nodes[nd.parent]; ok && exists && pn.seq != nd.pseq && nd.parent != 5 {
			ok = false // Elternordner wurde inzwischen wiederverwendet
		}
		if !ok {
			pp = "/$Verwaist"
		}
		f.Path = pp + "/" + f.Name
		f.Chance = n.chance(f)
	}
	if progress != nil {
		progress(n.records, n.records)
	}
	return files, nil
}

// ntfsRecord liest Name, Zeiten und Datenattribut eines Datensatzes.
func ntfsRecord(as []attr, inUse, dir bool, seq uint16) (node *ntfsNode, fe *FileEntry, data *attr) {
	node = &ntfsNode{inUse: inUse, dir: dir, seq: seq}
	fe = &FileEntry{Dir: dir, Deleted: !inUse}
	bestNS := -1
	for i := range as {
		a := &as[i]
		switch a.typ {
		case 0x10:
			if len(a.value) >= 32 {
				fe.Created, fe.Modified = filetime(le64(a.value, 0)), filetime(le64(a.value, 8))
				fe.Changed, fe.Accessed = filetime(le64(a.value, 16)), filetime(le64(a.value, 24))
			} else if len(a.value) >= 16 {
				fe.Modified = filetime(le64(a.value, 8))
			}
		case 0x30:
			v := a.value
			if len(v) < 66 {
				continue
			}
			ns := int(v[65])
			// Win32 (1) oder Win32&DOS (3) bevorzugen, DOS-8.3 (2) vermeiden
			rank := map[int]int{3: 4, 1: 3, 0: 2, 2: 1}[ns]
			if rank > bestNS {
				nl := int(v[64])
				if 66+2*nl <= len(v) {
					node.name = UTF16(v[66 : 66+2*nl])
					pref := le64(v, 0)
					node.parent = pref & 0xFFFFFFFFFFFF
					node.pseq = uint16(pref >> 48)
					node.hasName = true
					bestNS = rank
				}
			}
		case 0x80:
			if a.name == "" {
				data = a
				if a.flags&0x0001 != 0 {
					fe.Note = "NTFS-komprimiert"
				}
				if a.flags&0x4000 != 0 {
					fe.Note = "EFS-verschlüsselt"
				}
			}
		case 0x20:
			if fe.Note == "" {
				fe.Note = "Attributliste (stark fragmentiert)"
			}
		}
	}
	return node, fe, data
}

func (fe *FileEntry) setNTFSData(data *attr) {
	if data == nil {
		return
	}
	fe.ntfsDataKnown = true
	fe.Size = data.realSize
	if data.nonRes {
		fe.Runs = data.runs
		fe.setInit(data.initSize)
		if data.flags&0x0001 != 0 && data.compUnit > 0 && data.compUnit < 16 {
			fe.extra = ntfsCompressed{int64(1) << uint(data.compUnit)}
		}
	} else {
		fe.Resident = append([]byte(nil), data.value...)
	}
}

// ntfsPaths setzt Ordnerpfade aus den Verweisen auf den Elternordner zusammen.
type ntfsPaths struct {
	nodes map[uint64]*ntfsNode
	cache map[uint64]string
}

// of liefert den Pfad eines Ordners; false: Die Kette bis zur Wurzel ist unterbrochen.
func (p ntfsPaths) of(id uint64, depth int) (string, bool) {
	if id == 5 {
		return "", true
	}
	if s, ok := p.cache[id]; ok {
		return s, true
	}
	nd, ok := p.nodes[id]
	if !ok || depth > 64 || !nd.hasName {
		return "", false
	}
	pp, ok := p.of(nd.parent, depth+1)
	if !ok {
		return "", false
	}
	s := pp + "/" + nd.name
	p.cache[id] = s
	return s, true
}

func (n *NTFS) chance(f *FileEntry) string {
	if !f.Deleted {
		return "vorhanden"
	}
	if f.Resident != nil {
		return "gut (im MFT-Eintrag gespeichert)"
	}
	if len(f.Runs) == 0 {
		if f.Size == 0 {
			return "gut (leer)"
		}
		return "unbekannt"
	}
	var total, used int64
	known := false
	for _, r := range f.Runs {
		if r.LCN < 0 {
			continue
		}
		step := r.Length/64 + 1
		for c := r.LCN; c < r.LCN+r.Length; c += step {
			u, k := n.clusterUsed(c)
			if k {
				known = true
				total++
				if u {
					used++
				}
			}
		}
	}
	switch {
	case !known:
		return "unbekannt"
	case used == 0:
		return "gut"
	case used == total:
		return "überschrieben"
	}
	return "teilweise überschrieben"
}
