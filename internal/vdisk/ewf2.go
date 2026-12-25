package vdisk

import (
	"bytes"
	"compress/bzip2"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

// EWF2 (.Ex01, EnCase 7+): Abschnitte werden vom Dateiende her über
// 64-Byte-Deskriptoren gelesen (Daten liegen jeweils direkt davor), alle
// Felder little-endian; Sektortabellen enthalten absolute Chunk-Offsets je
// Segmentdatei. Umgesetzt nach der libewf-Formatbeschreibung (EWF2) und dem
// libewf-Quelltext.

var ewf2Sig = []byte("EVF2\r\n\x81\x00")

const (
	ewf2DeviceInfo  = 0x01
	ewf2CaseData    = 0x02
	ewf2SectorTable = 0x04
	ewf2Next        = 0x0d
	ewf2Done        = 0x0f

	ewf2Compressed  = 0x1
	ewf2HasChecksum = 0x2
	ewf2Pattern     = 0x4
)

type ewf2Chunk struct {
	f     io.ReaderAt
	off   int64
	size  int64
	flags uint32
	set   bool
}

type ewf2 struct {
	chunks    []ewf2Chunk
	chunkSize int64
	method    int // 0 keine, 1 zlib, 2 bzip2
	cache     *blockCache
}

type ewf2Section struct {
	typ, flags  uint32
	start, size int64
}

// ewf2SegmentName: .Ex01 … .Ex99, dann .ExAA … .EzZZ
func ewf2SegmentName(first string, n int) string {
	ext := filepath.Ext(first)
	base := strings.TrimSuffix(first, ext)
	lower := len(ext) > 1 && ext[1] >= 'a'
	var e string
	if n <= 99 {
		e = fmt.Sprintf("Ex%02d", n)
	} else {
		k := n - 100
		e = string([]byte{'E', byte('x' + k/(26*26)), byte('A' + (k/26)%26), byte('A' + k%26)})
	}
	if lower {
		e = strings.ToLower(e)
	}
	return base + "." + e
}

// ewf2Sections liest alle Abschnitte einer Segmentdatei (vom Ende rückwärts).
func ewf2Sections(f io.ReaderAt, size int64) ([]ewf2Section, error) {
	var out []ewf2Section
	off := size - 64
	for i := 0; i < 1<<20 && off >= 32; i++ {
		d := make([]byte, 64)
		if err := readFull(f, d, off); err != nil {
			return nil, err
		}
		if adler32.Checksum(d[:60]) != binary.LittleEndian.Uint32(d[60:]) {
			return nil, fmt.Errorf("Ex01: Abschnittsdeskriptor bei %d beschädigt (Prüfsumme)", off)
		}
		prev := int64(binary.LittleEndian.Uint64(d[8:]))
		start := int64(32)
		if prev != 0 {
			start = prev + 64
		}
		if prev < 0 || prev >= off || start > off {
			return nil, fmt.Errorf("Ex01: Abschnittskette beschädigt bei %d", off)
		}
		out = append([]ewf2Section{{typ: binary.LittleEndian.Uint32(d), flags: binary.LittleEndian.Uint32(d[4:]), start: start, size: off - start}}, out...)
		if prev == 0 {
			return out, nil
		}
		off = prev
	}
	return nil, errors.New("Ex01: Abschnittskette ohne Anfang")
}

func (w *ewf2) decompress(b []byte, max int64) ([]byte, error) {
	switch w.method {
	case 0:
		return b, nil
	case 2:
		return io.ReadAll(io.LimitReader(bzip2.NewReader(bytes.NewReader(b)), max))
	}
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zr, max))
	if err == io.ErrUnexpectedEOF && len(out) > 0 {
		err = nil
	}
	if err == nil && int64(len(out)) == max { // erst am Ende des Stroms wird die Prüfsumme verglichen
		if _, e := zr.Read(make([]byte, 1)); e == zlib.ErrChecksum {
			err = e
		}
	}
	return out, err
}

// ewf2Values entpackt einen Metadaten-Abschnitt (UTF-16-Text) und liefert die
// Werte des Objekts „main“ als Kürzel → Wert.
func (w *ewf2) values(f io.ReaderAt, s ewf2Section) (map[string]string, error) {
	if s.size <= 0 || s.size > 16<<20 {
		return nil, errors.New("Ex01: Metadaten-Abschnitt unplausibel")
	}
	raw := make([]byte, s.size)
	if err := readFull(f, raw, s.start); err != nil {
		return nil, err
	}
	b, err := w.decompress(raw, 16<<20)
	if err != nil {
		return nil, fmt.Errorf("Ex01-Metadaten entpacken: %v", err)
	}
	le := true
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		le, b = false, b[2:]
	} else if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		b = b[2:]
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if le {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		} else {
			u[i] = binary.BigEndian.Uint16(b[2*i:])
		}
	}
	lines := strings.Split(strings.ReplaceAll(string(utf16.Decode(u)), "\r", ""), "\n")
	out := map[string]string{}
	for i := 0; i+2 < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "main" {
			continue
		}
		tags, vals := strings.Split(lines[i+1], "\t"), strings.Split(lines[i+2], "\t")
		for k, t := range tags {
			if k < len(vals) {
				out[strings.TrimSpace(t)] = strings.TrimSpace(vals[k])
			}
		}
		break
	}
	return out, nil
}

func openEWF2(path string, f *os.File, fsize int64) (dev *Device, err error) {
	w := &ewf2{cache: newCache(32)}
	d := &Device{kind: "Ex01", r: w}
	defer func() { // bei Fehlern geöffnete Folgesegmente wieder schließen (Windows sperrt sie sonst)
		if err != nil {
			for _, c := range d.files {
				c.Close()
			}
		}
	}()
	var sectors, bps, spc int64
	cur, curSize := io.ReaderAt(f), fsize
	done := false
	for seg := 1; seg < 10000 && !done; seg++ {
		if seg > 1 {
			name := ewf2SegmentName(path, seg)
			sf, err := os.Open(name)
			if err != nil {
				return nil, fmt.Errorf("Segment %s fehlt: %v", filepath.Base(name), err)
			}
			st, _ := sf.Stat()
			d.files = append(d.files, sf)
			cur, curSize = sf, st.Size()
		}
		h := make([]byte, 32)
		if err := readFull(cur, h, 0); err != nil {
			return nil, err
		}
		if !bytes.Equal(h[:8], ewf2Sig) {
			if string(h[:4]) == "LEF2" {
				return nil, errors.New("logisches Ex01-Abbild (Lx01, nur Dateien) – kein Datenträgerabbild")
			}
			return nil, fmt.Errorf("Segment %d: keine Ex01-Signatur", seg)
		}
		if h[8] != 2 {
			return nil, fmt.Errorf("Ex01-Version %d.%d nicht unterstützt", h[8], h[9])
		}
		if seg == 1 {
			w.method = int(binary.LittleEndian.Uint16(h[10:]))
			if w.method > 2 {
				return nil, fmt.Errorf("Ex01: unbekannte Kompression %d", w.method)
			}
		}
		if n := binary.LittleEndian.Uint32(h[12:]); n != uint32(seg) {
			return nil, fmt.Errorf("Ex01: Segmentdatei %d meldet Nummer %d", seg, n)
		}
		secs, err := ewf2Sections(cur, curSize)
		if err != nil {
			return nil, err
		}
		for _, s := range secs {
			if s.flags&0x2 != 0 {
				return nil, errors.New("verschlüsseltes Ex01 (EnCase-Verschlüsselung) wird nicht unterstützt")
			}
			switch s.typ {
			case ewf2DeviceInfo:
				if seg == 1 {
					v, err := w.values(cur, s)
					if err != nil {
						return nil, err
					}
					sectors, _ = strconv.ParseInt(v["ts"], 10, 64)
					bps, _ = strconv.ParseInt(v["bp"], 10, 64)
					d.Info = strings.TrimSpace(v["md"] + " " + v["sn"])
				}
			case ewf2CaseData:
				if seg == 1 {
					v, err := w.values(cur, s)
					if err != nil {
						return nil, err
					}
					spc, _ = strconv.ParseInt(v["sb"], 10, 64)
					if cp, err := strconv.Atoi(v["cp"]); err == nil && cp >= 0 && cp <= 2 && w.method == 0 {
						w.method = cp
					}
				}
			case ewf2SectorTable:
				if err := w.readTable(cur, s, curSize); err != nil {
					return nil, err
				}
			case ewf2Done:
				done = true
			}
		}
		if !done && (len(secs) == 0 || secs[len(secs)-1].typ != ewf2Next) {
			return nil, fmt.Errorf("Segment %d endet ohne 'next'/'done' – Image unvollständig", seg)
		}
	}
	if sectors <= 0 || bps <= 0 || bps > 65536 || spc <= 0 || spc > 1<<16 || spc*bps > 64<<20 {
		return nil, fmt.Errorf("Ex01: Größenangaben fehlen oder sind unplausibel (Sektoren %d, Bytes/Sektor %d, Sektoren/Chunk %d)", sectors, bps, spc)
	}
	w.chunkSize = spc * bps
	for i, c := range w.chunks {
		if !c.set {
			return nil, fmt.Errorf("Ex01: Chunk %d fehlt in den Sektortabellen", i)
		}
	}
	d.size = sectors * bps
	d.sector = int(bps)
	info := fmt.Sprintf("EnCase Ex01 (EWF2), %d Chunks à %d KiB", len(w.chunks), w.chunkSize>>10)
	if d.Info != "" {
		info += ", " + d.Info
	}
	d.Info = info
	return d, nil
}

func (w *ewf2) readTable(f io.ReaderAt, s ewf2Section, fsize int64) error {
	if s.size < 32 {
		return errors.New("Ex01: Sektortabelle zu kurz")
	}
	h := make([]byte, 32)
	if err := readFull(f, h, s.start); err != nil {
		return err
	}
	if adler32.Checksum(h[:16]) != binary.LittleEndian.Uint32(h[16:]) {
		return errors.New("Ex01: Kopf der Sektortabelle beschädigt")
	}
	first := binary.LittleEndian.Uint64(h)
	n := int64(binary.LittleEndian.Uint32(h[8:]))
	if n <= 0 || n > 1<<24 || 32+16*n > s.size || first > 1<<40 || int64(first)+n > 1<<32 {
		return errors.New("Ex01: Sektortabelle unplausibel")
	}
	tab := make([]byte, 16*n)
	if err := readFull(f, tab, s.start+32); err != nil {
		return err
	}
	if int64(first)+n > int64(len(w.chunks)) {
		w.chunks = append(w.chunks, make([]ewf2Chunk, int64(first)+n-int64(len(w.chunks)))...)
	}
	for i := int64(0); i < n; i++ {
		e := tab[16*i:]
		c := ewf2Chunk{f: f, off: int64(binary.LittleEndian.Uint64(e)), size: int64(binary.LittleEndian.Uint32(e[8:])), flags: binary.LittleEndian.Uint32(e[12:]), set: true}
		pattern := c.flags&ewf2Compressed != 0 && c.flags&ewf2Pattern != 0
		if !pattern && (c.off < 32 || c.size <= 0 || c.off+c.size > fsize) {
			return fmt.Errorf("Ex01: Chunk %d außerhalb der Segmentdatei", int64(first)+i)
		}
		w.chunks[int64(first)+i] = c
	}
	return nil
}

func (w *ewf2) chunk(c int64) ([]byte, error) {
	if b := w.cache.get(c); b != nil {
		return b, nil
	}
	ch := w.chunks[c]
	out := make([]byte, w.chunkSize)
	switch {
	case ch.flags&ewf2Compressed != 0 && ch.flags&ewf2Pattern != 0: // Füllmuster (8 Byte)
		var pat [8]byte
		binary.LittleEndian.PutUint64(pat[:], uint64(ch.off))
		for i := range out {
			out[i] = pat[i%8]
		}
	case ch.flags&ewf2Compressed != 0:
		if ch.size > 2*w.chunkSize+1024 {
			return nil, fmt.Errorf("Ex01: beschädigter Chunk %d", c)
		}
		comp := make([]byte, ch.size)
		if err := readFull(ch.f, comp, ch.off); err != nil {
			return nil, err
		}
		data, err := w.decompress(comp, w.chunkSize)
		if err != nil {
			return nil, fmt.Errorf("Ex01-Chunk %d entpacken: %v", c, err)
		}
		copy(out, data)
	default:
		l := ch.size
		if ch.flags&ewf2HasChecksum != 0 {
			l -= 4
		}
		if l > w.chunkSize {
			l = w.chunkSize
		}
		if err := readFull(ch.f, out[:l], ch.off); err != nil {
			return nil, err
		}
	}
	w.cache.put(c, out)
	return out, nil
}

func (w *ewf2) readAt(p []byte, off int64) error {
	return splitBlocks(p, off, w.chunkSize, func(c, in int64, q []byte) error {
		if c >= int64(len(w.chunks)) {
			zero(q)
			return nil
		}
		b, err := w.chunk(c)
		if err != nil {
			return err
		}
		copy(q, b[in:])
		return nil
	})
}
