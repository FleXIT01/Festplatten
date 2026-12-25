package vdisk

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"hash/adler32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EnCase/EWF (.E01, .E02 …): forensische Images, auch über mehrere Segmente
// und zlib-komprimiert.
type ewfChunk struct {
	f          io.ReaderAt
	off, end   int64
	compressed bool
}

type ewf struct {
	chunks    []ewfChunk
	chunkSize int64
	cache     *blockCache
}

type ewfSection struct {
	typ        string
	start, end int64
}

func ewfSegmentName(first string, n int) string {
	ext := filepath.Ext(first)
	base := strings.TrimSuffix(first, ext)
	lower := len(ext) > 1 && ext[1] >= 'a'
	var e string
	if n <= 99 {
		e = fmt.Sprintf("E%02d", n)
	} else {
		k := n - 100
		e = string([]byte{byte('E' + k/(26*26)), byte('A' + (k/26)%26), byte('A' + k%26)})
	}
	if lower {
		e = strings.ToLower(e)
	}
	return base + "." + e
}

func openEWF(path string, f *os.File, fsize int64) (*Device, error) {
	w := &ewf{cache: newCache(32)}
	d := &Device{kind: "E01", r: w}
	var sectors, bps, spc int64
	cur := io.ReaderAt(f)
	curSize := fsize
	for seg := 1; seg < 10000; seg++ {
		if seg > 1 {
			name := ewfSegmentName(path, seg)
			sf, err := os.Open(name)
			if err != nil {
				return nil, fmt.Errorf("Segment %s fehlt: %v", filepath.Base(name), err)
			}
			d.files = append(d.files, sf)
			st, _ := sf.Stat()
			cur, curSize = sf, st.Size()
		}
		hdr := make([]byte, 13)
		if err := readFull(cur, hdr, 0); err != nil || string(hdr[:8]) != "EVF\x09\x0d\x0a\xff\x00" {
			return nil, fmt.Errorf("Segment %d: keine EWF-Signatur", seg)
		}
		var secs []ewfSection
		var tables []int64
		done := false
		next := false
		for off := int64(13); off+76 <= curSize && len(secs) < 100000; {
			dsc := make([]byte, 76)
			if err := readFull(cur, dsc, off); err != nil {
				return nil, err
			}
			typ := strings.TrimRight(string(dsc[:16]), "\x00")
			nx := int64(le64(dsc, 16))
			sz := int64(le64(dsc, 24))
			end := off + sz
			if sz < 76 {
				end = nx
			}
			secs = append(secs, ewfSection{typ, off, end})
			switch typ {
			case "volume", "disk":
				v := make([]byte, 24)
				if err := readFull(cur, v, off+76); err == nil {
					spc = int64(le32(v, 8))
					bps = int64(le32(v, 12))
					if sz >= 76+1052 {
						sectors = int64(le64(v, 16))
					} else {
						sectors = int64(le32(v, 16))
					}
				}
			case "table":
				tables = append(tables, off)
			case "done":
				done = true
			case "next":
				next = true
			}
			if done || next || nx <= off || nx >= curSize {
				break
			}
			off = nx
		}
		// Jeden Faktor einzeln begrenzen, bevor multipliziert wird: spc und bps sind
		// 32-Bit-Werte aus dem Kopf; ihr Produkt könnte sonst int64 überlaufen und negativ
		// werden (unplausibel, aber am > 64<<20 vorbei) – das ergäbe später eine negative
		// Chunkgröße und einen Absturz beim Lesen.
		if spc <= 0 || bps <= 0 || spc > 64<<20 || bps > 64<<20 || spc*bps > 64<<20 {
			return nil, fmt.Errorf("EWF-Volume-Angaben fehlen oder sind unplausibel")
		}
		w.chunkSize = spc * bps
		sort.Slice(secs, func(a, b int) bool { return secs[a].start < secs[b].start })
		for _, t := range tables {
			th := make([]byte, 24)
			if err := readFull(cur, th, t+76); err != nil {
				return nil, err
			}
			n := int64(le32(th, 0))
			base := int64(le64(th, 8))
			if n <= 0 || n > 1<<24 {
				continue
			}
			raw := make([]byte, 4*n)
			if err := readFull(cur, raw, t+76+24); err != nil {
				return nil, err
			}
			offs := make([]int64, n)
			comp := make([]bool, n)
			for i := range offs {
				e := le32(raw, 4*i)
				comp[i] = e&0x80000000 != 0
				offs[i] = base + int64(e&0x7FFFFFFF)
			}
			for i := range offs {
				end := int64(-1)
				if i+1 < len(offs) {
					end = offs[i+1]
				} else {
					for _, s := range secs {
						if s.start < offs[i] && offs[i] < s.end {
							end = s.end
						}
					}
					if end < 0 {
						end = t
					}
				}
				w.chunks = append(w.chunks, ewfChunk{f: cur, off: offs[i], end: end, compressed: comp[i]})
			}
		}
		if done {
			break
		}
		if !next {
			return nil, fmt.Errorf("Segment %d endet ohne 'next'/'done' – Image unvollständig", seg)
		}
	}
	if sectors <= 0 {
		sectors = int64(len(w.chunks)) * spc
	}
	d.size = sectors * bps
	d.sector = int(bps)
	d.Info = fmt.Sprintf("EnCase E01, %d Chunks à %d KiB", len(w.chunks), w.chunkSize>>10)
	return d, nil
}

func (w *ewf) readAt(p []byte, off int64) error {
	return splitBlocks(p, off, w.chunkSize, func(c, in int64, q []byte) error {
		if c >= int64(len(w.chunks)) {
			zero(q)
			return nil
		}
		ch := w.chunks[c]
		if !ch.compressed && int64(len(q)) < w.chunkSize {
			return readFull(ch.f, q, ch.off+in)
		}
		data := w.cache.get(c)
		if data == nil {
			var err error
			if data, err = ch.read(w.chunkSize); err != nil {
				return fmt.Errorf("E01: beschädigter Chunk %d: %v", c, err)
			}
			w.cache.put(c, data)
		}
		copy(q, data[in:])
		return nil
	})
}

var errChunkSum = errors.New("Prüfsumme stimmt nicht")

// read liest einen ganzen Chunk und prüft ihn. Der letzte darf kürzer sein, der Rest ist dann Null.
func (ch *ewfChunk) read(size int64) ([]byte, error) {
	l := ch.end - ch.off
	if l <= 0 || l > 2*size+1024 {
		return nil, fmt.Errorf("Länge %d", l)
	}
	raw := make([]byte, l)
	if err := readFull(ch.f, raw, ch.off); err != nil {
		return nil, err
	}
	data := make([]byte, size)
	if !ch.compressed {
		copy(data, raw)
		if l < size { // letzter Chunk: samt seiner Prüfsumme gelesen, dahinter liegt nichts mehr
			return data, nil
		}
		if l == size+4 && adler32.Checksum(raw[:size]) != le32(raw, int(size)) {
			return nil, errChunkSum
		}
		return data, nil
	}
	return data, inflateAll(raw, data)
}

// inflateAll entpackt den zlib-Strom z nach data und prüft ihn bis zum Ende.
func inflateAll(z, data []byte) error {
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		return err
	}
	for n := 0; ; {
		var k int
		if n < len(data) {
			k, err = zr.Read(data[n:])
		} else {
			var rest [1]byte
			if k, err = zr.Read(rest[:]); k > 0 {
				return errors.New("Inhalt zu lang")
			}
		}
		n += k
		if err == io.EOF {
			return nil // Prüfsumme des Stroms stimmt
		}
		if err != nil {
			return err
		}
	}
}
