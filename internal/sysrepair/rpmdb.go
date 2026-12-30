package sysrepair

import (
	"encoding/binary"
	"errors"
)

// Die Datenbank von rpm speichert je Paket den ganzen Kopf der Paketdatei. Drei Bauarten sind im Umlauf: SQLite (Fedora ab
// 33, RHEL ab 9), ndb (openSUSE) und Berkeley DB (alles davor).

var errRPMDB = errors.New("die Paketdatenbank ist zerstört")

const maxRPMBlob = 64 << 20

// rpmBlobs ruft fn für jeden Paketkopf auf. Unlesbare Einträge lässt es aus und meldet sie am Ende als Fehler.
func rpmBlobs(b []byte, fn func([]byte)) error {
	switch {
	case len(b) >= 100 && string(b[:16]) == "SQLite format 3\x00":
		return sqliteBlobs(b, fn)
	case len(b) >= 32 && string(b[:4]) == "RpmP":
		return ndbBlobs(b, fn)
	case len(b) >= 512 && binary.LittleEndian.Uint32(b[12:]) == 0x00061561:
		return bdbBlobs(b, fn)
	}
	return errRPMDB
}

func ndbBlobs(b []byte, fn func([]byte)) error {
	le := binary.LittleEndian
	end := uint64(le.Uint32(b[12:])) * 4096
	bad := false
	for o := uint64(32); o+16 <= end && o+16 <= uint64(len(b)); o += 16 {
		if string(b[o:o+4]) != "Slot" {
			bad = true
			continue
		}
		idx, at := le.Uint32(b[o+4:]), uint64(le.Uint32(b[o+8:]))*16
		if idx == 0 {
			continue
		}
		if at+16 > uint64(len(b)) || string(b[at:at+4]) != "BlbS" || le.Uint32(b[at+4:]) != idx {
			bad = true
			continue
		}
		n := uint64(le.Uint32(b[at+12:]))
		if at+16+n > uint64(len(b)) {
			bad = true
			continue
		}
		fn(b[at+16 : at+16+n])
	}
	if bad {
		return errRPMDB
	}
	return nil
}

func bdbBlobs(b []byte, fn func([]byte)) error {
	le := binary.LittleEndian
	ps := uint64(le.Uint32(b[20:]))
	if ps < 512 || ps > 65536 || ps&(ps-1) != 0 {
		return errRPMDB
	}
	bad := false
	page := func(n uint64) []byte {
		if n >= uint64(len(b))/ps {
			return nil
		}
		return b[n*ps : (n+1)*ps]
	}
	for n := uint64(1); n < uint64(len(b))/ps; n++ {
		p := page(n)
		if p[25] != 2 && p[25] != 13 { // nur Seiten mit Einträgen
			continue
		}
		cnt := uint64(le.Uint16(p[20:]))
		for i := uint64(1); i < cnt && 26+2*i+2 <= ps; i += 2 { // ungerade: Werte
			o := uint64(le.Uint16(p[26+2*i:]))
			if o+12 > ps || p[o] != 3 { // kurze Einträge sind keine Pakete
				continue
			}
			v, ok := bdbOverflow(page, uint64(le.Uint32(p[o+4:])), uint64(le.Uint32(p[o+8:])))
			if !ok {
				bad = true
				continue
			}
			fn(v)
		}
	}
	if bad {
		return errRPMDB
	}
	return nil
}

func bdbOverflow(page func(uint64) []byte, at, size uint64) ([]byte, bool) {
	if size > maxRPMBlob {
		return nil, false
	}
	var out []byte
	for at != 0 && uint64(len(out)) < size {
		p := page(at)
		if p == nil || p[25] != 7 {
			return nil, false
		}
		n := uint64(binary.LittleEndian.Uint16(p[22:]))
		if n == 0 || 26+n > uint64(len(p)) {
			return nil, false
		}
		out = append(out, p[26:26+n]...)
		at = uint64(binary.LittleEndian.Uint32(p[16:]))
	}
	return out, uint64(len(out)) == size
}

// sqliteDB liest eine heile SQLite-Datei, gerade so viel, wie die Paketdatenbank braucht.
type sqliteDB struct {
	b      []byte
	ps     uint64
	usable uint64
	seen   map[uint64]bool // gegen Kreise in kaputten Dateien
}

func sqliteBlobs(b []byte, fn func([]byte)) error {
	ps := uint64(binary.BigEndian.Uint16(b[16:]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || uint64(b[20])+480 > ps {
		return errRPMDB
	}
	d := &sqliteDB{b: b, ps: ps, usable: ps - uint64(b[20]), seen: map[uint64]bool{}}
	root := uint64(0)
	err := d.table(1, func(rec []byte) {
		if c := sqliteRecord(rec); len(c) > 3 && string(c[0].data) == "table" && string(c[1].data) == "Packages" {
			root = c[3].num()
		}
	})
	if err != nil || root == 0 {
		return errRPMDB
	}
	return d.table(root, func(rec []byte) {
		if c := sqliteRecord(rec); len(c) > 1 {
			fn(c[1].data)
		}
	})
}

// sqliteWAL spielt das Protokoll neben der Datenbank ein. Nach einem Absturz steht das Neueste nur dort. Gültig sind alle
// Seiten bis zum letzten abgeschlossenen Vorgang; b bleibt unverändert.
func sqliteWAL(b, wal []byte) []byte {
	be := binary.BigEndian
	if len(wal) < 32 || be.Uint32(wal)&^1 != 0x377f0682 {
		return b
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if wal[3]&1 == 1 {
		order = be
	}
	var s0, s1 uint32
	sum := func(p []byte) {
		for ; len(p) >= 8; p = p[8:] {
			s0 += order.Uint32(p) + s1
			s1 += order.Uint32(p[4:]) + s0
		}
	}
	ps := uint64(be.Uint32(wal[8:]))
	if sum(wal[:24]); ps < 512 || ps > 65536 || ps&(ps-1) != 0 || s0 != be.Uint32(wal[24:]) || s1 != be.Uint32(wal[28:]) {
		return b
	}
	pages, open := map[uint32][]byte{}, map[uint32][]byte{}
	size := uint32(0)
	for f := wal[32:]; uint64(len(f)) >= 24+ps; f = f[24+ps:] {
		sum(f[:8])
		sum(f[24 : 24+ps])
		if string(f[8:16]) != string(wal[16:24]) || s0 != be.Uint32(f[16:]) || s1 != be.Uint32(f[20:]) {
			break // ab hier Reste von früher oder nicht fertig geschrieben
		}
		open[be.Uint32(f)] = f[24 : 24+ps]
		if n := be.Uint32(f[4:]); n != 0 {
			size = n
			for k, v := range open {
				pages[k] = v
			}
			open = map[uint32][]byte{}
		}
	}
	if size == 0 || uint64(size)*ps > uint64(len(b)+len(wal)) {
		return b
	}
	out := make([]byte, uint64(size)*ps)
	copy(out, b)
	for n, p := range pages {
		if n > 0 && n <= size {
			copy(out[uint64(n-1)*ps:], p)
		}
	}
	return out
}

func (d *sqliteDB) page(n uint64) []byte {
	if n == 0 || n > uint64(len(d.b))/d.ps {
		return nil
	}
	return d.b[(n-1)*d.ps : n*d.ps]
}

func (d *sqliteDB) table(n uint64, fn func([]byte)) error {
	p := d.page(n)
	if p == nil || d.seen[n] {
		return errRPMDB
	}
	d.seen[n] = true
	h := uint64(0)
	if n == 1 {
		h = 100
	}
	be := binary.BigEndian
	kind, cnt := p[h], uint64(be.Uint16(p[h+3:]))
	first := h + 8
	if kind == 5 {
		first = h + 12
	}
	if kind != 5 && kind != 13 || first+2*cnt > d.ps {
		return errRPMDB
	}
	for i := uint64(0); i < cnt; i++ {
		o := uint64(be.Uint16(p[first+2*i:]))
		if o+4 > d.ps {
			return errRPMDB
		}
		if kind == 5 {
			if err := d.table(uint64(be.Uint32(p[o:])), fn); err != nil {
				return err
			}
			continue
		}
		rec, ok := d.cell(p, o)
		if !ok {
			return errRPMDB
		}
		fn(rec)
	}
	if kind == 5 {
		return d.table(uint64(be.Uint32(p[h+8:])), fn)
	}
	return nil
}

func (d *sqliteDB) cell(p []byte, o uint64) ([]byte, bool) {
	size, n := sqliteVarint(p[o:])
	_, k := sqliteVarint(p[o+n:])
	if n == 0 || k == 0 || size > maxRPMBlob {
		return nil, false
	}
	o += n + k
	local := size
	if max := d.usable - 35; size > max {
		min := (d.usable-12)*32/255 - 23
		if local = min + (size-min)%(d.usable-4); local > max {
			local = min
		}
	}
	if o+local > d.ps {
		return nil, false
	}
	if local == size {
		return p[o : o+size], true
	}
	if o+local+4 > d.ps {
		return nil, false
	}
	out := append(make([]byte, 0, int(size)), p[o:o+local]...)
	next := uint64(binary.BigEndian.Uint32(p[o+local:]))
	for uint64(len(out)) < size {
		q := d.page(next)
		if q == nil {
			return nil, false
		}
		k := size - uint64(len(out))
		if k > d.usable-4 {
			k = d.usable - 4
		}
		out = append(out, q[4:4+k]...)
		next = uint64(binary.BigEndian.Uint32(q))
	}
	return out, true
}

func sqliteVarint(b []byte) (v, n uint64) {
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7F)
		if b[i] < 0x80 {
			return v, uint64(i) + 1
		}
	}
	return 0, 0
}

type sqliteValue struct {
	typ  uint64
	data []byte
}

func (v sqliteValue) num() uint64 {
	if v.typ == 9 {
		return 1
	}
	if v.typ > 6 {
		return 0
	}
	n := uint64(0)
	for _, c := range v.data {
		n = n<<8 | uint64(c)
	}
	return n
}

func sqliteRecord(b []byte) []sqliteValue {
	hl, n := sqliteVarint(b)
	if n == 0 || hl > uint64(len(b)) {
		return nil
	}
	var out []sqliteValue
	at := hl
	for n < hl {
		t, k := sqliteVarint(b[n:hl])
		if k == 0 {
			return nil
		}
		n += k
		size := uint64(0)
		switch {
		case t >= 12:
			size = (t - 12) / 2
		case t < 7:
			size = []uint64{0, 1, 2, 3, 4, 6, 8}[t]
		case t == 7:
			size = 8
		}
		if size > uint64(len(b))-at {
			return nil
		}
		out = append(out, sqliteValue{t, b[at : at+size]})
		at += size
	}
	return out
}
