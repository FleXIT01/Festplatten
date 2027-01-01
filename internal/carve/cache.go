package carve

import (
	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/mem"
)

// cacheReader puffert Lesezugriffe der Format-Parser, der Bildprüfung und des
// Herausschreibens. Ohne ihn ging jeder Zugriff einzeln ans Laufwerk – an
// Laufwerken ohne Zwischenspeicher (O_DIRECT, Windows-Rohzugriff) je mehrere
// Millisekunden: Eine MP3-Datei kostete so rund 10 000 Zugriffe zu 4 Byte, und
// jede gefundene Datei wurde zweimal gelesen (Längenbestimmung, Herausschreiben).
//
// Gelesen wird in Fenstern zu win Bytes, mehrere fehlende Fenster am Stück in
// einem Zugriff. Der gerade durchsuchte 16-MiB-Block dient zusätzlich als
// Fenster (setChunk). Schlägt das Laden fehl (Lesefehler), wird genau wie früher
// direkt und ungepuffert gelesen – die Ergebnisse bleiben in jedem Fall dieselben.
type cacheReader struct {
	src   disk.Device
	ar    Reader // ungepufferter Weg (wie bisher)
	size  int64
	slots map[int64]*cacheSlot
	max   int // so viele Fenster höchstens
	tick  uint64
	tmp   []byte // ausgerichteter Puffer für das Laden mehrerer Fenster

	chunkBase int64
	chunk     []byte
	ahead     func(pos int64) []byte // vorausgelesene Blöcke (nil: keine)

	loads, hits int64 // für Tests
}

type cacheSlot struct {
	b    []byte
	used uint64
}

const (
	cacheWin   = 256 << 10 // Fenstergröße
	cacheSlots = 128       // 32 MiB
	cacheRun   = 16        // höchstens so viele Fenster je Zugriff (4 MiB)
)

func newCacheReader(src disk.Device) *cacheReader {
	return &cacheReader{src: src, ar: disk.NewAlignedReader(src), size: src.Size(), slots: map[int64]*cacheSlot{}, max: mem.Fit(cacheSlots, 2*cacheRun, 8*cacheWin)}
}

// setChunk meldet den vollständig gelesenen Suchblock (nil: keiner).
func (c *cacheReader) setChunk(base int64, b []byte) { c.chunkBase, c.chunk = base, b }

func (c *cacheReader) ReadAt(p []byte, off int64) (int, error) {
	// Randfälle (Ende des Laufwerks, ungültige Offsets) unverändert behandeln.
	if len(p) == 0 || off < 0 || off+int64(len(p)) > c.size {
		return c.ar.ReadAt(p, off)
	}
	done := 0
	for done < len(p) {
		pos := off + int64(done)
		seg := c.lookup(pos)
		if seg == nil {
			if !c.load(pos, off+int64(len(p))) {
				return c.ar.ReadAt(p, off)
			}
			seg = c.lookup(pos)
		} else {
			c.hits++
		}
		done += copy(p[done:], seg)
	}
	return len(p), nil
}

// block liefert die Daten ab pos aus dem aktuellen oder einem vorausgelesenen Suchblock (nil: nicht vorhanden).
func (c *cacheReader) block(pos int64) []byte {
	if c.chunk != nil && pos >= c.chunkBase && pos < c.chunkBase+int64(len(c.chunk)) {
		return c.chunk[pos-c.chunkBase:]
	}
	if c.ahead != nil && pos >= c.chunkBase {
		return c.ahead(pos)
	}
	return nil
}

// lookup liefert die gepufferten Daten ab pos (nil: nicht vorhanden).
func (c *cacheReader) lookup(pos int64) []byte {
	if b := c.block(pos); b != nil {
		return b
	}
	w := pos / cacheWin
	if s := c.slots[w]; s != nil {
		c.tick++
		s.used = c.tick
		return s.b[pos-w*cacheWin:]
	}
	return nil
}

// load liest die fehlenden Fenster ab pos bis höchstens end (bzw. cacheRun
// Fenster) in einem Zugriff.
func (c *cacheReader) load(pos, end int64) bool {
	w0 := pos / cacheWin
	n := int64(1)
	for n < cacheRun && (w0+n)*cacheWin < end && c.slots[w0+n] == nil {
		n++
	}
	start := w0 * cacheWin
	l := n * cacheWin
	if start+l > c.size {
		l = c.size - start
	}
	if c.tmp == nil {
		c.tmp = disk.AlignedBuf(cacheRun * cacheWin)
	}
	if disk.ReadFull(c.src, c.tmp[:l], start) != nil {
		return false
	}
	c.loads++
	for i := int64(0); i*cacheWin < l; i++ {
		e := (i + 1) * cacheWin
		if e > l {
			e = l
		}
		s := c.slot(w0 + i)
		s.b = append(s.b[:0], c.tmp[i*cacheWin:e]...)
	}
	return true
}

// slot liefert einen (neuen oder den am längsten unbenutzten) Platz für Fenster w.
func (c *cacheReader) slot(w int64) *cacheSlot {
	c.tick++
	if s := c.slots[w]; s != nil {
		s.used = c.tick
		return s
	}
	var s *cacheSlot
	if n := len(c.slots); n >= c.max || n > cacheRun && mem.Low() {
		var ow int64
		for k, v := range c.slots {
			if s == nil || v.used < s.used {
				s, ow = v, k
			}
		}
		delete(c.slots, ow)
	} else {
		s = &cacheSlot{b: make([]byte, 0, cacheWin)}
	}
	s.used = c.tick
	c.slots[w] = s
	return s
}
