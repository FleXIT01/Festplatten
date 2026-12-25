// Package udf liest UDF-Dateisysteme (ECMA-167 / OSTA UDF 1.02–2.01), wie sie
// auf Windows-Installations-ISOs und vielen DVDs verwendet werden. Nur lesend,
// robust gegen beschädigte Strukturen (Grenzen, Zyklen, Größen).
package udf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/flexit01/festplatten/internal/num"
)

const sector = 2048

// ReaderAt ist die Datenquelle (ISO-Datei, Laufwerk).
type ReaderAt interface {
	ReadAt(p []byte, off int64) (int, error)
}

// FS ist ein geöffnetes UDF-Dateisystem.
type FS struct {
	r         ReaderAt
	bs        int64
	partStart map[uint16]int64 // Partitionsnummer → Startsektor
	maps      []uint16         // Partitionsreferenz → Partitionsnummer
	root      longAD
	Label     string
	count     int
}

type longAD struct {
	length uint32
	lbn    uint32
	part   uint16
}

type extent struct {
	off    int64 // logischer Offset in der Datei
	length int64
	pos    int64 // absolute Byteposition (-1 = Lücke/Nullen)
}

// Entry ist eine Datei oder ein Ordner.
type Entry struct {
	Path string
	Dir  bool
	Size int64
	exts []extent
	data []byte // eingebettete Daten
}

func le16(b []byte, o int) uint16 { return binary.LittleEndian.Uint16(b[o:]) }
func le32(b []byte, o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
func le64(b []byte, o int) uint64 { return binary.LittleEndian.Uint64(b[o:]) }

func (f *FS) readAt(off int64, n int) ([]byte, error) {
	if n < 0 || n > 1<<26 {
		return nil, errors.New("udf: unplausible Länge")
	}
	b := make([]byte, n)
	k, err := f.r.ReadAt(b, off)
	if k < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

// tagOK prüft Kennung und Prüfsumme eines Deskriptor-Tags.
func tagOK(b []byte, id uint16) bool {
	if len(b) < 16 || le16(b, 0) != id {
		return false
	}
	var sum byte
	for i := 0; i < 16; i++ {
		if i != 4 {
			sum += b[i]
		}
	}
	return sum == b[4]
}

// Is prüft schnell, ob r ein UDF-Dateisystem enthält.
func Is(r ReaderAt) bool {
	b := make([]byte, sector)
	if n, _ := r.ReadAt(b, 256*sector); n < sector {
		return false
	}
	return tagOK(b, 2)
}

// Open öffnet das UDF-Dateisystem.
func Open(r ReaderAt) (*FS, error) {
	f := &FS{r: r, bs: sector, partStart: map[uint16]int64{}}
	avdp, err := f.readAt(256*sector, sector)
	if err != nil || !tagOK(avdp, 2) {
		return nil, errors.New("kein UDF-Dateisystem (Anker fehlt)")
	}
	vdsLen, vdsLoc := int64(le32(avdp, 16)), int64(le32(avdp, 20))
	if vdsLen > 64*sector {
		vdsLen = 64 * sector
	}
	var fsd longAD
	haveLVD := false
	for p := int64(0); p < vdsLen; p += sector {
		b, err := f.readAt((vdsLoc*sector)+p, sector)
		if err != nil {
			break
		}
		switch {
		case tagOK(b, 5): // Partition Descriptor
			f.partStart[le16(b, 22)] = int64(le32(b, 188))
		case tagOK(b, 6) && !haveLVD: // Logical Volume Descriptor
			haveLVD = true
			f.bs = int64(le32(b, 212))
			f.Label = dstring(b[84:212])
			fsd = longAD{le32(b, 248), le32(b, 252), le16(b, 256)}
			n := num.Len(le32(b, 268))
			mt := num.Len(le32(b, 264))
			if 440+mt > len(b) {
				mt = len(b) - 440
			}
			for i, o := 0, 440; i < n && o+2 <= 440+mt; i++ {
				typ, l := b[o], int(b[o+1])
				if l < 2 {
					break
				}
				if typ == 1 && o+6 <= len(b) {
					f.maps = append(f.maps, le16(b, o+4))
				} else {
					f.maps = append(f.maps, 0xFFFF) // nicht unterstützt (virtuell, sparable, Metadaten)
				}
				o += l
			}
		case tagOK(b, 8): // Terminating Descriptor
			p = vdsLen
		}
	}
	if !haveLVD || f.bs != sector || len(f.maps) == 0 {
		return nil, errors.New("UDF: Volume-Beschreibung fehlt oder nicht unterstützt")
	}
	b, err := f.readAt(f.blockPos(fsd.part, fsd.lbn), sector)
	if err != nil || !tagOK(b, 256) {
		return nil, errors.New("UDF: File Set Descriptor nicht gefunden (UDF 2.50+ mit Metadatenpartition wird nicht unterstützt)")
	}
	f.root = longAD{le32(b, 400), le32(b, 404), le16(b, 408)}
	return f, nil
}

func (f *FS) blockPos(ref uint16, lbn uint32) int64 {
	if int(ref) >= len(f.maps) {
		return -1
	}
	start, ok := f.partStart[f.maps[ref]]
	if !ok {
		return -1
	}
	return (start + int64(lbn)) * f.bs
}

// fileEntry liest einen (Extended) File Entry und liefert Typ, Größe und Extents.
func (f *FS) fileEntry(ad longAD) (dir bool, size int64, exts []extent, data []byte, err error) {
	pos := f.blockPos(ad.part, ad.lbn)
	if pos < 0 {
		return false, 0, nil, nil, errors.New("ungültige Partition")
	}
	b, err := f.readAt(pos, sector)
	if err != nil {
		return false, 0, nil, nil, err
	}
	var lea, lad, adOff int
	switch {
	case tagOK(b, 261):
		size = int64(le64(b, 56))
		lea, lad = num.Len(le32(b, 168)), num.Len(le32(b, 172))
		adOff = 176
	case tagOK(b, 266):
		size = int64(le64(b, 56))
		lea, lad = num.Len(le32(b, 208)), num.Len(le32(b, 212))
		adOff = 216
	default:
		return false, 0, nil, nil, errors.New("kein File Entry")
	}
	dir = b[27] == 4
	if size < 0 || lea < 0 || lad < 0 || lea > len(b)-adOff || lad > len(b)-adOff-lea { // so auch auf 32 Bit ohne Überlauf
		return false, 0, nil, nil, errors.New("File Entry beschädigt")
	}
	ads := b[adOff+lea : adOff+lea+lad]
	switch le16(b, 34) & 7 {
	case 3: // eingebettet
		if int64(len(ads)) < size {
			size = int64(len(ads))
		}
		return dir, size, nil, append([]byte(nil), ads[:size]...), nil
	case 0: // short_ad
		var off int64
		for depth := 0; depth < 64; depth++ {
			cont := false
			for i := 0; i+8 <= len(ads); i += 8 {
				l, typ := int64(le32(ads, i)&0x3FFFFFFF), le32(ads, i)>>30
				if l == 0 {
					break
				}
				p := f.blockPos(ad.part, le32(ads, i+4))
				if typ == 3 { // Fortsetzung der Allokationsdeskriptoren
					nb, err := f.readAt(p, int(min64(l, sector)))
					if err != nil || len(nb) < 24 {
						return dir, size, exts, nil, errors.New("Fortsetzung beschädigt")
					}
					ads = contADs(nb)
					cont = true
					break
				}
				if typ != 0 {
					p = -1
				}
				exts = append(exts, extent{off, l, p})
				off += l
			}
			if !cont {
				break
			}
		}
	case 1: // long_ad
		var off int64
		for depth := 0; depth < 64; depth++ {
			cont := false
			for i := 0; i+16 <= len(ads); i += 16 {
				l, typ := int64(le32(ads, i)&0x3FFFFFFF), le32(ads, i)>>30
				if l == 0 {
					break
				}
				p := f.blockPos(le16(ads, i+8), le32(ads, i+4))
				if typ == 3 {
					nb, err := f.readAt(p, int(min64(l, sector)))
					if err != nil || len(nb) < 24 {
						return dir, size, exts, nil, errors.New("Fortsetzung beschädigt")
					}
					ads = contADs(nb)
					cont = true
					break
				}
				if typ != 0 {
					p = -1
				}
				exts = append(exts, extent{off, l, p})
				off += l
			}
			if !cont {
				break
			}
		}
	default:
		return dir, size, nil, nil, errors.New("Allokationsart nicht unterstützt")
	}
	return dir, size, exts, nil, nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// dstring dekodiert einen OSTA-CS0-String (Byte 0: 8 = Latin-1, 16 = UTF-16BE).
func dstring(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	// d-string mit Längenbyte am Ende (feste Feldgröße)
	if l := int(b[len(b)-1]); l > 0 && l < len(b) && (b[0] == 8 || b[0] == 16) {
		b = b[:l]
	}
	return ident(b)
}

func ident(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case 16:
		var u []uint16
		for i := 1; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00")
	default:
		// Latin-1 laut Norm; manche Werkzeuge schreiben dort UTF-8 hinein
		if hasHigh(b[1:]) && utf8.Valid(b[1:]) {
			return strings.TrimRight(string(b[1:]), "\x00")
		}
		r := make([]rune, 0, len(b)-1)
		for _, c := range b[1:] {
			r = append(r, rune(c))
		}
		return strings.TrimRight(string(r), "\x00")
	}
}

// Files liefert alle Dateien und Ordner (Pfade mit '/', ohne führenden).
func (f *FS) Files() ([]*Entry, error) {
	var out []*Entry
	seen := map[int64]bool{}
	var walk func(ad longAD, path string, depth int) error
	walk = func(ad longAD, path string, depth int) error {
		if depth > 64 {
			return errors.New("UDF: Verzeichnistiefe zu groß")
		}
		pos := f.blockPos(ad.part, ad.lbn)
		if seen[pos] {
			return nil
		}
		seen[pos] = true
		_, size, exts, data, err := f.fileEntry(ad)
		if err != nil {
			return fmt.Errorf("%s: %v", path, err)
		}
		if size > 64<<20 {
			return fmt.Errorf("%s: Verzeichnis unplausibel groß", path)
		}
		if data == nil {
			data = make([]byte, size)
			e := &Entry{Size: size, exts: exts}
			if _, err := f.Open(e).ReadAt(data, 0); err != nil && err != io.EOF {
				return err
			}
		}
		for p := 0; p+38 <= len(data); {
			if !tagOK(data[p:], 257) {
				break
			}
			ch, lfi := data[p+18], int(data[p+19])
			icb := longAD{le32(data, p+20), le32(data, p+24), le16(data, p+28)}
			liu := int(le16(data, p+36))
			n := 38 + liu + lfi
			if p+n > len(data) {
				break
			}
			name := ident(data[p+38+liu : p+n])
			p += (n + 3) &^ 3
			if ch&8 != 0 || ch&4 != 0 || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
				continue // Elternverweis, gelöscht oder unzulässig
			}
			full := name
			if path != "" {
				full = path + "/" + name
			}
			if len(out) > 1_000_000 {
				return errors.New("UDF: zu viele Einträge")
			}
			isDir, sz, ex, emb, err := f.fileEntry(icb)
			if err != nil {
				return fmt.Errorf("%s: %v", full, err)
			}
			out = append(out, &Entry{Path: full, Dir: isDir || ch&2 != 0, Size: sz, exts: ex, data: emb})
			if isDir || ch&2 != 0 {
				if err := walk(icb, full, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(f.root, "", 0); err != nil {
		return out, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	f.count = len(out)
	return out, nil
}

// Open liefert einen ReaderAt über den Dateiinhalt.
func (f *FS) Open(e *Entry) io.ReaderAt { return &fileReader{f: f, e: e} }

type fileReader struct {
	f *FS
	e *Entry
}

func (r *fileReader) ReadAt(p []byte, off int64) (int, error) {
	e := r.e
	if off >= e.Size {
		return 0, io.EOF
	}
	n := len(p)
	if off+int64(n) > e.Size {
		n = int(e.Size - off)
	}
	if e.data != nil {
		copy(p, e.data[off:off+int64(n)])
	} else {
		for i := 0; i < n; i++ {
			p[i] = 0
		}
		end := off + int64(n)
		i := sort.Search(len(e.exts), func(i int) bool { return e.exts[i].off+e.exts[i].length > off })
		for ; i < len(e.exts) && e.exts[i].off < end; i++ {
			x := e.exts[i]
			lo, hi := off, end
			if x.off > lo {
				lo = x.off
			}
			if x.off+x.length < hi {
				hi = x.off + x.length
			}
			if lo >= hi || x.pos < 0 {
				continue
			}
			k, err := r.f.r.ReadAt(p[lo-off:hi-off], x.pos+(lo-x.off))
			if int64(k) < hi-lo {
				if err == nil {
					err = io.ErrUnexpectedEOF
				}
				return int(lo-off) + k, err
			}
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func hasHigh(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return true
		}
	}
	return false
}

// contADs liefert die Allokationsdeskriptoren eines Fortsetzungsblocks (Kopf 24 Byte, Länge bei 20).
// Die Länge wird auf den gelesenen Block begrenzt; auf 32 Bit kann int(uint32) negativ werden.
func contADs(nb []byte) []byte {
	l := num.Len(le32(nb, 20))
	if l < 0 || l > len(nb)-24 {
		l = len(nb) - 24
	}
	return nb[24 : 24+l]
}
