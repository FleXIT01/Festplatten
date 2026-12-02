package fsx

import (
	"fmt"
	"io"
	"time"
	"unicode/utf16"
)

// HFS ist ein geöffnetes HFS+/HFSX-Volume.
type HFS struct {
	r        ReaderAt
	off      int64
	bs       int64
	total    uint32
	catalog  []Run // Byte-Offsets/Längen in Bytes
	extents  []Run
	alloc    []byte
	nodeSize int
	journal  [2]int64 // Offset, Länge
	nextID   uint32
	overflow map[uint32][]hfsExtRec // Datei-ID → weitere Extents (Daten-Fork)
}

// hfsExtRec ist ein Datensatz des Extents-Overflow-Baums.
type hfsExtRec struct {
	start   uint32 // erster Dateiblock, den der Datensatz beschreibt
	extents [][2]uint32
	live    bool
}

type hfsFork struct {
	size    int64
	extents [][2]uint32
}

func parseFork(b []byte) hfsFork {
	f := hfsFork{size: int64(be64(b, 0))}
	for i := 0; i < 8; i++ {
		st, cnt := be32(b, 16+8*i), be32(b, 20+8*i)
		if cnt == 0 {
			break
		}
		f.extents = append(f.extents, [2]uint32{st, cnt})
	}
	return f
}

func (h *HFS) forkRuns(f hfsFork) []Run {
	var out []Run
	for _, e := range f.extents {
		if uint64(e[0])+uint64(e[1]) > uint64(h.total) {
			break
		}
		out = append(out, Run{LCN: h.off + int64(e[0])*h.bs, Length: int64(e[1]) * h.bs})
	}
	return out
}

func (h *HFS) readRunsBytes(runs []Run, max int64) []byte {
	var out []byte
	for _, r := range runs {
		n := r.Length
		if max > 0 && int64(len(out))+n > max {
			n = max - int64(len(out))
		}
		if n <= 0 || n > 512<<20 {
			break
		}
		out = append(out, read(h.r, r.LCN, int(n))...)
	}
	return out
}

// OpenHFS öffnet HFS+ ab off (Partitionsbeginn).
func OpenHFS(r ReaderAt, off int64) (*HFS, error) {
	vh := read(r, off+1024, 512)
	if len(vh) < 512 || (string(vh[:2]) != "H+" && string(vh[:2]) != "HX") {
		return nil, fmt.Errorf("kein HFS+-Volume-Header")
	}
	h := &HFS{r: r, off: off, bs: int64(be32(vh, 40)), total: be32(vh, 44), nextID: be32(vh, 64)}
	if h.bs < 512 || h.bs > 1<<20 || h.total == 0 {
		return nil, fmt.Errorf("unplausible HFS+-Parameter")
	}
	h.catalog = h.forkRuns(parseFork(vh[0x110:]))
	h.extents = h.forkRuns(parseFork(vh[0xC0:]))
	af := parseFork(vh[0x70:])
	h.alloc = h.readRunsBytes(h.forkRuns(af), af.size)
	if be32(vh, 4)&(1<<13) != 0 { // journaled
		jib := read(r, off+int64(be32(vh, 12))*h.bs, 64)
		if len(jib) >= 52 {
			h.journal = [2]int64{int64(be64(jib, 36)), int64(be64(jib, 44))}
		}
	}
	if len(h.catalog) == 0 {
		return nil, fmt.Errorf("Katalogdatei fehlt")
	}
	hdr := read(r, h.catalog[0].LCN, 512)
	if len(hdr) < 34 { // Katalog liegt hinter dem Ende (abgeschnittenes Image, Lesefehler)
		return nil, fmt.Errorf("Katalogdatei nicht lesbar (Datenträger abgeschnitten?)")
	}
	h.nodeSize = int(be16(hdr, 14+18))
	if h.nodeSize < 512 || h.nodeSize > 65536 {
		return nil, fmt.Errorf("unplausible Katalog-Knotengröße")
	}
	h.overflow = h.readOverflow()
	return h, nil
}

// readOverflow liest den Extents-Overflow-Baum (Dateien mit mehr als 8 Fragmenten),
// einschließlich Spuren gelöschter Datensätze im Freiraum der Knoten.
func (h *HFS) readOverflow() map[uint32][]hfsExtRec {
	out := map[uint32][]hfsExtRec{}
	if len(h.extents) == 0 {
		return out
	}
	var total int64
	for _, r := range h.extents {
		total += r.Length
	}
	if total > 256<<20 {
		total = 256 << 20
	}
	data := h.readRunsBytes(h.extents, total)
	if len(data) < 512 {
		return out
	}
	ns := int(be16(data, 14+18))
	if ns < 512 || ns > 65536 || ns > len(data) {
		return out
	}
	return parseOverflowNodes(data, ns)
}

func parseOverflowNodes(data []byte, ns int) map[uint32][]hfsExtRec {
	out := map[uint32][]hfsExtRec{}
	seen := map[[2]uint32]bool{}
	add := func(n []byte, p int, live bool) bool {
		if p+12+64 > len(n) || be16(n, p) != 10 || n[p+2] != 0 { // nur Daten-Fork
			return false
		}
		id, start := be32(n, p+4), be32(n, p+8)
		var ex [][2]uint32
		for i := 0; i < 8; i++ {
			st, cnt := be32(n, p+12+8*i), be32(n, p+16+8*i)
			if cnt == 0 {
				break
			}
			ex = append(ex, [2]uint32{st, cnt})
		}
		if id < 16 || len(ex) == 0 {
			return false
		}
		k := [2]uint32{id, start}
		if seen[k] {
			return true
		}
		seen[k] = true
		out[id] = append(out[id], hfsExtRec{start: start, extents: ex, live: live})
		return true
	}
	for i := 1; (i+1)*ns <= len(data); i++ {
		n := data[i*ns : (i+1)*ns]
		if int8(n[8]) != -1 { // nur Blattknoten
			continue
		}
		cnt := int(be16(n, 10))
		if cnt > ns/2 {
			continue
		}
		for j := 0; j < cnt; j++ {
			add(n, int(be16(n, ns-2*(j+1))), true)
		}
		// Freiraum hinter den gültigen Datensätzen: gelöschte Einträge
		if fs := int(be16(n, ns-2*(cnt+1))); fs > 14 && fs < ns {
			for p := fs; p+76 <= ns-2*(cnt+1); p += 2 {
				if add(n, p, false) {
					p += 74
				}
			}
		}
	}
	for id := range out {
		l := out[id]
		sortExtRecs(l)
		out[id] = l
	}
	return out
}

func sortExtRecs(l []hfsExtRec) {
	for i := 1; i < len(l); i++ {
		for j := i; j > 0 && l[j].start < l[j-1].start; j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
}

// Kind liefert "HFS+".
func (h *HFS) Kind() string { return "HFS+" }

func hfsTime(v uint32) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(int64(v)-2082844800, 0)
}

func (h *HFS) blockUsed(b uint32) bool {
	i := int(b / 8)
	if i >= len(h.alloc) {
		return true
	}
	return h.alloc[i]&(0x80>>(b%8)) != 0
}

type hfsRec struct {
	parent, id uint32
	name       string
	typ        int16
	fork       hfsFork
	mtime      time.Time
	crtime     time.Time
	chtime     time.Time
	atime      time.Time
}

// parseRecord liest Schlüssel+Datensatz an Position p eines Knotens.
func (h *HFS) parseRecord(n []byte, p int) (*hfsRec, int) {
	if p+8 > len(n) {
		return nil, 0
	}
	kl := int(be16(n, p))
	if kl < 6 || kl > 516 || p+2+kl+2 > len(n) {
		return nil, 0
	}
	nl := int(be16(n, p+6))
	if 6+2*nl != kl {
		return nil, 0
	}
	u := make([]uint16, nl)
	for i := range u {
		u[i] = be16(n, p+8+2*i)
	}
	rec := &hfsRec{parent: be32(n, p+2), name: string(utf16.Decode(u))}
	d := p + 2 + kl
	rec.typ = int16(be16(n, d))
	switch rec.typ {
	case 1:
		if d+88 > len(n) {
			return nil, 0
		}
		rec.id = be32(n, d+8)
		rec.mtime = hfsTime(be32(n, d+16))
		return rec, d + 88 - p
	case 2:
		if d+248 > len(n) {
			return nil, 0
		}
		rec.id = be32(n, d+8)
		rec.crtime, rec.mtime = hfsTime(be32(n, d+12)), hfsTime(be32(n, d+16))
		rec.chtime, rec.atime = hfsTime(be32(n, d+20)), hfsTime(be32(n, d+24))
		rec.fork = parseFork(n[d+88:])
		if rec.fork.size < 0 || rec.fork.size > int64(h.total)*h.bs || rec.id < 16 || (h.nextID > 0 && rec.id > h.nextID+1000000) {
			return nil, 0
		}
		return rec, d + 248 - p
	}
	return nil, 0
}

// liveNodes liefert die Datensätze der verketteten Blattknoten.
func (h *HFS) catalogBytes() []byte {
	var total int64
	for _, r := range h.catalog {
		total += r.Length
	}
	if total > 1<<30 {
		total = 1 << 30
	}
	return h.readRunsBytes(h.catalog, total)
}

func (h *HFS) nodeRecords(n []byte) []*hfsRec {
	if len(n) < 14 || int8(n[8]) != -1 {
		return nil
	}
	cnt := int(be16(n, 10))
	var out []*hfsRec
	for i := 0; i < cnt && 2*i+2 <= len(n); i++ {
		o := int(be16(n, len(n)-2*(i+1)))
		if rec, _ := h.parseRecord(n, o); rec != nil {
			out = append(out, rec)
		}
	}
	return out
}

// staleRecords sucht Datensätze außerhalb der gültigen Bereiche (gelöschte Spuren).
func (h *HFS) staleRecords(n []byte, liveEnd int) []*hfsRec {
	var out []*hfsRec
	for p := liveEnd; p+8 < len(n)-2; p += 2 {
		if rec, l := h.parseRecord(n, p); rec != nil && rec.typ == 2 {
			out = append(out, rec)
			p += l - 2
		}
	}
	return out
}

// List liefert Dateien inkl. Spuren gelöschter Katalogeinträge.
func (h *HFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	cat := h.catalogBytes()
	ns := h.nodeSize
	nodes := len(cat) / ns
	live := map[uint32]*hfsRec{}
	folders := map[uint32]*hfsRec{}
	var stale []*hfsRec
	header := cat[:ns]
	first := be32(header, 14+10)
	// verkettete Blattknoten = aktueller Zustand
	inChain := map[int]bool{}
	for n, k := first, 0; n != 0 && int(n) < nodes && k < nodes; k++ {
		inChain[int(n)] = true
		node := cat[int(n)*ns : int(n+1)*ns]
		recs := h.nodeRecords(node)
		for _, r := range recs {
			if r.typ == 1 {
				folders[r.id] = r
			} else if r.typ == 2 {
				live[r.id] = r
			}
		}
		// Freiraum hinter dem letzten Datensatz
		cnt := int(be16(node, 10))
		freeStart := int(be16(node, ns-2*(cnt+1)))
		if freeStart > 14 && freeStart < ns {
			stale = append(stale, h.staleRecords(node, freeStart)...)
		}
		n = be32(node, 0)
	}
	// alte Knotenkopien: nicht verkettete Katalogknoten und Journal
	for i := 1; i < nodes; i++ {
		if inChain[i] {
			continue
		}
		node := cat[i*ns : (i+1)*ns]
		for _, r := range h.nodeRecords(node) {
			if r.typ == 1 && folders[r.id] == nil {
				folders[r.id] = r
			}
			if r.typ == 2 {
				stale = append(stale, r)
			}
		}
	}
	if h.journal[1] > 0 && h.journal[1] < 1<<30 {
		j := read(h.r, h.off+h.journal[0], int(h.journal[1]))
		for p := 0; p+ns <= len(j); p += 512 {
			node := j[p : p+ns]
			if int8(node[8]) == -1 && node[9] == 1 {
				for _, r := range h.nodeRecords(node) {
					if r.typ == 1 && folders[r.id] == nil {
						folders[r.id] = r
					}
					if r.typ == 2 {
						stale = append(stale, r)
					}
				}
			}
		}
	}
	pathOf := func(parent uint32) string {
		p := ""
		for k := 0; k < 64 && parent > 2; k++ {
			f := folders[parent]
			if f == nil {
				return "/$Verwaist" + p
			}
			p = "/" + f.name + p
			parent = f.parent
		}
		return p
	}
	var out []*FileEntry
	if !deletedOnly {
		for _, r := range live {
			out = append(out, h.entry(r, pathOf(r.parent), false))
		}
	}
	seen := map[uint32]bool{}
	for _, r := range stale {
		if live[r.id] != nil || seen[r.id] {
			continue
		}
		seen[r.id] = true
		out = append(out, h.entry(r, pathOf(r.parent), true))
	}
	if progress != nil {
		progress(1, 1)
	}
	return out, nil
}

func (h *HFS) entry(r *hfsRec, dir string, del bool) *FileEntry {
	fe := &FileEntry{ID: uint64(r.id), Name: r.name, Path: dir + "/" + r.name, Size: r.fork.size, Deleted: del, Modified: r.mtime, Accessed: r.atime, Changed: r.chtime, Created: r.crtime, fs: h}
	var have int64
	for _, e := range r.fork.extents {
		if uint64(e[0])+uint64(e[1]) > uint64(h.total) {
			break
		}
		fe.Runs = append(fe.Runs, Run{LCN: int64(e[0]), Length: int64(e[1])})
		have += int64(e[1])
	}
	// mehr als 8 Fragmente: Fortsetzung im Extents-Overflow-Baum
	for _, x := range h.overflow[r.id] {
		if have*h.bs >= fe.Size || int64(x.start) != have {
			continue
		}
		for _, e := range x.extents {
			if uint64(e[0])+uint64(e[1]) > uint64(h.total) {
				break
			}
			fe.Runs = append(fe.Runs, Run{LCN: int64(e[0]), Length: int64(e[1])})
			have += int64(e[1])
		}
	}
	if !del {
		fe.Chance = "vorhanden"
		return fe
	}
	used, total := 0, 0
	for _, e := range fe.Runs {
		for b := e.LCN; b < e.LCN+e.Length; b += e.Length/16 + 1 {
			total++
			if h.blockUsed(uint32(b)) {
				used++
			}
		}
	}
	var blocks int64
	for _, e := range fe.Runs {
		blocks += e.Length
	}
	switch {
	case blocks*h.bs < fe.Size:
		fe.Chance = "teilweise (Erweiterungs-Extents fehlen)"
	case total == 0 && fe.Size == 0:
		fe.Chance = "gut (leer)"
	case used == 0:
		fe.Chance = "gut"
	case used == total:
		fe.Chance = "überschrieben"
	default:
		fe.Chance = "teilweise überschrieben"
	}
	return fe
}

// Recover schreibt den Daten-Fork.
func (h *HFS) Recover(f *FileEntry, w io.Writer) error {
	if f.Size < 0 || f.Size > int64(h.total)*h.bs {
		return fmt.Errorf("unplausible Dateigröße")
	}
	remaining := f.Size
	buf := make([]byte, h.bs)
	for _, r := range f.Runs {
		for b := int64(0); b < r.Length && remaining > 0; b++ {
			k, _ := h.r.ReadAt(buf, h.off+(r.LCN+b)*h.bs)
			for i := k; i < len(buf); i++ {
				buf[i] = 0
			}
			n := h.bs
			if n > remaining {
				n = remaining
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			remaining -= n
		}
	}
	if remaining > 0 {
		w.Write(make([]byte, remaining))
	}
	return nil
}

func init() {
	o := func(r ReaderAt, off int64) (Lister, error) { return OpenHFS(r, off) }
	extraOpeners["HFS+"] = o
	extraOpeners["HFSX"] = o
}
