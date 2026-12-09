package zstd

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
)

// maxStreamWindow begrenzt das Fenster beim Streamen (zstd --long=31 nutzt 2 GiB).
const maxStreamWindow = 1 << 30

// NewReader liefert einen Leser, der zstd-Daten beliebiger Größe mit begrenztem Speicher
// (etwa doppelte Fenstergröße) dekomprimiert, z. B. „.img.zst“-Abbilder. Fehler und
// falsche Prüfsummen erscheinen beim nächsten Read; Close bricht ab.
func NewReader(r io.Reader) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(DecodeTo(pw, r)) }()
	return pr
}

// DecodeTo dekomprimiert alle Frames aus r nach w (begrenzter Speicher).
func DecodeTo(w io.Writer, r io.Reader) error {
	s := &zstreamer{br: bufio.NewReaderSize(r, 1<<17), w: w}
	frames := 0
	for {
		var m [4]byte
		n, err := io.ReadFull(s.br, m[:])
		if n == 0 && err == io.EOF {
			if frames == 0 {
				return ErrCorrupt
			}
			return nil
		}
		if err != nil {
			return eofCorrupt(err)
		}
		magic := binary.LittleEndian.Uint32(m[:])
		if magic&0xFFFFFFF0 == 0x184D2A50 { // überspringbarer Frame
			b, err := s.read(4)
			if err != nil {
				return err
			}
			if _, err := io.CopyN(io.Discard, s.br, int64(binary.LittleEndian.Uint32(b))); err != nil {
				return eofCorrupt(err)
			}
			frames++
			continue
		}
		if magic != frameMagic {
			return ErrCorrupt
		}
		if err := s.frame(); err != nil {
			return err
		}
		frames++
	}
}

func eofCorrupt(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return ErrCorrupt
	}
	return err
}

type zstreamer struct {
	br   *bufio.Reader
	w    io.Writer
	win  []byte
	keep int
	buf  []byte
}

func (s *zstreamer) read(n int) ([]byte, error) {
	if cap(s.buf) < n {
		s.buf = make([]byte, n)
	}
	b := s.buf[:n]
	if _, err := io.ReadFull(s.br, b); err != nil {
		return nil, eofCorrupt(err)
	}
	return b, nil
}

func (s *zstreamer) flush(fs *frameState, all bool) error {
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
	s.win = s.win[:copy(s.win, s.win[k:])]
	fs.frameStart -= k
	if fs.frameStart < -(1 << 29) { // nur Schranke für Rückverweise; nicht überlaufen lassen
		fs.frameStart = -(1 << 29)
	}
	return nil
}

func (s *zstreamer) frame() error {
	b, err := s.read(1)
	if err != nil {
		return err
	}
	fhd := b[0]
	fcsFlag := fhd >> 6
	single := fhd&0x20 != 0
	checksum := fhd&0x04 != 0
	if fhd&0x08 != 0 {
		return ErrCorrupt
	}
	window := 0
	if !single {
		b, err := s.read(1)
		if err != nil {
			return err
		}
		wlog := 10 + uint(b[0]>>3)
		if wlog > 31 {
			return ErrCorrupt
		}
		base := 1 << wlog
		window = base + (base/8)*int(b[0]&7)
	}
	dictSize := [4]int{0, 1, 2, 4}[fhd&3]
	fcsSize := [4]int{0, 2, 4, 8}[fcsFlag]
	if fcsFlag == 0 && single {
		fcsSize = 1
	}
	b, err = s.read(dictSize + fcsSize)
	if err != nil {
		return err
	}
	for _, c := range b[:dictSize] {
		if c != 0 {
			return errors.New("zstd: Wörterbücher werden nicht unterstützt")
		}
	}
	var fcs uint64
	for i, c := range b[dictSize:] {
		fcs |= uint64(c) << (8 * i)
	}
	if fcsSize == 2 {
		fcs += 256
	}
	if single {
		if fcs > maxStreamWindow {
			return fmt.Errorf("zstd: Fenster zu groß (%d MiB)", fcs>>20)
		}
		window = int(fcs)
	}
	if window > maxStreamWindow {
		return fmt.Errorf("zstd: Fenster zu groß (%d MiB)", window>>20)
	}
	s.keep = window
	if s.keep < 1<<20 {
		s.keep = 1 << 20
	}
	s.win = s.win[:0]
	fs := &frameState{rep: [3]int{1, 4, 8}, frameStart: 0, window: window}
	var h xxh64Digest
	h.reset()
	var total uint64
	for {
		bh3, err := s.read(3)
		if err != nil {
			return err
		}
		bh := uint32(bh3[0]) | uint32(bh3[1])<<8 | uint32(bh3[2])<<16
		last := bh&1 != 0
		typ := (bh >> 1) & 3
		size := int(bh >> 3)
		if size > maxBlockSize {
			return ErrCorrupt
		}
		before := len(s.win)
		switch typ {
		case 0:
			data, err := s.read(size)
			if err != nil {
				return err
			}
			s.win = append(s.win, data...)
		case 1:
			data, err := s.read(1)
			if err != nil {
				return err
			}
			for i := 0; i < size; i++ {
				s.win = append(s.win, data[0])
			}
		case 2:
			data, err := s.read(size)
			if err != nil {
				return err
			}
			s.win, err = fs.block(s.win, data, len(s.win)+maxBlockSize)
			if err != nil {
				return err
			}
		default:
			return ErrCorrupt
		}
		if checksum {
			h.write(s.win[before:])
		}
		total += uint64(len(s.win) - before)
		if fcsSize > 0 && total > fcs {
			return fmt.Errorf("zstd: mehr Daten als angegeben (%d Bytes)", fcs)
		}
		if len(s.win) >= 2*s.keep {
			if err := s.flush(fs, false); err != nil {
				return err
			}
		}
		if last {
			break
		}
	}
	if fcsSize > 0 && total != fcs {
		return fmt.Errorf("zstd: Größe %d statt %d", total, fcs)
	}
	if checksum {
		b, err := s.read(4)
		if err != nil {
			return err
		}
		if uint32(h.sum()) != binary.LittleEndian.Uint32(b) {
			return errors.New("zstd: Prüfsumme falsch")
		}
	}
	return s.flush(fs, true)
}

// xxh64Digest berechnet XXH64 (Seed 0) fortlaufend.
type xxh64Digest struct {
	v1, v2, v3, v4 uint64
	total          uint64
	mem            [32]byte
	n              int
}

func (d *xxh64Digest) reset() {
	var zero uint64 // Variable statt Konstante: Überlauf ist hier gewollt
	*d = xxh64Digest{v1: zero + p1 + p2, v2: p2, v3: 0, v4: zero - p1}
}

func (d *xxh64Digest) write(b []byte) {
	d.total += uint64(len(b))
	if d.n > 0 {
		c := copy(d.mem[d.n:], b)
		d.n += c
		b = b[c:]
		if d.n < 32 {
			return
		}
		d.v1 = round(d.v1, binary.LittleEndian.Uint64(d.mem[0:]))
		d.v2 = round(d.v2, binary.LittleEndian.Uint64(d.mem[8:]))
		d.v3 = round(d.v3, binary.LittleEndian.Uint64(d.mem[16:]))
		d.v4 = round(d.v4, binary.LittleEndian.Uint64(d.mem[24:]))
		d.n = 0
	}
	for len(b) >= 32 {
		d.v1 = round(d.v1, binary.LittleEndian.Uint64(b))
		d.v2 = round(d.v2, binary.LittleEndian.Uint64(b[8:]))
		d.v3 = round(d.v3, binary.LittleEndian.Uint64(b[16:]))
		d.v4 = round(d.v4, binary.LittleEndian.Uint64(b[24:]))
		b = b[32:]
	}
	d.n = copy(d.mem[:], b)
}

func (d *xxh64Digest) sum() uint64 {
	var h uint64
	if d.total >= 32 {
		h = bits.RotateLeft64(d.v1, 1) + bits.RotateLeft64(d.v2, 7) + bits.RotateLeft64(d.v3, 12) + bits.RotateLeft64(d.v4, 18)
		h = merge(h, d.v1)
		h = merge(h, d.v2)
		h = merge(h, d.v3)
		h = merge(h, d.v4)
	} else {
		h = p5
	}
	h += d.total
	b := d.mem[:d.n]
	for len(b) >= 8 {
		h ^= round(0, binary.LittleEndian.Uint64(b))
		h = bits.RotateLeft64(h, 27)*p1 + p4
		b = b[8:]
	}
	if len(b) >= 4 {
		h ^= uint64(binary.LittleEndian.Uint32(b)) * p1
		h = bits.RotateLeft64(h, 23)*p2 + p3
		b = b[4:]
	}
	for _, c := range b {
		h ^= uint64(c) * p5
		h = bits.RotateLeft64(h, 11) * p1
	}
	h ^= h >> 33
	h *= p2
	h ^= h >> 29
	h *= p3
	h ^= h >> 32
	return h
}
