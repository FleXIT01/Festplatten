package fsx

// SquashFS 4.0 (Live-Sticks, Snaps, AppImages, Router): nur lesend. Gelöschte Dateien gibt es dort nicht.
// Aufbau: Kopf, gepackte Datenblöcke, dann die Tabellen mit Inodes, Verzeichnissen und Fragmenten – diese
// Tabellen liegen in gepackten Stücken zu höchstens 8 KiB („Metadaten“).

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"

	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

const (
	squashMetaSize    = 8192
	squashStored      = 1 << 24 // Größenfeld eines Datenblocks: nicht gepackt
	squashOptions     = 0x0400  // Kopf: hinter ihm stehen Angaben zum Packverfahren
	squashNoFragment  = 0xFFFFFFFF
	squashMaxBlocks   = 1 << 22 // Blöcke je Datei
	squashMaxSize     = 1 << 40
	squashMaxDir      = 16 << 20
	squashMaxDepth    = 64
	squashMaxEntries  = 1000000
	squashMetaCached  = 1024
	squashMaxLinkName = 4096
)

// SquashFS ist ein geöffnetes SquashFS-Abbild.
type SquashFS struct {
	r         ReaderAt
	off       int64
	comp      uint16
	block     int64
	root      uint64
	frags     uint32
	inodes    int64
	dirs      int64
	fragTable int64
	meta      map[int64]squashMeta

	// Unlesbar nennt nach List die Ordner, in denen Einträge fehlen können.
	Unlesbar []string
	// XZFilter: beim Packen war ein xz-Zusatzfilter (BCJ) erlaubt, den fpt nicht kann (alle außer x86).
	XZFilter bool
	// FilterFehlt: ein Stück ließ sich deswegen wirklich nicht entpacken.
	FilterFehlt error
}

type squashMeta struct {
	data []byte
	next int64
}

var errSquash = errors.New("SquashFS: Daten beschädigt")

// OpenSquashFS öffnet ein SquashFS-Abbild ab off.
func OpenSquashFS(r ReaderAt, off int64) (*SquashFS, error) {
	sb := make([]byte, 96)
	if _, err := r.ReadAt(sb, off); err != nil {
		return nil, fmt.Errorf("SquashFS: Kopf nicht lesbar: %w", err)
	}
	if string(sb[:4]) != "hsqs" {
		return nil, errors.New("kein SquashFS-Dateisystem")
	}
	if major, minor := le16(sb, 28), le16(sb, 30); major != 4 || minor != 0 {
		return nil, fmt.Errorf("SquashFS: Version %d.%d wird nicht unterstützt (nur 4.0)", major, minor)
	}
	f := &SquashFS{r: r, off: off, block: int64(le32(sb, 12)), frags: le32(sb, 16), comp: le16(sb, 20), root: le64(sb, 32), meta: map[int64]squashMeta{}}
	if f.block < 4096 || f.block > 1<<20 || f.block&(f.block-1) != 0 {
		return nil, fmt.Errorf("SquashFS: Blockgröße %d nicht möglich", f.block)
	}
	if f.comp < 1 || f.comp > 6 {
		return nil, fmt.Errorf("SquashFS: unbekanntes Packverfahren %d", f.comp)
	}
	for _, t := range []struct {
		dst *int64
		v   uint64
	}{{&f.inodes, le64(sb, 64)}, {&f.dirs, le64(sb, 72)}, {&f.fragTable, le64(sb, 80)}} {
		if t.v > 1<<62 && !(t.dst == &f.fragTable && f.frags == 0) {
			return nil, errSquash
		}
		*t.dst = int64(t.v)
	}
	f.XZFilter = f.comp == 4 && le16(sb, 24)&squashOptions != 0 && f.otherFilter()
	return f, nil
}

// otherFilter liest die Angaben zum Packverfahren hinter dem Kopf: Wörterbuchgröße und erlaubte Filter,
// je ein Bit (Bit 0 ist x86).
func (f *SquashFS) otherFilter() bool {
	m, err := f.metaBlock(96)
	return err == nil && len(m.data) >= 8 && le32(m.data, 4)&^1 != 0
}

// Kind nennt das Dateisystem.
func (f *SquashFS) Kind() string { return "squashfs" }

// unpack entpackt src mit dem Verfahren des Abbilds, höchstens limit Bytes.
func (f *SquashFS) unpack(src []byte, limit int) (out []byte, err error) {
	switch f.comp {
	case 1:
		var zr io.ReadCloser
		if zr, err = zlib.NewReader(bytes.NewReader(src)); err == nil {
			out, err = io.ReadAll(io.LimitReader(zr, int64(limit)+1))
		}
	case 2:
		out, err = xz.DecodeLZMA(src, limit)
	case 3:
		out, err = lzo1xDecompress(src, limit)
	case 4:
		out, err = xz.Decode(src, limit)
		if isFilterError(err) {
			f.FilterFehlt = err
		}
	case 5:
		out, err = lz4Raw(src, limit)
	case 6:
		out, err = zstd.Decode(src, limit)
	}
	if err == nil && len(out) > limit {
		err = errSquash
	}
	return out, err
}

func isFilterError(err error) bool {
	var fe *xz.FilterError
	return errors.As(err, &fe)
}

// readAt liest genau n Bytes ab pos (vom Anfang des Dateisystems).
func (f *SquashFS) readAt(pos int64, n int) ([]byte, error) {
	if pos < 0 || pos > 1<<62 {
		return nil, errSquash
	}
	b := make([]byte, n)
	if got, err := f.r.ReadAt(b, f.off+pos); got < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

// metaBlock liefert das Metadaten-Stück an der Stelle pos und die Stelle des nächsten.
func (f *SquashFS) metaBlock(pos int64) (squashMeta, error) {
	if m, ok := f.meta[pos]; ok {
		return m, nil
	}
	h, err := f.readAt(pos, 2)
	if err != nil {
		return squashMeta{}, err
	}
	size := int(le16(h, 0) & 0x7FFF)
	if size == 0 || size > squashMetaSize {
		return squashMeta{}, errSquash
	}
	data, err := f.readAt(pos+2, size)
	if err == nil && le16(h, 0)&0x8000 == 0 {
		data, err = f.unpack(data, squashMetaSize)
	}
	if err != nil {
		return squashMeta{}, err
	}
	m := squashMeta{data, pos + 2 + int64(size)}
	if len(f.meta) >= squashMetaCached {
		f.meta = map[int64]squashMeta{}
	}
	f.meta[pos] = m
	return m, nil
}

// squashCursor liest Metadaten über die Grenzen der Stücke hinweg.
type squashCursor struct {
	f    *SquashFS
	rest []byte
	next int64
}

// cursor zeigt auf eine Stelle einer Tabelle: obere Bits das Stück, untere 16 Bit die Stelle darin.
func (f *SquashFS) cursor(table int64, ref uint64) (*squashCursor, error) {
	m, err := f.metaBlock(table + int64(ref>>16))
	if err != nil {
		return nil, err
	}
	at := int(ref & 0xFFFF)
	if at > len(m.data) {
		return nil, errSquash
	}
	return &squashCursor{f, m.data[at:], m.next}, nil
}

func (c *squashCursor) read(n int) ([]byte, error) {
	out := make([]byte, 0, n)
	for len(out) < n {
		if len(c.rest) == 0 {
			m, err := c.f.metaBlock(c.next)
			if err != nil {
				return nil, err
			}
			if len(m.data) == 0 {
				return nil, errSquash
			}
			c.rest, c.next = m.data, m.next
		}
		k := n - len(out)
		if k > len(c.rest) {
			k = len(c.rest)
		}
		out, c.rest = append(out, c.rest[:k]...), c.rest[k:]
	}
	return out, nil
}

func init() {
	extraOpeners["squashfs"] = func(r ReaderAt, off int64) (Lister, error) { return OpenSquashFS(r, off) }
}
