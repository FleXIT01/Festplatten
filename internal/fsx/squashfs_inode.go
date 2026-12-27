package fsx

// Inodes, Verzeichnisse und Dateiinhalt von SquashFS.

import (
	"io"
)

// squashInode ist ein gelesener Inode. kind: 'd' Ordner, 'f' Datei, 'l' Verknüpfung, 0 alles andere.
type squashInode struct {
	kind         byte
	mtime        uint32
	number       uint32
	dirRef       uint64 // Stelle in der Verzeichnis-Tabelle
	dirSize      int64
	start        int64 // erster Datenblock
	size         int64
	frag, fragAt uint32
	blocks       []uint32 // Größenfelder der Datenblöcke
	link         string
}

// inode liest den Inode an der Stelle ref; blocks: auch die Liste der Datenblöcke.
func (f *SquashFS) inode(ref uint64, blocks bool) (in squashInode, err error) {
	c, err := f.cursor(f.inodes, ref)
	if err != nil {
		return in, err
	}
	h, err := c.read(16)
	if err != nil {
		return in, err
	}
	typ := le16(h, 0)
	in.mtime, in.number = le32(h, 8), le32(h, 12)
	// die Längen der festen Teile je Art: einfache (1–3) und erweiterte (8–10) Ordner, Dateien, Verknüpfungen
	fixed := map[uint16]int{1: 16, 8: 24, 2: 16, 9: 40, 3: 8, 10: 8}[typ]
	if fixed == 0 {
		return in, nil // Geräte, Pipes, Sockets
	}
	b, err := c.read(fixed)
	if err != nil {
		return in, err
	}
	switch typ {
	case 1:
		in.kind, in.dirRef, in.dirSize = 'd', uint64(le32(b, 0))<<16|uint64(le16(b, 10)), int64(le16(b, 8))
	case 8:
		in.kind, in.dirRef, in.dirSize = 'd', uint64(le32(b, 8))<<16|uint64(le16(b, 18)), int64(le32(b, 4))
	case 2:
		in.kind, in.start, in.frag, in.fragAt, in.size = 'f', int64(le32(b, 0)), le32(b, 4), le32(b, 8), int64(le32(b, 12))
	case 9:
		start, size := le64(b, 0), le64(b, 8)
		if start > 1<<62 || size > squashMaxSize {
			return in, errSquash
		}
		in.kind, in.start, in.size, in.frag, in.fragAt = 'f', int64(start), int64(size), le32(b, 28), le32(b, 32)
	default:
		n := le32(b, 4)
		if n > squashMaxLinkName {
			return in, errSquash
		}
		target, err := c.read(int(n))
		in.kind, in.link = 'l', string(target)
		return in, err
	}
	if in.kind == 'f' && blocks {
		err = in.readBlocks(c, f.block)
	}
	return in, err
}

// readBlocks liest die Größen der Datenblöcke. Ohne Fragment ist auch der Rest ein eigener Block.
func (in *squashInode) readBlocks(c *squashCursor, block int64) error {
	n := in.size / block
	if in.frag == squashNoFragment && in.size%block != 0 {
		n++
	}
	if n > squashMaxBlocks {
		return errSquash
	}
	b, err := c.read(int(n) * 4)
	if err != nil {
		return err
	}
	in.blocks = make([]uint32, n)
	for i := range in.blocks {
		in.blocks[i] = le32(b, 4*i)
	}
	return nil
}

type squashEntry struct {
	name string
	ref  uint64
}

// dir liest die Einträge eines Ordners. Bei einem Fehler kommt zurück, was bis dahin lesbar war.
func (f *SquashFS) dir(in squashInode) (out []squashEntry, err error) {
	left := in.dirSize - 3 // die Größe zählt „.“ und „..“ mit
	if left <= 0 {
		return nil, nil
	}
	if left > squashMaxDir {
		return nil, errSquash
	}
	c, err := f.cursor(f.dirs, in.dirRef)
	if err != nil {
		return nil, err
	}
	for left > 0 {
		h, err := c.read(12)
		if err != nil {
			return out, err
		}
		left -= 12
		count, start := le32(h, 0), le32(h, 4)
		if count >= 256 {
			return out, errSquash
		}
		for i := uint32(0); i <= count; i++ {
			e, err := c.read(8)
			if err != nil {
				return out, err
			}
			n := int(le16(e, 6)) + 1
			if n > 256 {
				return out, errSquash
			}
			name, err := c.read(n)
			if err != nil {
				return out, err
			}
			left -= int64(8 + n)
			out = append(out, squashEntry{string(name), uint64(start)<<16 | uint64(le16(e, 0))})
		}
	}
	return out, nil
}

// squashReader liest den Inhalt einer Datei Block für Block.
type squashReader struct {
	f    *SquashFS
	in   squashInode
	pos  []int64 // Stelle jedes Datenblocks
	last int64   // zuletzt entpackter Block
	data []byte
	err  error
	// filter: ein Block dieser Datei braucht einen Filter, den fpt nicht kann.
	filter error
}

func (f *SquashFS) file(in squashInode) *squashReader {
	r := &squashReader{f: f, in: in, pos: make([]int64, len(in.blocks)), last: -1}
	at := in.start
	for i, v := range in.blocks {
		r.pos[i] = at
		at += int64(v &^ squashStored)
	}
	return r
}

// load entpackt den Block i; er muss genau want Bytes ergeben.
func (r *squashReader) load(i, want int64) {
	r.last = i
	defer func() {
		if isFilterError(r.err) {
			r.filter = r.err
		}
	}()
	if i < int64(len(r.in.blocks)) {
		if r.in.blocks[i] == 0 { // Lücke
			r.data, r.err = make([]byte, want), nil
			return
		}
		r.data, r.err = r.f.dataBlock(r.pos[i], r.in.blocks[i])
		if r.err == nil && int64(len(r.data)) != want {
			r.err = errSquash
		}
		return
	}
	r.data, r.err = r.f.fragment(r.in.frag, r.in.fragAt, want)
}

// ReadAt liest aus der Datei; unlesbare Blöcke sind ein Fehler.
func (r *squashReader) ReadAt(p []byte, off int64) (n int, err error) {
	for n < len(p) {
		at := off + int64(n)
		if at >= r.in.size {
			return n, io.EOF
		}
		i := at / r.f.block
		if i != r.last {
			r.load(i, minI64(r.f.block, r.in.size-i*r.f.block))
		}
		if r.err != nil {
			return n, r.err
		}
		n += copy(p[n:], r.data[at-i*r.f.block:])
	}
	return n, nil
}

// dataBlock liest einen Daten- oder Fragmentblock; size ist das Größenfeld aus der Tabelle.
func (f *SquashFS) dataBlock(pos int64, size uint32) ([]byte, error) {
	n := int64(size &^ squashStored)
	if n == 0 || n > f.block {
		return nil, errSquash
	}
	b, err := f.readAt(pos, int(n))
	if err != nil || size&squashStored != 0 {
		return b, err
	}
	return f.unpack(b, int(f.block))
}

// fragment liefert den Rest einer Datei aus einem gemeinsamen Block.
func (f *SquashFS) fragment(idx, at uint32, want int64) ([]byte, error) {
	if idx >= f.frags {
		return nil, errSquash
	}
	p, err := f.readAt(f.fragTable+int64(idx/512)*8, 8)
	if err != nil {
		return nil, err
	}
	table := le64(p, 0)
	if table > 1<<62 {
		return nil, errSquash
	}
	m, err := f.metaBlock(int64(table))
	if err != nil {
		return nil, err
	}
	e := int(idx%512) * 16
	if e+16 > len(m.data) {
		return nil, errSquash
	}
	start := le64(m.data, e)
	if start > 1<<62 {
		return nil, errSquash
	}
	b, err := f.dataBlock(int64(start), le32(m.data, e+8))
	if err != nil {
		return nil, err
	}
	if int64(at)+want > int64(len(b)) {
		return nil, errSquash
	}
	return b[at : int64(at)+want], nil
}
