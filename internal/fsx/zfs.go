package fsx

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// ZFS liest einen ZFS-Pool (Einzelplatte, Spiegel, Stripe aus beidem) nur lesend:
// Vdev-Labels (nvlist), Uberblock-Ring, Blockzeiger (auch eingebettet und Gang-Blöcke),
// Prüfsummen (fletcher2/4, SHA-256, SHA-512/256), Kompression (lzjb, lz4, gzip, zle, zstd),
// DSL (Datasets, Snapshots), ZAP (micro/fat) und ZPL (znode bzw. System-Attribute).
// Gelöschte Dateien und frühere Versionen stammen aus Snapshots und älteren
// Transaktionsständen (Uberblocks), deren Blöcke per Prüfsumme bestätigt werden.
type ZFS struct {
	Pool     string
	PoolGUID uint64
	Version  uint64
	ashift   int
	tops     map[uint64][]ReaderAt // Top-Level-Vdev → Mitglieder (Spiegel)
	topType  map[uint64]string
	raidz    map[uint64]*zRaidz // RAID-Z-Vdevs mit ihren Kind-Platten
	nTops    uint64
	ubs      []zfsUber // gültig, neueste zuerst
	features []string
	Warnings []string

	mu    sync.Mutex
	cache map[string][]byte
	csize int
}

type zfsUber struct {
	txg, ts uint64
	bp      []byte
}

// ZFSMembers liefert weitere Geräte eines Pools (pool_guid) – von der Anwendung gesetzt.
var ZFSMembers func(poolGUID uint64) []ReaderAt

const (
	zfsLabelSize = 256 << 10
	zfsDataStart = 4 << 20 // 2 Labels + Bootbereich
	zfsUBMagic   = 0x00bab10c
)

var errZFSEncrypted = errors.New("ZFS: Daten sind verschlüsselt (native ZFS-Verschlüsselung) – Entschlüsseln wird nicht unterstützt")

// zfsReadLabel liefert die Label-nvlist (L0, sonst L1) eines Geräts.
func zfsReadLabel(r ReaderAt) (nvList, int64) {
	for _, lo := range []int64{0, zfsLabelSize} {
		b := read(r, lo+16<<10, 112<<10)
		if len(b) < 1024 || b[0] != 1 {
			continue
		}
		if l, err := parseNVList(b); err == nil {
			if _, ok := l.u64("pool_guid"); ok {
				return l, lo
			}
		}
	}
	return nil, -1
}

// zfsInfo erkennt ein ZFS-Label im Probe-Puffer (ab Offset 0 des Geräts).
func zfsInfo(b []byte) *Info {
	if len(b) < 0x4000+1024 || b[0x4000] != 1 || b[0x4002] != 0 || b[0x4003] != 0 {
		return nil
	}
	end := 0x20000
	if end > len(b) {
		end = len(b)
	}
	l, err := parseNVList(b[0x4000:end])
	if err != nil {
		return nil
	}
	guid, ok := l.u64("pool_guid")
	if !ok {
		return nil
	}
	inf := &Info{Type: "ZFS", Label: l.str("name"), UUID: fmt.Sprintf("%016X", guid)}
	vt := l.list("vdev_tree")
	if a, ok := vt.u64("ashift"); ok && a >= 9 && a <= 16 {
		inf.BlockSize = 1 << a
	}
	if a, ok := vt.u64("asize"); ok {
		inf.Size = int64(a)
	}
	v, _ := l.u64("version")
	typ := vt.str("type")
	inf.Note = fmt.Sprintf("ZFS-Pool, Version %d, Vdev %s", v, typ)
	if typ == "mirror" || typ == "raidz" || typ == "draid" {
		inf.Note += fmt.Sprintf(" (%d Mitglieder)", len(vt.lists("children")))
	}
	return inf
}

// OpenZFS öffnet den Pool, dessen Mitglied bei off beginnt.
func OpenZFS(r ReaderAt, off int64) (*ZFS, error) {
	dev := offReader{r, off}
	lab, _ := zfsReadLabel(dev)
	if lab == nil {
		return nil, errors.New("kein ZFS-Label gefunden")
	}
	z := &ZFS{Pool: lab.str("name"), tops: map[uint64][]ReaderAt{}, topType: map[uint64]string{}, raidz: map[uint64]*zRaidz{}, cache: map[string][]byte{}}
	z.PoolGUID, _ = lab.u64("pool_guid")
	z.Version, _ = lab.u64("version")
	z.nTops, _ = lab.u64("vdev_children")
	vt := lab.list("vdev_tree")
	if a, ok := vt.u64("ashift"); ok && a >= 9 && a <= 16 {
		z.ashift = int(a)
	} else {
		z.ashift = 9
	}
	if st, ok := lab.u64("state"); ok && st == 3 { // POOL_STATE_SPARE
		return nil, errors.New("ZFS: Gerät ist ein Hot-Spare ohne eigene Daten")
	}
	for f := range lab.list("features_for_read") {
		z.features = append(z.features, f)
	}
	sort.Strings(z.features)
	for _, f := range z.features {
		switch f {
		case "com.delphix:device_removal":
			z.Warnings = append(z.Warnings, errors.New("Pool hatte entfernte Vdevs (device_removal) – umgeleitete Blöcke können fehlen").Error())
		case "org.openzfs:raidz_expansion":
			z.Warnings = append(z.Warnings, errors.New("RAID-Z-Erweiterung aktiv – nicht unterstützt").Error())
		}
	}
	seen := map[uint64]bool{}
	add := func(m ReaderAt, l nvList) {
		g, _ := l.u64("guid")
		if seen[g] {
			return
		}
		seen[g] = true
		t := l.list("vdev_tree")
		id, _ := t.u64("id")
		z.tops[id] = append(z.tops[id], m)
		z.topType[id] = t.str("type")
		if t.str("type") == "raidz" {
			kids := t.lists("children")
			rz := z.raidz[id]
			if rz == nil {
				np, _ := t.u64("nparity")
				ash, ok := t.u64("ashift")
				if !ok || ash < 9 || ash > 16 {
					ash = 9
				}
				rz = &zRaidz{nparity: int(np), ashift: int(ash), cols: make([]ReaderAt, len(kids))}
				z.raidz[id] = rz
			}
			for i, k := range kids {
				if kg, _ := k.u64("guid"); kg == g && i < len(rz.cols) {
					rz.cols[i] = m
				}
			}
		}
	}
	add(dev, lab)
	if ZFSMembers != nil {
		for _, m := range ZFSMembers(z.PoolGUID) {
			if l, _ := zfsReadLabel(m); l != nil {
				if g, _ := l.u64("pool_guid"); g == z.PoolGUID {
					add(m, l)
				}
			}
		}
	}
	for id, t := range z.topType {
		if t == "draid" {
			return nil, fmt.Errorf("ZFS: Vdev %d ist %s – nur Einzelplatten, Spiegel, Stripes und RAID-Z werden gelesen", id, strings.ToUpper(t))
		}
	}
	for id, rz := range z.raidz {
		if rz.nparity < 1 || rz.nparity > 3 || len(rz.cols) <= rz.nparity {
			return nil, fmt.Errorf("ZFS: RAID-Z-Vdev %d mit unbekanntem Aufbau", id)
		}
		if n := rz.missing(); n > rz.nparity {
			z.Warnings = append(z.Warnings, fmt.Sprintf("RAID-Z%d (Vdev %d): %d von %d Platten fehlen – höchstens %d dürfen fehlen, weitere Mitglieder mit --member angeben", rz.nparity, id, n, len(rz.cols), rz.nparity))
		} else if n > 0 {
			z.Warnings = append(z.Warnings, fmt.Sprintf("RAID-Z%d (Vdev %d): %d von %d Platten fehlen – Daten werden aus der Parität wiederhergestellt", rz.nparity, id, n, len(rz.cols)))
		}
	}
	for id := uint64(0); id < z.nTops && id < 64; id++ {
		if len(z.tops[id]) == 0 {
			z.Warnings = append(z.Warnings, fmt.Errorf("Top-Level-Vdev %d fehlt (weiteres Mitglied mit --member angeben)", id).Error())
		}
	}
	// Uberblocks aller vorhandenen Mitglieder
	shift := z.ashift
	if shift < 10 {
		shift = 10
	}
	if shift > 13 {
		shift = 13
	}
	slot := 1 << shift
	byTxg := map[uint64]bool{}
	for _, devs := range z.tops {
		for _, d := range devs {
			for _, lo := range []int64{0, zfsLabelSize} {
				ring := read(d, lo+128<<10, 128<<10)
				for i := 0; i+slot <= len(ring); i += slot {
					u := ring[i : i+slot]
					if le64(u, 0) != zfsUBMagic {
						if be64(u, 0) == zfsUBMagic && len(z.ubs) == 0 {
							z.Warnings = append(z.Warnings, errors.New("Big-Endian-Pool (SPARC) – nicht unterstützt").Error())
						}
						continue
					}
					if !zfsEmbeddedOK(u, [4]uint64{uint64(lo) + 128<<10 + uint64(i), 0, 0, 0}) {
						continue
					}
					txg := le64(u, 16)
					if byTxg[txg] || txg == 0 {
						continue
					}
					byTxg[txg] = true
					z.ubs = append(z.ubs, zfsUber{txg: txg, ts: le64(u, 32), bp: append([]byte(nil), u[40:168]...)})
				}
			}
		}
	}
	if len(z.ubs) == 0 {
		return nil, errors.New("ZFS: kein gültiger Uberblock gefunden")
	}
	sort.Slice(z.ubs, func(i, j int) bool { return z.ubs[i].txg > z.ubs[j].txg })
	return z, nil
}

// Kind beschreibt das Dateisystem.
func (z *ZFS) Kind() string { return "ZFS-Pool „" + z.Pool + "“" }

// Txgs liefert die Transaktionsnummern der gültigen Uberblocks (neueste zuerst).
func (z *ZFS) Txgs() []uint64 {
	var out []uint64
	for _, u := range z.ubs {
		out = append(out, u.txg)
	}
	return out
}

// ---------- Blockzeiger ----------

type zbp []byte

func (b zbp) prop() uint64   { return le64(b, 48) }
func (b zbp) embedded() bool { return b.prop()>>39&1 == 1 }
func (b zbp) comp() int      { return int(b.prop() >> 32 & 0x7F) }
func (b zbp) cksum() int     { return int(b.prop() >> 40 & 0xFF) }
func (b zbp) typ() int       { return int(b.prop() >> 48 & 0xFF) }
func (b zbp) level() int     { return int(b.prop() >> 56 & 0x1F) }
func (b zbp) crypt() bool    { return b.prop()>>61&1 == 1 }
func (b zbp) birth() uint64  { return le64(b, 80) }
func (b zbp) physBirth() uint64 {
	if p := le64(b, 72); p != 0 {
		return p
	}
	return b.birth()
}
func (b zbp) lsize() int {
	if b.embedded() {
		return int(b.prop()&0x1FFFFFF) + 1
	}
	return (int(b.prop()&0xFFFF) + 1) << 9
}
func (b zbp) psize() int {
	if b.embedded() {
		return int(b.prop()>>25&0x7F) + 1
	}
	return (int(b.prop()>>16&0xFFFF) + 1) << 9
}
func (b zbp) hole() bool {
	return !b.embedded() && le64(b, 0) == 0 && le64(b, 8) == 0
}
func (b zbp) key() string {
	if b.embedded() {
		return string(b)
	}
	return string(b[0:16]) + string(b[80:88]) + string(b[96:128])
}

// encrypted: Nutzdaten einer verschlüsselten Datenmenge (Ebene 0, nicht Objset/ZIL).
func (b zbp) encrypted() bool {
	return b.crypt() && b.level() == 0 && b.typ() != 11
}

type zfsBlockErr struct{ msg string }

func (e *zfsBlockErr) Error() string { return e.msg }

// readBP liest, prüft und entpackt einen Block. ok=false: keine Kopie hatte eine
// passende Prüfsumme (data ist dann der beste Versuch, falls entpackbar).
func (z *ZFS) readBP(b zbp, size int) (data []byte, ok bool, err error) {
	if len(b) < 128 {
		return nil, false, errors.New("ZFS: Blockzeiger zu kurz")
	}
	if b.hole() {
		if l := b.lsize(); b.prop() != 0 && l > size {
			size = l
		}
		return make([]byte, size), true, nil
	}
	if b.embedded() {
		if b.prop()>>40&0xFF != 0 {
			return nil, false, errors.New("ZFS: unbekannter eingebetteter Blocktyp")
		}
		var payload []byte
		for w := 0; w < 16; w++ {
			if w == 6 || w == 10 {
				continue
			}
			payload = append(payload, b[w*8:w*8+8]...)
		}
		ps := b.psize()
		if ps > len(payload) {
			return nil, false, errors.New("ZFS: eingebetteter Block zu groß")
		}
		out, err := zfsDecompress(b.comp(), payload[:ps], b.lsize())
		return out, err == nil, err
	}
	if b.encrypted() {
		return nil, false, errZFSEncrypted
	}
	k := b.key()
	cacheable := b.level() > 0 || b.typ() != 19
	if cacheable {
		z.mu.Lock()
		c, hit := z.cache[k]
		z.mu.Unlock()
		if hit {
			return c, true, nil
		}
	}
	ps, ls := b.psize(), b.lsize()
	var fallback []byte
	var lastErr error
	try := func(raw []byte) bool {
		want := [4]uint64{le64(b, 96), le64(b, 104), le64(b, 112), le64(b, 120)}
		got, can := zfsChecksum(b.cksum(), raw)
		if can && got != want {
			if fallback == nil {
				fallback = raw
			}
			return false
		}
		out, e := zfsDecompress(b.comp(), raw, ls)
		if e != nil {
			lastErr = e
			return false
		}
		data = out
		return true
	}
	for d := 0; d < 3 && data == nil; d++ {
		w0, w1 := le64(b, d*16), le64(b, d*16+8)
		if w0 == 0 && w1 == 0 {
			continue
		}
		vdev := w0 >> 32
		off := int64(w1&(1<<63-1)) << 9
		if w1>>63 == 1 { // Gang-Block
			if raw := z.readGang(vdev, off, ps); raw != nil {
				try(raw)
			}
			continue
		}
		if rz := z.raidz[vdev]; rz != nil {
			if !rz.read(off, ps, try) && lastErr == nil {
				lastErr = errors.New("ZFS: RAID-Z-Block nicht lesbar")
			}
			continue
		}
		devs := z.tops[vdev]
		if len(devs) == 0 {
			lastErr = fmt.Errorf("ZFS: Top-Level-Vdev %d fehlt", vdev)
			continue
		}
		for _, dv := range devs {
			raw := make([]byte, ps)
			if n, _ := dv.ReadAt(raw, zfsDataStart+off); n != ps {
				lastErr = errors.New("ZFS: Lesefehler")
				continue
			}
			if try(raw) {
				break
			}
		}
	}
	if data == nil {
		if fallback != nil {
			if out, e := zfsDecompress(b.comp(), fallback, ls); e == nil {
				return out, false, nil
			}
			return make([]byte, ls), false, nil
		}
		if lastErr == nil {
			lastErr = errors.New("ZFS: Prüfsumme falsch")
		}
		return nil, false, lastErr
	}
	if cacheable && len(data) <= 256<<10 {
		z.mu.Lock()
		if z.csize > 96<<20 {
			z.cache, z.csize = map[string][]byte{}, 0
		}
		z.cache[k] = data
		z.csize += len(data)
		z.mu.Unlock()
	}
	return data, true, nil
}

// readGang setzt einen Gang-Block aus seinen (bis zu drei) Teilen zusammen.
func (z *ZFS) readGang(vdev uint64, off int64, psize int) []byte {
	if rz := z.raidz[vdev]; rz != nil {
		var h []byte
		rz.read(off, 512, func(b []byte) bool {
			if le64(b, 512-40) == 0x0210da7ab10c7a11 {
				h = b
				return true
			}
			return false
		})
		return z.gangParts(h, psize)
	}
	devs := z.tops[vdev]
	for _, dv := range devs {
		h := make([]byte, 512)
		if n, _ := dv.ReadAt(h, zfsDataStart+off); n != 512 || le64(h, 512-40) != 0x0210da7ab10c7a11 {
			continue
		}
		if out := z.gangParts(h, psize); out != nil {
			return out
		}
	}
	return nil
}

// gangParts liest die (bis zu drei) Teile, auf die ein Gang-Kopf zeigt.
func (z *ZFS) gangParts(h []byte, psize int) []byte {
	if len(h) < 512 {
		return nil
	}
	var out []byte
	for i := 0; i < 3; i++ {
		c := zbp(h[i*128 : i*128+128])
		if c.hole() {
			continue
		}
		d, ok, err := z.readBP(c, 0)
		if err != nil || !ok {
			return nil
		}
		out = append(out, d...)
	}
	if len(out) >= psize {
		return out[:psize]
	}
	return nil
}

// ---------- Dnodes und Objsets ----------

type zdnode []byte

func (d zdnode) typ() int       { return int(d[0]) }
func (d zdnode) indShift() int  { return int(d[1]) }
func (d zdnode) nlevels() int   { return int(d[2]) }
func (d zdnode) nblkptr() int   { return int(d[3]) }
func (d zdnode) bonusType() int { return int(d[4]) }
func (d zdnode) flags() int     { return int(d[7]) }
func (d zdnode) blkSize() int   { return int(le16(d, 8)) << 9 }
func (d zdnode) maxBlk() uint64 { return le64(d, 16) }
func (d zdnode) bp(i int) zbp   { return zbp(d[64+i*128 : 64+i*128+128]) }
func (d zdnode) bonus() []byte {
	st := 64 + d.nblkptr()*128
	n := int(le16(d, 10))
	end := len(d)
	if d.flags()&4 != 0 {
		end -= 128
	}
	if st+n > end {
		n = end - st
	}
	if n < 0 {
		return nil
	}
	return d[st : st+n]
}
func (d zdnode) spill() zbp {
	if d.flags()&4 == 0 {
		return nil
	}
	return zbp(d[len(d)-128:])
}
func (d zdnode) valid() bool {
	return len(d) >= 512 && d.typ() != 0 && d.nblkptr() >= 1 && d.nblkptr() <= 3 && d.nlevels() >= 1 && d.nlevels() <= 9 &&
		d.indShift() >= 10 && d.indShift() <= 17 && 64+d.nblkptr()*128 <= len(d)
}

type zObjset struct {
	z      *ZFS
	meta   zdnode
	typ    uint64
	sa     *zSA
	saErr  error
	saOnce sync.Once
	master map[string]uint64
}

func (z *ZFS) openObjset(bp zbp) (*zObjset, error) {
	d, ok, err := z.readBP(bp, 0)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("ZFS: Objset-Prüfsumme falsch")
	}
	if len(d) < 712 {
		return nil, errors.New("ZFS: Objset zu kurz")
	}
	os := &zObjset{z: z, meta: zdnode(d[:512]), typ: le64(d, 704)}
	if !os.meta.valid() {
		return nil, errors.New("ZFS: Meta-Dnode ungültig")
	}
	return os, nil
}

// readBlock liest Block blkid eines Objekts (Löcher → Nullen).
func (os *zObjset) readBlock(dn zdnode, blkid uint64) ([]byte, bool, error) {
	bs := dn.blkSize()
	if blkid > dn.maxBlk() {
		return make([]byte, bs), true, nil
	}
	nl := dn.nlevels()
	epbs := uint(dn.indShift() - 7)
	idx := blkid >> (epbs * uint(nl-1))
	if idx >= uint64(dn.nblkptr()) {
		return make([]byte, bs), true, nil
	}
	bp := dn.bp(int(idx))
	for lvl := nl - 1; lvl > 0; lvl-- {
		if bp.hole() {
			return make([]byte, bs), true, nil
		}
		ind, ok, err := os.z.readBP(bp, 1<<dn.indShift())
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, fmt.Errorf("ZFS: Prüfsumme des indirekten Blocks falsch (Ebene %d)", lvl)
		}
		i := (blkid >> (epbs * uint(lvl-1))) & (1<<epbs - 1)
		if int(i+1)*128 > len(ind) {
			return nil, false, errors.New("ZFS: indirekter Block zu kurz")
		}
		bp = zbp(ind[i*128 : i*128+128])
	}
	return os.z.readBP(bp, bs)
}

// dnode liefert das Dnode eines Objekts.
func (os *zObjset) dnode(obj uint64) (zdnode, error) {
	bs := os.meta.blkSize()
	if bs < 512 {
		return nil, errors.New("ZFS: Meta-Dnode-Blockgröße ungültig")
	}
	per := uint64(bs / 512)
	b, ok, err := os.readBlock(os.meta, obj/per)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("ZFS: Prüfsumme des Dnode-Blocks falsch")
	}
	o := int(obj%per) * 512
	if o+512 > len(b) {
		return nil, errors.New("ZFS: Dnode außerhalb")
	}
	n := (int(b[o+12]) + 1) * 512
	if o+n > len(b) {
		n = 512
	}
	d := zdnode(b[o : o+n])
	if !d.valid() {
		return nil, fmt.Errorf("ZFS: Objekt %d nicht belegt", obj)
	}
	return d, nil
}

// ---------- ZAP ----------

type zapEnt struct {
	name   string
	intlen int
	vals   []uint64
}

func (e zapEnt) u64() uint64 {
	if len(e.vals) == 0 {
		return 0
	}
	return e.vals[0]
}

func (os *zObjset) zapList(obj uint64) ([]zapEnt, error) {
	dn, err := os.dnode(obj)
	if err != nil {
		return nil, err
	}
	return os.zapListDn(dn)
}

func (os *zObjset) zapListDn(dn zdnode) ([]zapEnt, error) {
	b0, ok, err := os.readBlock(dn, 0)
	if err != nil {
		return nil, err
	}
	if !ok || len(b0) < 128 {
		return nil, errors.New("ZFS: ZAP-Prüfsumme falsch")
	}
	var out []zapEnt
	switch le64(b0, 0) {
	case 1<<63 + 3: // Micro-ZAP
		for o := 64; o+64 <= len(b0); o += 64 {
			if n := cstr(b0[o+14 : o+64]); n != "" {
				out = append(out, zapEnt{name: n, intlen: 8, vals: []uint64{le64(b0, o)}})
			}
		}
		return out, nil
	case 1<<63 + 1: // Fat-ZAP: alle Blattblöcke durchgehen
		max := dn.maxBlk()
		if max > 1<<16 { // > 65536 Blattblöcke: beschädigt
			max = 1 << 16
		}
		for blk := uint64(1); blk <= max; blk++ {
			b, ok, err := os.readBlock(dn, blk)
			if err != nil || !ok {
				continue
			}
			out = append(out, zapLeaf(b)...)
		}
		return out, nil
	}
	return nil, errors.New("ZFS: kein ZAP-Objekt")
}

func zapLeaf(b []byte) []zapEnt {
	if len(b) < 512 || le64(b, 0) != 1<<63 || le32(b, 24) != 0x2AB1EAF {
		return nil
	}
	bs := len(b)
	hashEnt := bs / 32
	cst := 48 + 2*hashEnt
	nch := (bs-2*hashEnt)/24 - 2
	chunk := func(i int) []byte {
		if i < 0 || i >= nch {
			return nil
		}
		return b[cst+24*i : cst+24*i+24]
	}
	array := func(c, n int) []byte {
		var out []byte
		for steps := 0; len(out) < n && steps < nch; steps++ {
			ch := chunk(c)
			if ch == nil || ch[0] != 251 {
				return nil
			}
			out = append(out, ch[1:22]...)
			c = int(le16(ch, 22))
		}
		if len(out) < n {
			return nil
		}
		return out[:n]
	}
	var out []zapEnt
	for i := 0; i < nch; i++ {
		ch := chunk(i)
		if ch[0] != 252 {
			continue
		}
		il := int(ch[1])
		nameB := array(int(le16(ch, 4)), int(le16(ch, 6)))
		if nameB == nil || il == 0 || il > 8 {
			continue
		}
		nv := int(le16(ch, 10))
		valB := array(int(le16(ch, 8)), il*nv)
		if valB == nil {
			continue
		}
		e := zapEnt{name: cstr(nameB), intlen: il}
		for j := 0; j < nv; j++ {
			var v uint64
			for k := 0; k < il; k++ {
				v = v<<8 | uint64(valB[j*il+k])
			}
			e.vals = append(e.vals, v)
		}
		out = append(out, e)
	}
	return out
}

func (os *zObjset) zapMap(obj uint64) (map[string]uint64, error) {
	l, err := os.zapList(obj)
	if err != nil {
		return nil, err
	}
	m := map[string]uint64{}
	for _, e := range l {
		m[e.name] = e.u64()
	}
	return m, nil
}

// ---------- ZPL: Dateiattribute ----------

type zSA struct {
	reg     map[string]uint16
	lens    map[uint16]int
	layouts map[int][]uint16
}

func (os *zObjset) saInfo() (*zSA, error) {
	os.saOnce.Do(func() {
		obj, ok := os.master["SA_ATTRS"]
		if !ok {
			os.saErr = errors.New("ZFS: keine SA-Registrierung")
			return
		}
		m, err := os.zapMap(obj)
		if err != nil {
			os.saErr = err
			return
		}
		sa := &zSA{reg: map[string]uint16{}, lens: map[uint16]int{}, layouts: map[int][]uint16{}}
		if r, ok := m["REGISTRY"]; ok {
			l, _ := os.zapList(r)
			for _, e := range l {
				v := e.u64()
				id := uint16(v & 0xFFFF)
				sa.reg[e.name] = id
				sa.lens[id] = int(v >> 24 & 0xFFFF)
			}
		}
		if lo, ok := m["LAYOUTS"]; ok {
			l, _ := os.zapList(lo)
			for _, e := range l {
				var n int
				fmt.Sscan(e.name, &n)
				var a []uint16
				for _, v := range e.vals {
					a = append(a, uint16(v))
				}
				sa.layouts[n] = a
			}
		}
		os.sa = sa
	})
	return os.sa, os.saErr
}

type zInode struct {
	mode, size, parent, gen, links uint64
	atime, mtime, ctime, crtime    time.Time
	symlink                        string
}

func zfsTime(b []byte, o int) time.Time {
	if o+16 > len(b) {
		return time.Time{}
	}
	s, ns := int64(le64(b, o)), int64(le64(b, o+8))
	if s == 0 && ns == 0 {
		return time.Time{}
	}
	return time.Unix(s, ns%1e9).UTC()
}

// saAttrs zerlegt einen SA-Bereich (Bonus oder Spill) in Attribut → Bytes.
func (sa *zSA) attrs(b []byte, into map[uint16][]byte) bool {
	if len(b) < 8 || le32(b, 0) != 0x2F505A {
		return false
	}
	info := le16(b, 4)
	lay := sa.layouts[int(info&0x3FF)]
	hs := int(info>>10&0x3F) * 8
	if lay == nil || hs < 8 || hs > len(b) {
		return false
	}
	vi := 0
	o := hs
	for _, id := range lay {
		l := sa.lens[id]
		if l == 0 {
			p := 6 + 2*vi
			if p+2 > hs {
				return false
			}
			l = int(le16(b, p))
			vi++
		}
		if o+l > len(b) {
			return false
		}
		into[id] = b[o : o+l]
		o += (l + 7) &^ 7
	}
	return true
}

func (os *zObjset) inode(dn zdnode) (*zInode, error) {
	bonus := dn.bonus()
	switch dn.bonusType() {
	case 17: // znode_phys_t (ZPL bis Version 4)
		if len(bonus) < 264 {
			return nil, errors.New("ZFS: znode zu kurz")
		}
		in := &zInode{atime: zfsTime(bonus, 0), mtime: zfsTime(bonus, 16), ctime: zfsTime(bonus, 32), crtime: zfsTime(bonus, 48),
			gen: le64(bonus, 64), mode: le64(bonus, 72), size: le64(bonus, 80), parent: le64(bonus, 88), links: le64(bonus, 96)}
		if in.mode&0xF000 == 0xA000 && len(bonus) > 264 {
			in.symlink = cstr(bonus[264:])
		}
		return in, nil
	case 44: // System-Attribute (ZPL 5)
		sa, err := os.saInfo()
		if err != nil {
			return nil, err
		}
		at := map[uint16][]byte{}
		if !sa.attrs(bonus, at) {
			return nil, errors.New("ZFS: SA-Kopf ungültig")
		}
		if sp := dn.spill(); sp != nil && !sp.hole() {
			if b, ok, err := os.z.readBP(sp, 0); err == nil && ok {
				sa.attrs(b, at)
			}
		}
		get := func(n string) []byte {
			id, ok := sa.reg[n]
			if !ok {
				return nil
			}
			return at[id]
		}
		u := func(n string) uint64 {
			if b := get(n); len(b) >= 8 {
				return le64(b, 0)
			}
			return 0
		}
		in := &zInode{mode: u("ZPL_MODE"), size: u("ZPL_SIZE"), parent: u("ZPL_PARENT"), gen: u("ZPL_GEN"), links: u("ZPL_LINKS"),
			atime: zfsTime(get("ZPL_ATIME"), 0), mtime: zfsTime(get("ZPL_MTIME"), 0), ctime: zfsTime(get("ZPL_CTIME"), 0), crtime: zfsTime(get("ZPL_CRTIME"), 0)}
		if s := get("ZPL_SYMLINK"); s != nil {
			in.symlink = string(s)
		}
		return in, nil
	}
	return nil, fmt.Errorf("ZFS: unbekannter Bonustyp %d", dn.bonusType())
}

// ---------- Datasets ----------

type zDataset struct {
	name   string // relativ zum Pool, "" = Wurzel
	dirObj uint64
	bp     zbp
	snap   string // Snapshotname oder ""
	txg    uint64 // Uberblock, aus dem die Angabe stammt
}

func (z *ZFS) datasets(ubbp zbp, txg uint64) ([]zDataset, error) {
	mos, err := z.openObjset(ubbp)
	if err != nil {
		return nil, err
	}
	od, err := mos.zapMap(1)
	if err != nil {
		return nil, err
	}
	root, ok := od["root_dataset"]
	if !ok {
		return nil, errors.New("ZFS: root_dataset fehlt")
	}
	var out []zDataset
	var walk func(dirObj uint64, name string, depth int)
	walk = func(dirObj uint64, name string, depth int) {
		if depth > 32 {
			return
		}
		dd, err := mos.dnode(dirObj)
		if err != nil || len(dd.bonus()) < 40 {
			return
		}
		head := le64(dd.bonus(), 8)
		if hd, err := mos.dnode(head); err == nil && len(hd.bonus()) >= 256 {
			hb := hd.bonus()
			out = append(out, zDataset{name: name, dirObj: dirObj, bp: zbp(append([]byte(nil), hb[128:256]...)), txg: txg})
			if sz := le64(hb, 32); sz != 0 {
				if snaps, err := mos.zapList(sz); err == nil {
					for _, s := range snaps {
						if sd, err := mos.dnode(s.u64()); err == nil && len(sd.bonus()) >= 256 {
							out = append(out, zDataset{name: name, dirObj: dirObj, bp: zbp(append([]byte(nil), sd.bonus()[128:256]...)), snap: s.name, txg: txg})
						}
					}
				}
			}
		}
		if c := le64(dd.bonus(), 32); c != 0 {
			kids, _ := mos.zapList(c)
			sort.Slice(kids, func(i, j int) bool { return kids[i].name < kids[j].name })
			for _, k := range kids {
				if strings.HasPrefix(k.name, "$") {
					continue
				}
				n := k.name
				if name != "" {
					n = name + "/" + k.name
				}
				walk(k.u64(), n, depth+1)
			}
		}
	}
	walk(root, "", 0)
	return out, nil
}

// ---------- Auflisten ----------

type zfsRef struct {
	os   *zObjset
	obj  uint64
	dn   zdnode
	zvol bool
}

func (z *ZFS) openZPL(ds zDataset) (*zObjset, uint64, error) {
	if ds.bp.crypt() { // authentifiziertes Objset = verschlüsselte Datenmenge
		return nil, 0, errZFSEncrypted
	}
	os, err := z.openObjset(ds.bp)
	if err != nil {
		return nil, 0, err
	}
	if os.typ != 2 {
		return os, 0, nil
	}
	m, err := os.zapMap(1)
	if err != nil {
		return nil, 0, err
	}
	os.master = m
	r, ok := m["ROOT"]
	if !ok {
		return nil, 0, errors.New("ZFS: Wurzelverzeichnis fehlt")
	}
	return os, r, nil
}

func dsPrefix(ds zDataset) string {
	if ds.name == "" {
		return ""
	}
	return "/" + ds.name
}

// List liefert alle Dateien (deletedOnly: nur gelöschte und frühere Versionen).
func (z *ZFS) List(deletedOnly bool, progress func(done, total int64)) ([]*FileEntry, error) {
	cur, err := z.datasets(zbp(z.ubs[0].bp), z.ubs[0].txg)
	if err != nil {
		// aktueller Stand unlesbar → ältere Uberblocks versuchen
		for _, u := range z.ubs[1:] {
			if cur, err = z.datasets(zbp(u.bp), u.txg); err == nil {
				z.Warnings = append(z.Warnings, fmt.Errorf("neuester Stand unlesbar – verwende Transaktion %d", u.txg).Error())
				break
			}
		}
		if err != nil {
			return nil, err
		}
	}
	type fkey struct{ dir, obj, gen uint64 }
	live := map[fkey]string{} // → Inhaltssignatur
	seenBlk := map[string]bool{}
	seenOS := map[string]bool{}
	var out []*FileEntry
	var encrypted []string
	addFile := func(os *zObjset, ds zDataset, obj uint64, dn zdnode, in *zInode, path string, del bool, note string) {
		fe := &FileEntry{ID: obj, Path: path, Size: int64(in.size), Deleted: del, Modified: in.mtime, Accessed: in.atime,
			Changed: in.ctime, Created: in.crtime, Note: note, fs: z, extra: &zfsRef{os: os, obj: obj, dn: dn}}
		fe.Name = path[strings.LastIndex(path, "/")+1:]
		if !del {
			fe.Chance = "vorhanden"
		} else {
			fe.Chance = z.chance(os, dn, in.size)
		}
		out = append(out, fe)
	}
	sig := func(dn zdnode, in *zInode) string {
		s := fmt.Sprint(in.size)
		for i := 0; i < dn.nblkptr(); i++ {
			s += dn.bp(i).key()
		}
		return s
	}
	// 1) aktueller Stand
	var heads []zDataset
	for _, ds := range cur {
		if ds.snap == "" {
			heads = append(heads, ds)
		}
	}
	for i, ds := range heads {
		if progress != nil {
			progress(int64(i), int64(len(heads)))
		}
		os, root, err := z.openZPL(ds)
		if err != nil {
			if errors.Is(err, errZFSEncrypted) || strings.Contains(err.Error(), "verschlüsselt") {
				encrypted = append(encrypted, z.Pool+dsPrefix(ds))
			}
			continue
		}
		seenOS[ds.bp.key()] = true
		z.markMeta(os, seenBlk)
		if os.typ == 3 { // ZVOL: Blockgerät als eine Datei
			if dn, err := os.dnode(1); err == nil {
				size := (dn.maxBlk() + 1) * uint64(dn.blkSize())
				if m, err := os.zapMap(2); err == nil && m["size"] > 0 {
					size = m["size"]
				}
				if !deletedOnly {
					fe := &FileEntry{ID: 1, Path: "/" + ds.name + ".zvol", Size: int64(size), Chance: "vorhanden", fs: z,
						Note: "ZFS-Volume (Blockgerät)", extra: &zfsRef{os: os, obj: 1, dn: dn, zvol: true}}
					fe.Name = fe.Path[1:]
					out = append(out, fe)
				}
			}
			continue
		}
		if os.typ != 2 {
			continue
		}
		z.walkDir(os, root, dsPrefix(ds), 0, func(obj uint64, dn zdnode, in *zInode, path string) {
			live[fkey{ds.dirObj, obj, in.gen}] = sig(dn, in)
			if !deletedOnly {
				addFile(os, ds, obj, dn, in, path, false, "")
			}
		})
		// Löschwarteschlange: gelöscht, aber zum Löschzeitpunkt noch geöffnet
		if dq, ok := os.master["DELETE_QUEUE"]; ok {
			if l, err := os.zapList(dq); err == nil {
				for _, e := range l {
					if dn, err := os.dnode(e.u64()); err == nil && dn.typ() == 19 {
						if in, err := os.inode(dn); err == nil && in.mode&0xF000 == 0x8000 {
							live[fkey{ds.dirObj, e.u64(), in.gen}] = sig(dn, in)
							addFile(os, ds, e.u64(), dn, in, fmt.Sprintf("%s/$Löschwarteschlange/obj_%d", dsPrefix(ds), e.u64()), true, "gelöscht – stand noch in der Löschwarteschlange")
						}
					}
				}
			}
		}
	}
	// 2) Snapshots und ältere Transaktionsstände
	hseen := map[string]bool{}
	scanHist := func(ds zDataset) {
		if seenOS[ds.bp.key()] {
			return
		}
		seenOS[ds.bp.key()] = true
		os, root, err := z.openZPL(ds)
		if err != nil || os.typ != 2 {
			return
		}
		names := map[uint64]map[uint64]string{}
		var pathOf func(obj uint64, in *zInode) string
		pathOf = func(obj uint64, in *zInode) string {
			var parts []string
			p := in.parent
			cur := obj
			for i := 0; i < 64 && cur != root; i++ {
				m := names[p]
				if m == nil {
					m = map[uint64]string{}
					if l, err := os.zapList(p); err == nil {
						for _, e := range l {
							m[e.u64()&(1<<48-1)] = e.name
						}
					}
					names[p] = m
				}
				n, ok := m[cur]
				if !ok {
					parts = append([]string{fmt.Sprintf("$Verwaist/obj_%d", cur)}, parts...)
					break
				}
				parts = append([]string{n}, parts...)
				if p == root {
					break
				}
				pdn, err := os.dnode(p)
				if err != nil {
					parts = append([]string{"$Verwaist"}, parts...)
					break
				}
				pin, err := os.inode(pdn)
				if err != nil {
					break
				}
				cur, p = p, pin.parent
			}
			return dsPrefix(ds) + "/" + strings.Join(parts, "/")
		}
		gone := fmt.Sprintf("gelöscht – noch in Transaktion %d enthalten", ds.txg)
		older := fmt.Sprintf("frühere Version – aus Transaktion %d", ds.txg)
		if ds.snap != "" {
			gone = fmt.Sprintf("gelöscht – noch in Snapshot @%s enthalten", ds.snap)
			older = fmt.Sprintf("frühere Version – aus Snapshot @%s", ds.snap)
		}
		z.scanMeta(os, seenBlk, func(obj uint64, dn zdnode) {
			if dn.typ() != 19 {
				return
			}
			in, err := os.inode(dn)
			if err != nil || in.mode&0xF000 != 0x8000 {
				return
			}
			k := fkey{ds.dirObj, obj, in.gen}
			s := sig(dn, in)
			if _, exists := live[k]; live[k] == s || hseen[fmt.Sprint(k)+s] || (exists && in.size == 0) {
				return // unverändert, schon gemeldet oder leere Vorversion (Datei gerade angelegt)
			}
			hseen[fmt.Sprint(k)+s] = true
			note := gone
			if _, ok := live[k]; ok {
				note = older
			}
			addFile(os, ds, obj, dn, in, pathOf(obj, in), true, note)
		})
	}
	for _, ds := range cur {
		if ds.snap != "" {
			scanHist(ds)
		}
	}
	for i, u := range z.ubs[1:] {
		if progress != nil {
			progress(int64(len(heads)+i), int64(len(heads)+len(z.ubs)-1))
		}
		old, err := z.datasets(zbp(u.bp), u.txg)
		if err != nil {
			continue
		}
		for _, ds := range old {
			scanHist(ds)
		}
	}
	if len(encrypted) > 0 {
		z.Warnings = append(z.Warnings, fmt.Errorf("verschlüsselt (nicht lesbar): %s", strings.Join(encrypted, ", ")).Error())
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return !out[i].Deleted && out[j].Deleted
	})
	return out, nil
}

// walkDir besucht alle regulären Dateien unterhalb eines Verzeichnisses.
func (z *ZFS) walkDir(os *zObjset, dir uint64, path string, depth int, f func(obj uint64, dn zdnode, in *zInode, path string)) {
	if depth > 256 {
		return
	}
	l, err := os.zapList(dir)
	if err != nil {
		return
	}
	sort.Slice(l, func(i, j int) bool { return l[i].name < l[j].name })
	for _, e := range l {
		obj := e.u64() & (1<<48 - 1)
		typ := e.u64() >> 60
		dn, err := os.dnode(obj)
		if err != nil {
			continue
		}
		in, err := os.inode(dn)
		if err != nil {
			continue
		}
		p := path + "/" + e.name
		switch {
		case typ == 4 || in.mode&0xF000 == 0x4000:
			z.walkDir(os, obj, p, depth+1, f)
		case in.mode&0xF000 == 0x8000:
			f(obj, dn, in, p)
		}
	}
}

// markMeta merkt sich alle Blockzeiger des Meta-Dnodes (unveränderte Blöcke werden
// in älteren Ständen übersprungen).
func (z *ZFS) markMeta(os *zObjset, seen map[string]bool) {
	z.walkBPs(os, os.meta, seen, nil)
}

// scanMeta durchläuft alle noch nicht gesehenen Dnode-Blöcke eines Objsets.
func (z *ZFS) scanMeta(os *zObjset, seen map[string]bool, f func(obj uint64, dn zdnode)) {
	z.walkBPs(os, os.meta, seen, func(blkid uint64, data []byte) {
		for o := 0; o+512 <= len(data); {
			d := zdnode(data[o:])
			n := (int(d[12]) + 1) * 512
			if o+n > len(data) {
				n = 512
			}
			d = d[:n]
			if d.valid() {
				f(blkid*uint64(len(data)/512)+uint64(o/512), d)
			}
			o += n
		}
	})
}

func (z *ZFS) walkBPs(os *zObjset, dn zdnode, seen map[string]bool, leaf func(blkid uint64, data []byte)) {
	epbs := uint(dn.indShift() - 7)
	var rec func(bp zbp, lvl int, base uint64)
	rec = func(bp zbp, lvl int, base uint64) {
		if bp.hole() || bp.birth() == 0 && !bp.embedded() {
			return
		}
		k := bp.key()
		if seen[k] {
			return
		}
		seen[k] = true
		d, ok, err := z.readBP(bp, 0)
		if err != nil || !ok {
			return
		}
		if lvl == 0 {
			if leaf != nil {
				leaf(base, d)
			}
			return
		}
		for i := 0; i*128+128 <= len(d); i++ {
			rec(zbp(d[i*128:i*128+128]), lvl-1, base<<epbs|uint64(i))
		}
	}
	for i := 0; i < dn.nblkptr(); i++ {
		rec(dn.bp(i), dn.nlevels()-1, uint64(i))
	}
}

// chance prüft die ersten Datenblöcke einer gelöschten Datei per Prüfsumme.
func (z *ZFS) chance(os *zObjset, dn zdnode, size uint64) string {
	bs := uint64(dn.blkSize())
	if size == 0 || bs == 0 {
		return "gut"
	}
	n := (size + bs - 1) / bs
	if n > 8 {
		n = 8
	}
	for b := uint64(0); b < n; b++ {
		_, ok, err := os.readBlock(dn, b)
		if err != nil || !ok {
			return "überschrieben (Prüfsumme falsch)"
		}
	}
	return "gut (Prüfsumme stimmt)"
}

// Recover schreibt den Inhalt einer Datei; jeder Block wird per Prüfsumme geprüft.
func (z *ZFS) Recover(f *FileEntry, w io.Writer) error {
	ref, ok := f.extra.(*zfsRef)
	if !ok {
		return errors.New("ZFS: keine Dateiangaben")
	}
	dn := ref.dn
	bs := int64(dn.blkSize())
	if bs <= 0 {
		return errors.New("ZFS: Blockgröße ungültig")
	}
	left := f.Size
	var bad []uint64
	for blk := uint64(0); left > 0; blk++ {
		d, ok, err := ref.os.readBlock(dn, blk)
		if err != nil {
			if errors.Is(err, errZFSEncrypted) {
				return err
			}
			d, ok = make([]byte, bs), false
		}
		if !ok {
			bad = append(bad, blk)
		}
		n := int64(len(d))
		if n > left {
			n = left
		}
		if _, err := w.Write(d[:n]); err != nil {
			return err
		}
		left -= n
		if n == 0 {
			return errors.New("ZFS: leerer Block")
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("ZFS: %d Block/Blöcke mit falscher Prüfsumme (überschrieben oder beschädigt), erster bei Byte %d", len(bad), int64(bad[0])*bs)
	}
	return nil
}

func init() {
	extraOpeners["ZFS"] = func(r ReaderAt, off int64) (Lister, error) { return OpenZFS(r, off) }
}

// ZFSPoolGUID liefert die Pool-GUID eines ZFS-Mitglieds (0 = keines).
func ZFSPoolGUID(r ReaderAt) uint64 {
	b := read(r, 16<<10, 4)
	if len(b) < 4 || b[0] != 1 {
		return 0
	}
	if l, _ := zfsReadLabel(r); l != nil {
		g, _ := l.u64("pool_guid")
		return g
	}
	return 0
}
