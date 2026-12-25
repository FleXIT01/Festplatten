package vdisk

import (
	"bytes"
	"compress/bzip2"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flexit01/festplatten/internal/lzfse"
	"github.com/flexit01/festplatten/internal/num"
	"github.com/flexit01/festplatten/internal/xz"
)

// DMG (Apple UDIF): blockweise komprimierte Abbilder (UDZO zlib, UDBZ bzip2,
// ULFO LZFSE, ULMO xz/LZMA, UDRW/UDRO roh, ADC bei alten Abbildern).
type dmg struct {
	f      io.ReaderAt
	chunks []dmgChunk
	cache  *blockCache
}

type dmgChunk struct {
	typ        uint32
	start, cnt int64 // Sektoren im Abbild
	off, len   int64 // Datei-Offset und Länge der (komprimierten) Daten
}

const (
	dmgZero   = 0x00000000
	dmgRaw    = 0x00000001
	dmgIgnore = 0x00000002
	dmgADC    = 0x80000004
	dmgZlib   = 0x80000005
	dmgBzip2  = 0x80000006
	dmgLZFSE  = 0x80000007
	dmgLZMA   = 0x80000008
	dmgEnd    = 0xFFFFFFFF
	dmgCmt    = 0x7FFFFFFE
)

func isDMG(f io.ReaderAt, size int64) bool {
	if size < 512 {
		return false
	}
	t := make([]byte, 512)
	k, _ := f.ReadAt(t, size-512)
	return k == 512 && string(t[:4]) == "koly" && binary.BigEndian.Uint32(t[8:]) == 512
}

// xmlNode ist ein beliebiger Plist-Knoten (resource-fork → blkx → [ {Data, Name} ]).
type xmlNode struct {
	XMLName xml.Name
	Content string    `xml:",chardata"`
	Nodes   []xmlNode `xml:",any"`
}

func dmgBlkx(x []byte) ([][]byte, []string, error) {
	var root xmlNode
	if err := xml.Unmarshal(x, &root); err != nil {
		return nil, nil, fmt.Errorf("DMG-Plist: %v", err)
	}
	var datas [][]byte
	var names []string
	// Tiefensuche nach <key>blkx</key><array>…</array>
	var walk func(n *xmlNode, depth int)
	walk = func(n *xmlNode, depth int) {
		if depth > 16 {
			return
		}
		for i := 0; i < len(n.Nodes); i++ {
			c := &n.Nodes[i]
			if c.XMLName.Local == "key" && strings.TrimSpace(c.Content) == "blkx" && i+1 < len(n.Nodes) && n.Nodes[i+1].XMLName.Local == "array" {
				for _, d := range n.Nodes[i+1].Nodes {
					if d.XMLName.Local != "dict" {
						continue
					}
					var data []byte
					name := ""
					for j := 0; j+1 < len(d.Nodes); j++ {
						k := strings.TrimSpace(d.Nodes[j].Content)
						v := d.Nodes[j+1]
						if d.Nodes[j].XMLName.Local != "key" {
							continue
						}
						switch k {
						case "Data":
							s := strings.Map(func(r rune) rune {
								if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
									return -1
								}
								return r
							}, v.Content)
							data, _ = base64.StdEncoding.DecodeString(s)
						case "Name", "CFName":
							name = strings.TrimSpace(v.Content)
						}
					}
					if data != nil {
						datas = append(datas, data)
						names = append(names, name)
					}
				}
				return
			}
			walk(c, depth+1)
		}
	}
	walk(&root, 0)
	if len(datas) == 0 {
		return nil, nil, errors.New("DMG ohne blkx-Tabellen")
	}
	return datas, names, nil
}

func openDMG(path string, f *os.File, fsize int64) (dev *Device, err error) {
	t := make([]byte, 512)
	if err := readFull(f, t, fsize-512); err != nil {
		return nil, err
	}
	be64 := func(o int) int64 { return int64(binary.BigEndian.Uint64(t[o:])) }
	dataFork := be64(24)
	xmlOff, xmlLen := be64(216), be64(224)
	var src io.ReaderAt = f
	var xmlFile io.ReaderAt = f
	xmlSize := fsize
	srcSize := fsize
	var extra []io.Closer
	segmented := false
	if sc := num.Len(binary.BigEndian.Uint32(t[60:])); sc > 1 {
		// mehrteilig (hdiutil segment): NAME.dmg, NAME.002.dmgpart, …; die Datenbereiche
		// aller Segmente bilden eine fortlaufende Datenspur (RunningDataForkOffset)
		if sc > 999 || binary.BigEndian.Uint32(t[56:]) != 1 {
			return nil, errors.New("mehrteiliges DMG: bitte das erste Segment (.dmg) öffnen")
		}
		ms, serr := openDMGSegments(path, f, fsize, t, sc)
		if serr != nil {
			return nil, serr
		}
		for _, x := range ms.files {
			extra = append(extra, x)
		}
		defer func() { // bei Fehlern Segmentdateien wieder schließen
			if err != nil {
				for _, x := range extra {
					x.Close()
				}
			}
		}()
		src, srcSize, segmented = ms, ms.size, true
		dataFork = 0
		if ms.xmlF == nil {
			return nil, errors.New("mehrteiliges DMG ohne XML-Tabelle")
		}
		xmlFile, xmlOff, xmlLen = ms.xmlF, ms.xmlOff, ms.xmlLen
		xmlSize = xmlOff + xmlLen
	}
	if xmlLen <= 0 || xmlLen > 64<<20 || xmlOff < 0 || xmlOff+xmlLen > xmlSize {
		return nil, errors.New("DMG ohne gültige XML-Tabelle (sehr alte NDIF-Abbilder werden nicht unterstützt)")
	}
	x := make([]byte, xmlLen)
	if err := readFull(xmlFile, x, xmlOff); err != nil {
		return nil, err
	}
	blkx, names, err := dmgBlkx(x)
	if err != nil {
		return nil, err
	}
	d := &dmg{f: src, cache: newCache(16)}
	var total int64
	kinds := map[string]bool{}
	for bi, m := range blkx {
		if len(m) < 204 || string(m[:4]) != "mish" {
			continue
		}
		mstart := int64(binary.BigEndian.Uint64(m[8:]))
		mdata := int64(binary.BigEndian.Uint64(m[24:]))
		n := num.Len(binary.BigEndian.Uint32(m[200:]))
		if n > (len(m)-204)/40 {
			return nil, fmt.Errorf("DMG: Blocktabelle %q beschädigt", names[bi])
		}
		for i := 0; i < n; i++ {
			c := m[204+40*i:]
			ch := dmgChunk{typ: binary.BigEndian.Uint32(c), start: mstart + int64(binary.BigEndian.Uint64(c[8:])),
				cnt: int64(binary.BigEndian.Uint64(c[16:])), off: dataFork + mdata + int64(binary.BigEndian.Uint64(c[24:])), len: int64(binary.BigEndian.Uint64(c[32:]))}
			if ch.typ == dmgEnd || ch.typ == dmgCmt || ch.cnt == 0 {
				continue
			}
			if ch.cnt < 0 || ch.cnt > 1<<24 || (ch.typ != dmgZero && ch.typ != dmgIgnore && ch.cnt > 1<<17) || ch.start < 0 || ch.len < 0 || ch.len > 64<<20 || ch.off+ch.len > srcSize {
				return nil, fmt.Errorf("DMG: Block %d unplausibel", i)
			}
			switch ch.typ {
			case dmgZlib:
				kinds["zlib"] = true
			case dmgBzip2:
				kinds["bzip2"] = true
			case dmgLZFSE:
				kinds["LZFSE"] = true
			case dmgADC:
				kinds["ADC"] = true
			case dmgLZMA:
				kinds["LZMA"] = true
			case dmgRaw:
				kinds["roh"] = true
			}
			d.chunks = append(d.chunks, ch)
			if e := ch.start + ch.cnt; e > total {
				total = e
			}
		}
	}
	if len(d.chunks) == 0 {
		return nil, errors.New("DMG ohne Datenblöcke")
	}
	sort.Slice(d.chunks, func(i, j int) bool { return d.chunks[i].start < d.chunks[j].start })
	if sc := be64(492); sc > total {
		total = sc
	}
	var ks []string
	for k := range kinds {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	dev = &Device{kind: "DMG", size: total * 512, r: d, Info: fmt.Sprintf("Apple-DMG (UDIF), %d Blöcke, %s", len(d.chunks), strings.Join(ks, "/")), files: extra}
	if segmented {
		dev.Info += fmt.Sprintf(", %d Segmente", len(extra)+1)
		// Plausibilitätsprüfung: die ersten komprimierten Blöcke müssen sich entpacken lassen
		checked := 0
		for i, c := range d.chunks {
			if c.typ != dmgZlib && c.typ != dmgBzip2 && c.typ != dmgLZFSE && c.typ != dmgLZMA && c.typ != dmgADC {
				continue
			}
			if _, err := d.chunk(i); err != nil {
				return nil, fmt.Errorf("mehrteiliges DMG: Segmentaufbau nicht erkannt (%v)", err)
			}
			if checked++; checked >= 4 {
				break
			}
		}
	}
	return dev, nil
}

func (d *dmg) chunk(i int) ([]byte, error) {
	if b := d.cache.get(int64(i)); b != nil {
		return b, nil
	}
	c := d.chunks[i]
	want := int(c.cnt * 512)
	var out []byte
	var err error
	switch c.typ {
	case dmgZero, dmgIgnore:
		out = make([]byte, want)
	default:
		raw := make([]byte, c.len)
		if err := readData(d.f, raw, c.off); err != nil {
			return nil, err
		}
		switch c.typ {
		case dmgRaw:
			out = raw
		case dmgZlib:
			out = make([]byte, want)
			err = inflateAll(raw, out)
		case dmgBzip2:
			out, err = io.ReadAll(io.LimitReader(bzip2.NewReader(bytes.NewReader(raw)), int64(want)+1)) // ein Byte mehr: erst am Ende wird die Prüfsumme verglichen
		case dmgLZFSE:
			out, err = lzfse.Decode(raw, want)
		case dmgADC:
			out, err = adcDecode(raw, want)
		case dmgLZMA:
			out, err = xz.Decode(raw, want)
		default:
			return nil, fmt.Errorf("DMG-Blocktyp 0x%08X nicht unterstützt", c.typ)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("DMG-Block bei Sektor %d: %v", c.start, err)
	}
	if len(out) < want {
		return nil, fmt.Errorf("DMG-Block bei Sektor %d: %v", c.start, io.ErrUnexpectedEOF)
	}
	out = out[:want]
	d.cache.put(int64(i), out)
	return out, nil
}

func (d *dmg) readAt(p []byte, off int64) error {
	for len(p) > 0 {
		sec := off / 512
		i := sort.Search(len(d.chunks), func(i int) bool { return d.chunks[i].start+d.chunks[i].cnt > sec })
		if i >= len(d.chunks) || d.chunks[i].start > sec { // Lücke: Nullen
			n := int64(len(p))
			if i < len(d.chunks) {
				if g := d.chunks[i].start*512 - off; g < n {
					n = g
				}
			}
			zero(p[:n])
			p, off = p[n:], off+n
			continue
		}
		c := d.chunks[i]
		if c.typ == dmgZero || c.typ == dmgIgnore { // große Nullbereiche nicht im Speicher anlegen
			n := (c.start+c.cnt)*512 - off
			if n > int64(len(p)) {
				n = int64(len(p))
			}
			zero(p[:n])
			p, off = p[n:], off+n
			continue
		}
		b, err := d.chunk(i)
		if err != nil {
			return err
		}
		in := off - c.start*512
		n := copy(p, b[in:])
		p, off = p[n:], off+int64(n)
	}
	return nil
}

// adcDecode dekomprimiert Apple Data Compression (ältere DMGs).
func adcDecode(in []byte, max int) ([]byte, error) {
	out := make([]byte, 0, max)
	for i := 0; i < len(in) && len(out) < max; {
		c := in[i]
		switch {
		case c&0x80 != 0: // Literale
			n := int(c&0x7F) + 1
			if i+1+n > len(in) {
				return out, errors.New("ADC beschädigt")
			}
			out = append(out, in[i+1:i+1+n]...)
			i += 1 + n
		case c&0x40 != 0: // 3-Byte-Kopie
			if i+3 > len(in) {
				return out, errors.New("ADC beschädigt")
			}
			n, d := int(c&0x3F)+4, int(in[i+1])<<8|int(in[i+2])
			if d+1 > len(out) {
				return out, errors.New("ADC-Distanz ungültig")
			}
			for k := 0; k < n; k++ {
				out = append(out, out[len(out)-d-1])
			}
			i += 3
		default: // 2-Byte-Kopie
			if i+2 > len(in) {
				return out, errors.New("ADC beschädigt")
			}
			n, d := int(c>>2&0x0F)+3, int(c&3)<<8|int(in[i+1])
			if d+1 > len(out) {
				return out, errors.New("ADC-Distanz ungültig")
			}
			for k := 0; k < n; k++ {
				out = append(out, out[len(out)-d-1])
			}
			i += 2
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out, nil
}

// dmgSegments bildet die Datenbereiche aller Segmente auf eine fortlaufende Spur ab.
type dmgSegments struct {
	segs   []dmgSeg
	files  []*os.File
	size   int64
	xmlF   io.ReaderAt // Segment mit der XML-Tabelle
	xmlOff int64
	xmlLen int64
}

type dmgSeg struct {
	f            io.ReaderAt
	run, off, ln int64 // Position in der Spur, Offset in der Datei, Länge
}

func openDMGSegments(path string, first *os.File, fsize int64, koly []byte, count int) (res *dmgSegments, err error) {
	ms := &dmgSegments{}
	defer func() {
		if err != nil {
			for _, f := range ms.files {
				f.Close()
			}
		}
	}()
	base := strings.TrimSuffix(path, filepath.Ext(path))
	add := func(f io.ReaderAt, size int64, t []byte, n int) error {
		if string(t[:4]) != "koly" {
			return fmt.Errorf("Segment %d: kein koly-Trailer", n)
		}
		if got := num.Len(binary.BigEndian.Uint32(t[56:])); got != n {
			return fmt.Errorf("Segment %d meldet Nummer %d", n, got)
		}
		s := dmgSeg{f: f, run: int64(binary.BigEndian.Uint64(t[16:])), off: int64(binary.BigEndian.Uint64(t[24:])), ln: int64(binary.BigEndian.Uint64(t[32:]))}
		if s.run < 0 || s.off < 0 || s.ln < 0 || s.off+s.ln > size {
			return fmt.Errorf("Segment %d: Datenbereich unplausibel", n)
		}
		if xl := int64(binary.BigEndian.Uint64(t[224:])); xl > 0 && ms.xmlF == nil {
			ms.xmlF, ms.xmlOff, ms.xmlLen = f, int64(binary.BigEndian.Uint64(t[216:])), xl
		}
		if e := s.run + s.ln; e > ms.size {
			ms.size = e
		}
		ms.segs = append(ms.segs, s)
		return nil
	}
	if err := add(first, fsize, koly, 1); err != nil {
		return nil, err
	}
	for n := 2; n <= count; n++ {
		name := fmt.Sprintf("%s.%03d.dmgpart", base, n)
		sf, err := os.Open(name)
		if err != nil {
			return nil, fmt.Errorf("Segment %s fehlt: %v", filepath.Base(name), err)
		}
		ms.files = append(ms.files, sf)
		st, _ := sf.Stat()
		t := make([]byte, 512)
		if st.Size() < 512 || readFull(sf, t, st.Size()-512) != nil {
			return nil, fmt.Errorf("Segment %s zu kurz", filepath.Base(name))
		}
		if err := add(sf, st.Size(), t, n); err != nil {
			return nil, err
		}
	}
	sort.Slice(ms.segs, func(i, j int) bool { return ms.segs[i].run < ms.segs[j].run })
	return ms, nil
}

func (m *dmgSegments) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		pos := off + int64(n)
		i := sort.Search(len(m.segs), func(i int) bool { return m.segs[i].run+m.segs[i].ln > pos })
		if i >= len(m.segs) || m.segs[i].run > pos {
			return n, io.EOF
		}
		s := m.segs[i]
		k := int64(len(p) - n)
		if r := s.run + s.ln - pos; k > r {
			k = r
		}
		got, err := s.f.ReadAt(p[n:n+int(k)], s.off+pos-s.run)
		n += got
		if err != nil && int64(got) < k {
			return n, err
		}
	}
	return n, nil
}
