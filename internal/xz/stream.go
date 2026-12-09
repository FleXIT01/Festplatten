package xz

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"hash/crc64"
	"io"
)

// maxStreamDict begrenzt das Wörterbuch beim Streamen (xz -9 nutzt 64 MiB).
const maxStreamDict = 1 << 30

// posLimit: ab hier wird die Wörterbuchposition zurückgesetzt (Variable für Tests).
var posLimit = 1 << 29

// NewReader liefert einen Leser, der xz-Daten beliebiger Größe mit begrenztem Speicher
// (etwa doppelte Wörterbuchgröße) dekomprimiert – für Abbilder, die größer als der
// Arbeitsspeicher sind (z. B. Raspberry-Pi-„.img.xz“). Prüfsummen werden je Block
// geprüft; ein Fehler erscheint beim nächsten Read. Close bricht das Dekomprimieren ab.
func NewReader(r io.Reader) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(DecodeTo(pw, r)) }()
	return pr
}

// DecodeTo dekomprimiert einen oder mehrere xz-Streams aus r nach w (begrenzter Speicher).
func DecodeTo(w io.Writer, r io.Reader) error {
	s := &streamer{br: bufio.NewReaderSize(r, 1<<16), w: w}
	first := true
	for {
		b, err := s.br.Peek(1)
		if err == io.EOF && !first {
			return nil
		}
		if err != nil {
			if err == io.EOF {
				return ErrCorrupt
			}
			return err
		}
		if !first && b[0] == 0 { // Stream-Auffüllung
			var pad [4]byte
			if _, err := io.ReadFull(s.br, pad[:]); err != nil || pad != [4]byte{} {
				return ErrCorrupt
			}
			continue
		}
		if err := s.stream(); err != nil {
			return err
		}
		first = false
	}
}

type streamer struct {
	br   *bufio.Reader
	w    io.Writer
	win  []byte
	base int
	keep int
	in   []byte
	crc  hash.Hash32 // läuft über Index-Bytes mit
}

func (s *streamer) readFull(n int) ([]byte, error) {
	if cap(s.in) < n {
		s.in = make([]byte, n)
	}
	b := s.in[:n]
	if _, err := io.ReadFull(s.br, b); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, ErrCorrupt
		}
		return nil, err
	}
	return b, nil
}

func (s *streamer) byte1() (byte, error) {
	c, err := s.br.ReadByte()
	if err == io.EOF {
		return 0, ErrCorrupt
	}
	if err == nil && s.crc != nil {
		s.crc.Write([]byte{c})
	}
	return c, err
}

func (s *streamer) varint() (uint64, error) {
	var v uint64
	for i := 0; i < 9; i++ {
		c, err := s.byte1()
		if err != nil {
			return 0, err
		}
		v |= uint64(c&0x7F) << (7 * uint(i))
		if c&0x80 == 0 {
			if i > 0 && c == 0 {
				return 0, ErrCorrupt
			}
			return v, nil
		}
	}
	return 0, ErrCorrupt
}

// flush schreibt alles bis auf die letzten keep Bytes (das Wörterbuch) weg.
func (s *streamer) flush(all bool) error {
	k := len(s.win) - s.keep
	if all {
		k = len(s.win)
	}
	if k <= 0 {
		return nil
	}
	if _, err := s.w.Write(s.win[:k]); err != nil {
		return err
	}
	n := copy(s.win, s.win[k:])
	s.win = s.win[:n]
	s.base -= k
	// Positionen (len(win)-base) nicht über alle Grenzen wachsen lassen; nur Vielfache
	// von 16 verschieben, damit die Positionsbits (lp/pb ≤ 4) gleich bleiben.
	if lo := -posLimit; s.base < lo {
		s.base += (lo - s.base) &^ 15
	}
	return nil
}

type blockRec struct{ unpadded, uncomp uint64 }

func (s *streamer) stream() error {
	h, err := s.readFull(12)
	if err != nil {
		return err
	}
	if !bytes.Equal(h[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
		return errors.New("xz: kein xz-Stream")
	}
	if crc32.ChecksumIEEE(h[6:8]) != binary.LittleEndian.Uint32(h[8:]) || h[6] != 0 || h[7] > 15 {
		return ErrCorrupt
	}
	check := h[7]
	checkSize := [16]int{0, 4, 4, 4, 8, 8, 8, 16, 16, 16, 32, 32, 32, 64, 64, 64}[check]
	var recs []blockRec
	for {
		c, err := s.byte1()
		if err != nil {
			return err
		}
		if c == 0 {
			break
		}
		rec, err := s.block(c, check, checkSize)
		if err != nil {
			return err
		}
		recs = append(recs, rec)
	}
	// Index: Einträge mit den tatsächlichen Blöcken vergleichen.
	s.crc = crc32.NewIEEE()
	s.crc.Write([]byte{0})
	nrec, err := s.varint()
	if err != nil {
		s.crc = nil
		return err
	}
	if nrec != uint64(len(recs)) {
		s.crc = nil
		return ErrCorrupt
	}
	for _, r := range recs {
		u, err := s.varint()
		if err == nil {
			var c uint64
			c, err = s.varint()
			if err == nil && (u != r.unpadded || c != r.uncomp) {
				err = ErrCorrupt
			}
		}
		if err != nil {
			s.crc = nil
			return err
		}
	}
	size := indexSize(recs)
	for i := 0; i < (4-size%4)%4; i++ {
		c, err := s.byte1()
		if err != nil || c != 0 {
			s.crc = nil
			return ErrCorrupt
		}
	}
	sum := s.crc.Sum32()
	s.crc = nil
	f, err := s.readFull(4 + 12)
	if err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(f) != sum {
		return ErrCorrupt
	}
	f = f[4:]
	if crc32.ChecksumIEEE(f[4:10]) != binary.LittleEndian.Uint32(f) || string(f[10:12]) != "YZ" || f[8] != 0 || f[9] != check {
		return ErrCorrupt
	}
	if back := (uint64(binary.LittleEndian.Uint32(f[4:])) + 1) * 4; back != uint64(size+(4-size%4)%4+4) {
		return ErrCorrupt
	}
	return nil
}

func varintLen(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

// indexSize: Indikator + Anzahl + Einträge (ohne Auffüllung und CRC).
func indexSize(recs []blockRec) int {
	n := 1 + varintLen(uint64(len(recs)))
	for _, r := range recs {
		n += varintLen(r.unpadded) + varintLen(r.uncomp)
	}
	return n
}

func (s *streamer) block(first byte, check byte, checkSize int) (blockRec, error) {
	hs := (int(first) + 1) * 4
	rest, err := s.readFull(hs - 1)
	if err != nil {
		return blockRec{}, err
	}
	h := append([]byte{first}, rest...)
	if crc32.ChecksumIEEE(h[:hs-4]) != binary.LittleEndian.Uint32(h[hs-4:]) {
		return blockRec{}, ErrCorrupt
	}
	flags := h[1]
	if flags&0x3C != 0 {
		return blockRec{}, ErrCorrupt
	}
	nf := int(flags&3) + 1
	q := 2
	var compSize, uncompSize uint64
	if flags&0x40 != 0 {
		if compSize, err = varint(h, &q); err != nil {
			return blockRec{}, err
		}
	}
	if flags&0x80 != 0 {
		if uncompSize, err = varint(h, &q); err != nil {
			return blockRec{}, err
		}
	}
	var dictProps byte
	for f := 0; f < nf; f++ {
		id, err := varint(h, &q)
		if err != nil {
			return blockRec{}, err
		}
		ps, err := varint(h, &q)
		if err != nil || q+int(ps) > hs-4 {
			return blockRec{}, ErrCorrupt
		}
		if id != 0x21 || f != nf-1 || ps != 1 {
			return blockRec{}, fmt.Errorf("xz: Filter 0x%X wird nicht unterstützt (nur LZMA2)", id)
		}
		dictProps = h[q]
		q += int(ps)
	}
	if dictProps > 40 {
		return blockRec{}, ErrCorrupt
	}
	dict := uint64(0xFFFFFFFF)
	if dictProps < 40 {
		dict = uint64(2|dictProps&1) << (dictProps/2 + 11)
	}
	if dict > maxStreamDict {
		return blockRec{}, fmt.Errorf("xz: Wörterbuch zu groß (%d MiB)", dict>>20)
	}
	s.keep = int(dict)
	if s.keep < 1<<20 {
		s.keep = 1 << 20
	}
	// Jeder Block beginnt mit leerem Wörterbuch.
	if err := s.flush(true); err != nil {
		return blockRec{}, err
	}
	s.win, s.base = s.win[:0], 0

	var hs2 hash.Hash
	switch check {
	case 1:
		hs2 = crc32.NewIEEE()
	case 4:
		hs2 = crc64.New(crc64Table)
	case 10:
		hs2 = sha256.New()
	}
	var d lzmaDec
	haveProps := false
	var comp, total uint64
	for {
		c, err := s.byte1()
		if err != nil {
			return blockRec{}, err
		}
		comp++
		before := len(s.win)
		switch {
		case c == 0:
			goto done
		case c == 1 || c == 2:
			if c == 1 {
				s.base = len(s.win)
			}
			b, err := s.readFull(2)
			if err != nil {
				return blockRec{}, err
			}
			n := int(binary.BigEndian.Uint16(b)) + 1
			data, err := s.readFull(n)
			if err != nil {
				return blockRec{}, err
			}
			s.win = append(s.win, data...)
			comp += uint64(2 + n)
		case c >= 0x80:
			b, err := s.readFull(4)
			if err != nil {
				return blockRec{}, err
			}
			unp := int(c&0x1F)<<16 + int(binary.BigEndian.Uint16(b)) + 1
			pk := int(binary.BigEndian.Uint16(b[2:])) + 1
			comp += 4
			reset := (c >> 5) & 3
			if reset >= 2 {
				p, err := s.byte1()
				if err != nil {
					return blockRec{}, err
				}
				comp++
				if err := d.setProps(p); err != nil {
					return blockRec{}, err
				}
				if d.lc+d.lp > 4 {
					return blockRec{}, ErrCorrupt
				}
				haveProps = true
			}
			if !haveProps {
				return blockRec{}, ErrCorrupt
			}
			if reset >= 1 {
				d.reset()
			}
			if reset == 3 {
				s.base = len(s.win)
			}
			data, err := s.readFull(pk)
			if err != nil {
				return blockRec{}, err
			}
			comp += uint64(pk)
			var rc rangeDec
			if err := rc.init(data); err != nil {
				return blockRec{}, err
			}
			s.win, err = d.decode(s.win, &rc, unp, len(s.win)+unp, s.base)
			if err != nil {
				return blockRec{}, err
			}
		default:
			return blockRec{}, ErrCorrupt
		}
		if hs2 != nil {
			hs2.Write(s.win[before:])
		}
		total += uint64(len(s.win) - before)
		if len(s.win) >= 2*s.keep {
			if err := s.flush(false); err != nil {
				return blockRec{}, err
			}
		}
	}
done:
	if flags&0x40 != 0 && comp != compSize {
		return blockRec{}, ErrCorrupt
	}
	if flags&0x80 != 0 && total != uncompSize {
		return blockRec{}, ErrCorrupt
	}
	for pad := (4 - (uint64(hs)+comp)%4) % 4; pad > 0; pad-- {
		c, err := s.byte1()
		if err != nil || c != 0 {
			return blockRec{}, ErrCorrupt
		}
	}
	sum, err := s.readFull(checkSize)
	if err != nil {
		return blockRec{}, err
	}
	if hs2 != nil {
		got := hs2.Sum(nil)
		if check == 1 || check == 4 { // CRC32/64 little-endian gespeichert
			for i, j := 0, len(got)-1; i < j; i, j = i+1, j-1 {
				got[i], got[j] = got[j], got[i]
			}
		}
		if !bytes.Equal(got, sum) {
			return blockRec{}, fmt.Errorf("xz: Prüfsumme eines Blocks falsch")
		}
	}
	if err := s.flush(true); err != nil {
		return blockRec{}, err
	}
	return blockRec{unpadded: uint64(hs) + comp + uint64(checkSize), uncomp: total}, nil
}

// Size liefert die entpackte Gesamtgröße aller xz-Streams aus deren Indizes, ohne zu
// entpacken (für Fortschritt und die Prüfung „passt das Abbild auf den Stick?“).
func Size(r io.ReaderAt, n int64) (int64, error) {
	var total int64
	pos := n
	streams := 0
	for pos > 0 {
		var four [4]byte
		if streams > 0 || pos == n {
			for pos >= 4 { // Stream-Auffüllung (Nullbytes) am Ende überspringen
				if _, err := r.ReadAt(four[:], pos-4); err != nil {
					return 0, err
				}
				if four != [4]byte{} {
					break
				}
				pos -= 4
			}
		}
		if pos < 24 {
			return 0, ErrCorrupt
		}
		var f [12]byte
		if _, err := r.ReadAt(f[:], pos-12); err != nil {
			return 0, err
		}
		if string(f[10:12]) != "YZ" || crc32.ChecksumIEEE(f[4:10]) != binary.LittleEndian.Uint32(f[:]) {
			return 0, ErrCorrupt
		}
		bsize := (int64(binary.LittleEndian.Uint32(f[4:])) + 1) * 4
		idxStart := pos - 12 - bsize
		if idxStart < 12 || bsize > 64<<20 {
			return 0, ErrCorrupt
		}
		idx := make([]byte, bsize)
		if _, err := r.ReadAt(idx, idxStart); err != nil {
			return 0, err
		}
		if idx[0] != 0 || crc32.ChecksumIEEE(idx[:bsize-4]) != binary.LittleEndian.Uint32(idx[bsize-4:]) {
			return 0, ErrCorrupt
		}
		p := 1
		nrec, err := varint(idx, &p)
		if err != nil {
			return 0, err
		}
		var blocks int64
		for i := uint64(0); i < nrec; i++ {
			u, err := varint(idx, &p)
			if err != nil {
				return 0, err
			}
			c, err := varint(idx, &p)
			if err != nil {
				return 0, err
			}
			if u > 1<<62 || c > 1<<62 {
				return 0, ErrCorrupt
			}
			blocks += (int64(u) + 3) &^ 3
			total += int64(c)
			if blocks < 0 || total < 0 {
				return 0, ErrCorrupt
			}
		}
		start := idxStart - blocks - 12
		if start < 0 {
			return 0, ErrCorrupt
		}
		var h [6]byte
		if _, err := r.ReadAt(h[:], start); err != nil {
			return 0, err
		}
		if !bytes.Equal(h[:], []byte{0xFD, '7', 'z', 'X', 'Z', 0}) {
			return 0, ErrCorrupt
		}
		pos = start
		streams++
	}
	if streams == 0 {
		return 0, ErrCorrupt
	}
	return total, nil
}
