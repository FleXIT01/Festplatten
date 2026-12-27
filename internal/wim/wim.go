// Package wim teilt Windows-Imaging-Dateien (install.wim) in mehrere .swm-
// Teile auf, ohne sie zu entpacken oder neu zu komprimieren – nötig, weil
// FAT32 (UEFI-bootfähige USB-Sticks) Dateien nur bis 4 GiB erlaubt. Windows
// Setup liest geteilte Images (install.swm, install2.swm, …) direkt.
package wim

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/flexit01/festplatten/internal/num"
)

const (
	headerSize   = 208
	entrySize    = 50
	flagSpanned  = 0x08
	resMetadata  = 0x02
	resSolid     = 0x10
	maxEntries   = 10_000_000
	maxXML       = 64 << 20
	defaultLimit = 4<<30 - 1
)

// ReaderAt ist die Quelle der WIM-Datei.
type ReaderAt interface {
	ReadAt(p []byte, off int64) (int, error)
}

type reshdr struct {
	size  uint64 // komprimierte Größe (7 Byte)
	flags byte
	off   uint64
	orig  uint64
}

func parseRes(b []byte) reshdr {
	v := binary.LittleEndian.Uint64(b)
	return reshdr{size: v & (1<<56 - 1), flags: byte(v >> 56), off: binary.LittleEndian.Uint64(b[8:]), orig: binary.LittleEndian.Uint64(b[16:])}
}

func (r reshdr) put(b []byte) {
	binary.LittleEndian.PutUint64(b, r.size|uint64(r.flags)<<56)
	binary.LittleEndian.PutUint64(b[8:], r.off)
	binary.LittleEndian.PutUint64(b[16:], r.orig)
}

type entry struct {
	res  reshdr
	raw  []byte // 50 Byte Originaleintrag
	part int
	nOff uint64 // neue Position im Teil
}

// Segment ist ein Stück einer Ausgabedatei: entweder Bytes aus der Quelle
// (SrcOff, Len) oder feste Daten (Data).
type Segment struct {
	SrcOff int64
	Len    int64
	Data   []byte
}

// Part beschreibt eine Ausgabedatei (install.swm, install2.swm, …).
type Part struct {
	Name     string
	Size     int64
	Segments []Segment
}

// Info enthält Kopfdaten einer WIM-Datei.
type Info struct {
	Images      int
	Parts       int
	Compression string
	Solid       bool
}

func readN(r ReaderAt, off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	k, err := r.ReadAt(b, off)
	if k < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

type wimFile struct {
	hdr     []byte
	entries []*entry
	xml     []byte
	xmlRes  reshdr
	ltRes   reshdr
	boot    reshdr
	solid   bool
}

func open(r ReaderAt, size int64) (*wimFile, error) {
	h, err := readN(r, 0, headerSize)
	if err != nil {
		return nil, err
	}
	if string(h[:8]) != "MSWIM\x00\x00\x00" || binary.LittleEndian.Uint32(h[8:]) != headerSize {
		return nil, errors.New("keine WIM-Datei")
	}
	w := &wimFile{hdr: h, ltRes: parseRes(h[48:]), xmlRes: parseRes(h[72:]), boot: parseRes(h[96:])}
	if tp := binary.LittleEndian.Uint16(h[42:]); tp > 1 {
		return nil, fmt.Errorf("WIM ist bereits geteilt (%d Teile)", tp)
	}
	lt := w.ltRes
	if lt.size%entrySize != 0 || lt.size/entrySize > maxEntries || int64(lt.off+lt.size) > size || lt.flags&0x04 != 0 {
		return nil, errors.New("WIM-Ressourcentabelle unplausibel")
	}
	tab, err := readN(r, int64(lt.off), int(lt.size))
	if err != nil {
		return nil, err
	}
	for i := 0; i+entrySize <= len(tab); i += entrySize {
		e := &entry{res: parseRes(tab[i:]), raw: append([]byte(nil), tab[i:i+entrySize]...)}
		if e.res.flags&0x01 != 0 { // frei/ungenutzt
			continue
		}
		if e.res.flags&resSolid != 0 {
			w.solid = true
		}
		if int64(e.res.off+e.res.size) > size {
			return nil, errors.New("WIM-Ressource außerhalb der Datei")
		}
		w.entries = append(w.entries, e)
	}
	if w.xmlRes.size > maxXML || int64(w.xmlRes.off+w.xmlRes.size) > size {
		return nil, errors.New("WIM-XML-Daten unplausibel")
	}
	if w.xml, err = readN(r, int64(w.xmlRes.off), int(w.xmlRes.size)); err != nil {
		return nil, err
	}
	return w, nil
}

// Inspect liest die Kopfdaten.
func Inspect(r ReaderAt, size int64) (*Info, error) {
	w, err := open(r, size)
	if err != nil {
		return nil, err
	}
	fl := binary.LittleEndian.Uint32(w.hdr[16:])
	c := "keine"
	switch {
	case fl&0x40000 != 0:
		c = "LZX"
	case fl&0x20000 != 0:
		c = "XPRESS"
	case fl&0x80000 != 0:
		c = "LZMS"
	}
	return &Info{Images: num.Len(binary.LittleEndian.Uint32(w.hdr[44:])), Parts: int(binary.LittleEndian.Uint16(w.hdr[42:])), Compression: c, Solid: w.solid}, nil
}

// PlanSplit plant die Aufteilung in Teile mit höchstens limit Bytes (0 = knapp
// unter 4 GiB). base ist der Name des ersten Teils, z. B. "install.swm".
func PlanSplit(r ReaderAt, size, limit int64, base string) ([]Part, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	w, err := open(r, size)
	if err != nil {
		return nil, err
	}
	if w.solid {
		return nil, errors.New("WIM/ESD mit Solid-Kompression (LZMS) kann nicht ohne Neukomprimierung geteilt werden")
	}
	parts, err := distribute(w, limit)
	if err != nil {
		return nil, err
	}
	total := len(parts)
	ext := ".swm"
	stem := base
	if len(base) > 4 && base[len(base)-4:] == ".swm" {
		stem = base[:len(base)-4]
	}
	var out []Part
	for i, ps := range parts {
		pn := i + 1
		name := base
		if pn > 1 {
			name = fmt.Sprintf("%s%d%s", stem, pn, ext)
		}
		segs, size := w.layoutPart(ps, pn, total)
		out = append(out, Part{Name: name, Size: size, Segments: segs})
	}
	return out, nil
}

type partState struct {
	entries []*entry
	size    int64
}

// distribute verteilt die Ressourcen auf Teile mit höchstens limit Bytes.
func distribute(w *wimFile, limit int64) ([]*partState, error) {
	overhead := int64(headerSize + len(w.xml))
	parts := []*partState{{size: overhead}}
	// Teil 1: alle Metadaten-Ressourcen (Abbild-Verzeichnisbäume)
	for _, e := range w.entries {
		if e.res.flags&resMetadata != 0 {
			e.part = 1
			parts[0].entries = append(parts[0].entries, e)
			parts[0].size += int64(e.res.size) + entrySize
		}
	}
	if parts[0].size > limit {
		return nil, errors.New("Metadaten allein überschreiten die Teilgröße")
	}
	for _, e := range w.entries {
		if e.res.flags&resMetadata != 0 {
			continue
		}
		need := int64(e.res.size) + entrySize
		cur := parts[len(parts)-1]
		if cur.size+need > limit && len(cur.entries) > 0 {
			cur = &partState{size: overhead}
			parts = append(parts, cur)
		}
		if cur.size+need > limit {
			return nil, fmt.Errorf("einzelne Ressource (%d Bytes) größer als die Teilgröße", e.res.size)
		}
		e.part = len(parts)
		cur.entries = append(cur.entries, e)
		cur.size += need
	}
	return parts, nil
}

// layoutPart legt Teil pn von total an: Kopf, Ressourcen, Tabelle und XML, dazu die Gesamtlänge.
func (w *wimFile) layoutPart(ps *partState, pn, total int) ([]Segment, int64) {
	var segs []Segment
	pos := int64(headerSize)
	var tab []byte
	for _, e := range ps.entries {
		e.nOff = uint64(pos)
		segs = append(segs, Segment{SrcOff: int64(e.res.off), Len: int64(e.res.size)})
		pos += int64(e.res.size)
		ne := append([]byte(nil), e.raw...)
		r := e.res
		r.off = e.nOff
		r.put(ne)
		binary.LittleEndian.PutUint16(ne[24:], uint16(pn))
		tab = append(tab, ne...)
	}
	h := append([]byte(nil), w.hdr...)
	fl := binary.LittleEndian.Uint32(h[16:]) | flagSpanned
	binary.LittleEndian.PutUint32(h[16:], fl)
	binary.LittleEndian.PutUint16(h[40:], uint16(pn))
	binary.LittleEndian.PutUint16(h[42:], uint16(total))
	lt := reshdr{size: uint64(len(tab)), flags: w.ltRes.flags, off: uint64(pos), orig: uint64(len(tab))}
	lt.put(h[48:])
	pos += int64(len(tab))
	xr := w.xmlRes
	xr.off = uint64(pos)
	xr.put(h[72:])
	pos += int64(len(w.xml))
	// Boot-Metadaten (boot.wim) zeigen in Teil 1 auf die verschobene Ressource
	var br reshdr
	if pn == 1 && w.boot.size != 0 {
		for _, e := range ps.entries {
			if e.res.off == w.boot.off {
				br = w.boot
				br.off = e.nOff
			}
		}
	}
	br.put(h[96:])
	if pn != 1 {
		binary.LittleEndian.PutUint32(h[120:], 0)
	}
	(reshdr{}).put(h[124:]) // keine Integritätstabelle
	segs = append([]Segment{{Data: h, Len: headerSize}}, segs...)
	segs = append(segs, Segment{Data: tab, Len: int64(len(tab))}, Segment{Data: w.xml, Len: int64(len(w.xml))})
	return segs, pos
}

// Reader liefert den Inhalt eines Teils als fortlaufenden Datenstrom.
func (p Part) Reader(src ReaderAt) io.Reader {
	return &partReader{src: src, segs: p.Segments}
}

type partReader struct {
	src  ReaderAt
	segs []Segment
	pos  int64
}

func (r *partReader) Read(b []byte) (int, error) {
	for len(r.segs) > 0 && r.pos >= r.segs[0].Len {
		r.segs, r.pos = r.segs[1:], 0
	}
	if len(r.segs) == 0 {
		return 0, io.EOF
	}
	s := r.segs[0]
	n := s.Len - r.pos
	if int64(len(b)) < n {
		n = int64(len(b))
	}
	if s.Data != nil {
		copy(b, s.Data[r.pos:r.pos+n])
	} else {
		k, err := r.src.ReadAt(b[:n], s.SrcOff+r.pos)
		if int64(k) < n {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			r.pos += int64(k)
			return k, err
		}
	}
	r.pos += n
	return int(n), nil
}
