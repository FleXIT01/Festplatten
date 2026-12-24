package resize

import (
	"encoding/binary"
	"fmt"
	"sort"
)

// fatPlan bringt die Cluster eines Volumes in die neue Lage L: place legt nur fest, wohin jeder Cluster kommt,
// die übrigen Methoden schreiben – in der Reihenfolge, die FATResize vorgibt.
type fatPlan struct {
	v      *fatVol
	t      *ftree
	L      fatLayout
	k      uint32 // ein Cluster, der liegen bleibt, bekommt die Nummer c−k
	newMax uint32 // höchste Clusternummer danach
	taken  []bool // neue Nummern, die schon ein Umzugsziel sind
	next   uint32
	moves  []fatMove
}

type fatMove struct{ from, to uint32 }

func newFATPlan(v *fatVol, t *ftree, L fatLayout) *fatPlan {
	return &fatPlan{v: v, t: t, L: L, k: uint32(L.k), newMax: L.count + 1, taken: make([]bool, int64(L.count)+2), next: 2}
}

// freeSlot: Liegt unter der neuen Nummer n derzeit nichts?
func (p *fatPlan) freeSlot(n uint32) bool {
	c := n + p.k
	if c < 2 || c > p.v.count+1 {
		return true
	}
	return p.t.owner[c] < 0 && p.v.fat[c] != p.v.bad()
}

// keeps liefert die neue Nummer eines Clusters, der liegen bleiben kann.
func (p *fatPlan) keeps(c uint32) (uint32, bool) {
	n := int64(c) - int64(p.k)
	return uint32(n), n >= 2 && n <= int64(p.newMax)
}

// off ist die Lage eines Clusters nach dem Umbau.
func (p *fatPlan) off(n uint32) int64 { return p.v.base + p.L.heap*p.v.bps + int64(n-2)*p.v.csz }

// alloc liefert den nächsten freien Cluster.
func (p *fatPlan) alloc() (uint32, error) {
	for ; p.next <= p.newMax; p.next++ {
		if p.freeSlot(p.next) && !p.taken[p.next] {
			n := p.next
			p.taken[n] = true
			p.next++
			return n, nil
		}
	}
	return 0, fmt.Errorf("nicht genug freier Platz im Dateisystem für die neue Größe")
}

// findRun liefert n freie Cluster am Stück (exFAT-Bitmap und Großbuchstabentabelle liest Linux am Stück).
func (p *fatPlan) findRun(n int) (uint32, error) {
	run := 0
	for c := uint32(2); c <= p.newMax; c++ {
		if !p.freeSlot(c) || p.taken[c] {
			run = 0
			continue
		}
		run++
		if run == n {
			start := c - uint32(n) + 1
			for x := start; x <= c; x++ {
				p.taken[x] = true
			}
			return start, nil
		}
	}
	return 0, fmt.Errorf("kein zusammenhängender freier Bereich von %d Clustern für die exFAT-Verwaltungsdaten", n)
}

// bitmapClusters ist die Clusterzahl der exFAT-Bitmap in der neuen Lage.
func (p *fatPlan) bitmapClusters() int64 {
	return ((int64(p.L.count)+7)/8 + p.v.csz - 1) / p.v.csz
}

// place legt für jeden Cluster die neue Nummer fest und sammelt die Umzüge.
func (p *fatPlan) place() error {
	if p.v.exfat() {
		p.trimBitmap()
		if err := p.placeExFATSystem(); err != nil {
			return err
		}
	}
	for _, o := range p.t.objs {
		if o.nchain != nil {
			continue
		}
		o.nchain = make([]uint32, len(o.chain))
		for i, c := range o.chain {
			n, ok := p.keeps(c)
			if !ok {
				var err error
				if n, err = p.alloc(); err != nil {
					return err
				}
				p.moves = append(p.moves, fatMove{c, n})
			}
			o.nchain[i] = n
		}
	}
	return nil
}

// trimBitmap passt die Länge der exFAT-Bitmap an und gibt Cluster frei, die sie nicht mehr braucht.
func (p *fatPlan) trimBitmap() {
	o, n := p.t.objs[p.t.bitmap], p.bitmapClusters()
	if int64(len(o.chain)) > n {
		for _, c := range o.chain[n:] {
			p.t.owner[c] = -1
		}
		o.chain = o.chain[:n]
	}
	o.size = (int64(p.L.count) + 7) / 8
}

// placeExFATSystem hält Bitmap und Großbuchstabentabelle zusammenhängend.
func (p *fatPlan) placeExFATSystem() error {
	for _, s := range p.t.sites {
		if s.kind != siteExPrimary || s.obj < 0 || p.t.objs[s.obj].nchain != nil {
			continue
		}
		o := p.t.objs[s.obj]
		want := len(o.chain)
		if s.obj == p.t.bitmap {
			want = int(p.bitmapClusters())
		}
		keep := len(o.chain) >= want
		for i := 0; keep && i < want; i++ {
			_, ok := p.keeps(o.chain[i])
			keep = ok && (i == 0 || o.chain[i] == o.chain[i-1]+1)
		}
		if keep {
			o.nchain = make([]uint32, want)
			for i := range o.nchain {
				o.nchain[i] = o.chain[i] - p.k
			}
			continue
		}
		start, err := p.findRun(want)
		if err != nil {
			return err
		}
		o.nchain = make([]uint32, want)
		for i := range o.nchain {
			o.nchain[i] = start + uint32(i)
			if i < len(o.chain) && s.obj != p.t.bitmap { // die Bitmap schreibt writeBitmap neu
				p.moves = append(p.moves, fatMove{o.chain[i], o.nchain[i]})
			}
		}
	}
	return nil
}

// moveData kopiert die umziehenden Cluster, zusammenhängende Läufe in einem Stück. Die Ziele sind frei, die Quelle
// bleibt unverändert.
func (p *fatPlan) moveData() error {
	v, moves := p.v, p.moves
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
		if err := v.io.write(p.off(moves[i].to), buf); err != nil {
			return err
		}
		i = j
	}
	return nil
}

// dirPos ist die Lage eines Verzeichniseintrags nach dem Umsetzen.
func (p *fatPlan) dirPos(dir int, off int64) int64 {
	v := p.v
	if dir < 0 {
		return v.base + (v.fatStart+v.nfats*v.fatLen)*v.bps + off
	}
	return p.off(p.t.objs[dir].nchain[off/v.csz]) + off%v.csz
}

// writeEntries trägt die neuen Clusternummern in die Verzeichnisse ein.
func (p *fatPlan) writeEntries() error {
	sets := map[[2]int64]fsite{} // geänderte exFAT-Eintragsgruppen
	for _, s := range p.t.sites {
		if err := p.patchEntry(s); err != nil {
			return err
		}
		if s.kind == siteExStream {
			sets[[2]int64{int64(s.dir), s.setStart}] = s
		}
	}
	for _, s := range sets {
		if err := p.patchSetChecksum(s); err != nil {
			return err
		}
	}
	return p.v.io.flush()
}

func (p *fatPlan) patchEntry(s fsite) error {
	pos := p.dirPos(s.dir, s.off)
	e, err := p.v.io.read(pos, 32)
	if err != nil {
		return err
	}
	var first uint32
	if s.obj >= 0 {
		first = p.t.objs[s.obj].nchain[0]
	}
	switch s.kind {
	case siteFATEntry:
		if s.obj < 0 {
			return nil
		}
		binary.LittleEndian.PutUint16(e[26:], uint16(first))
		if p.v.kind == "FAT32" {
			binary.LittleEndian.PutUint16(e[20:], uint16(first>>16))
		}
	case siteExPrimary:
		binary.LittleEndian.PutUint32(e[20:], first)
		if s.obj == p.t.bitmap {
			binary.LittleEndian.PutUint64(e[24:], uint64(p.t.objs[s.obj].size))
		}
	case siteExStream:
		o := p.t.objs[s.obj]
		binary.LittleEndian.PutUint32(e[20:], first)
		if !contiguous(o.nchain) {
			o.contig = false
		}
		if o.contig {
			e[1] |= 2
		} else {
			e[1] &^= 2
		}
	}
	return p.v.io.patch(pos, e)
}

func contiguous(ch []uint32) bool {
	for i := 1; i < len(ch); i++ {
		if ch[i] != ch[i-1]+1 {
			return false
		}
	}
	return true
}

// patchSetChecksum rechnet die Prüfsumme einer exFAT-Eintragsgruppe neu.
func (p *fatPlan) patchSetChecksum(s fsite) error {
	set := make([]byte, 0, 32*s.setCount)
	for i := 0; i < s.setCount; i++ {
		e, err := p.v.io.read(p.dirPos(s.dir, s.setStart+int64(32*i)), 32)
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
	return p.v.io.patch(p.dirPos(s.dir, s.setStart)+2, cs[:])
}

// badKept ruft fn mit der neuen Nummer jedes als defekt gesperrten Clusters auf, der in der neuen Lage noch vorkommt.
func (p *fatPlan) badKept(fn func(c, n uint32)) {
	for c := uint32(2); c <= p.v.count+1; c++ {
		if p.v.fat[c] == p.v.bad() {
			if n, ok := p.keeps(c); ok {
				fn(c, n)
			}
		}
	}
}

// writeBitmap schreibt die exFAT-Belegungsbitmap neu.
func (p *fatPlan) writeBitmap() error {
	v, t := p.v, p.t
	if !v.exfat() {
		return nil
	}
	chain := t.objs[t.bitmap].nchain
	bm := make([]byte, int64(len(chain))*v.csz)
	set := func(n uint32) { bm[(n-2)/8] |= 1 << ((n - 2) % 8) }
	for _, o := range t.objs {
		for _, n := range o.nchain {
			set(n)
		}
	}
	p.badKept(func(c, n uint32) { // gesperrte (defekte) Cluster bleiben belegt
		if t.owner[c] < 0 {
			set(n)
		}
	})
	for i, n := range chain {
		if err := v.io.write(p.off(n), bm[int64(i)*v.csz:int64(i+1)*v.csz]); err != nil {
			return err
		}
	}
	return nil
}

// writeFAT schreibt alle Kopien der FAT neu.
func (p *fatPlan) writeFAT() error {
	v := p.v
	ents := p.L.fatLen * v.bps / v.entSize()
	nf := make([]uint32, ents)
	nf[0], nf[1] = v.fat01[0], v.fat01[1]
	p.badKept(func(_, n uint32) { nf[n] = v.bad() })
	for _, o := range p.t.objs {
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
		if err := v.io.write(v.base+(v.fatStart+i*p.L.fatLen)*v.bps, raw); err != nil {
			return err
		}
	}
	return nil
}
