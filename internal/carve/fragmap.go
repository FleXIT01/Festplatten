package carve

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
	"os"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/flexit01/festplatten/internal/atomicfile"
	"github.com/flexit01/festplatten/internal/ordered"
)

// Zusammensetzen zerstückelter Dateien – gemeinsame Bausteine.
//
// Ein Dateisystem legt eine Datei in Clustern ab. Ist kein ausreichend großer freier Bereich
// da, landet sie in mehreren Bruchstücken (Fragmenten). Jedes Bruchstück beginnt an einer
// Clustergrenze; Clustergrößen sind Vielfache von 4 KiB (FAT32/exFAT/NTFS/ext4 bei
// üblichen Größen). Daraus folgt: Eine Bruchstückgrenze liegt in der Datei bei einem
// Vielfachen von fragBlock, und auf dem Datenträger bei Dateianfang + Vielfaches von fragBlock.
//
// Die Formate selbst liefern die Prüfung: MP4 kennt Lage und Größe jedes Bildes, ZIP die
// Prüfsumme jedes Eintrags, JPEG die genaue Zahl der Bildblöcke. Eine Zusammensetzung gilt
// nur, wenn diese Prüfungen sie bestätigen.

// fragBlock ist die angenommene kleinste Clustergröße.
const fragBlock = 4096

// extent ordnet einen Abschnitt der Datei einer Stelle auf dem Datenträger zu.
type extent struct {
	File int64 `json:"file"`
	Disk int64 `json:"disk"`
	Len  int64 `json:"len"`
}

// fragMap ist die Zuordnung Datei → Datenträger; der letzte Abschnitt reicht bis zum Dateiende.
type fragMap struct {
	ext  []extent
	size int64
}

func newFragMap(disk0, size int64) *fragMap {
	return &fragMap{ext: []extent{{0, disk0, size}}, size: size}
}

func (m *fragMap) clone() *fragMap {
	return &fragMap{ext: append([]extent(nil), m.ext...), size: m.size}
}

// cut lässt ab Dateioffset b ein neues Bruchstück bei disk beginnen (alles danach verworfen).
func (m *fragMap) cut(b, disk int64) {
	i := sort.Search(len(m.ext), func(i int) bool { return m.ext[i].File+m.ext[i].Len > b })
	if i == len(m.ext) {
		i = len(m.ext) - 1
	}
	if m.ext[i].File >= b {
		m.ext = m.ext[:i]
	} else {
		m.ext[i].Len = b - m.ext[i].File
		m.ext = m.ext[:i+1]
	}
	m.ext = append(m.ext, extent{b, disk, m.size - b})
}

// disk liefert die Datenträgerposition zu einem Dateioffset.
func (m *fragMap) disk(off int64) int64 {
	i := sort.Search(len(m.ext), func(i int) bool { return m.ext[i].File+m.ext[i].Len > off })
	if i == len(m.ext) {
		i = len(m.ext) - 1
	}
	return m.ext[i].Disk + off - m.ext[i].File
}

// used meldet, ob Datenträgerposition x schon von der Datei vor Dateioffset b belegt ist: Ein
// Cluster gehört nie zweimal zur selben Datei.
func (m *fragMap) used(x, b int64) bool {
	for _, e := range m.ext {
		if e.File >= b {
			break
		}
		end := e.File + e.Len
		if end > b {
			end = b
		}
		if x >= e.Disk && x < e.Disk+end-e.File {
			return true
		}
	}
	return false
}

// onDev behält nur Grenzen b, vor denen die Datei noch auf dem Datenträger liegt: Ein
// Bruchstück endet spätestens am Datenträgerende (die Fortsetzung liegt dann weiter vorne).
func (m *fragMap) onDev(bs []int64, devSize int64) []int64 {
	out := bs[:0]
	for _, b := range bs {
		if b <= 0 || m.disk(b-1) < devSize {
			out = append(out, b)
		}
	}
	return out
}

// denseBlock meldet, ob der Block bei at wie Mediendaten aussehen kann (Entropie über 6 Bit
// je Byte): Video- und Tondaten ja, Leeres, Text, Tabellen nein.
func denseBlock(src Reader, at int64) bool {
	b := rd(src, at, fragBlock)
	if len(b) < fragBlock {
		return false
	}
	return entropy(b) > 6
}

// emptyOrText meldet überwiegend Nullbytes (> 50 %) oder Text (> 90 % druckbares ASCII):
// so sehen komprimierte Daten nie aus, auch nicht die eines einfachen Bildes.
func emptyOrText(b []byte) bool {
	zero, text := 0, 0
	for _, c := range b {
		switch {
		case c == 0:
			zero++
		case c >= 0x20 && c < 0x7F, c == '\n', c == '\r', c == '\t':
			text++
		}
	}
	return zero*2 > len(b) || text*10 > len(b)*9
}

// entropy ist die Shannon-Entropie in Bit je Byte.
func entropy(b []byte) float64 {
	var h [256]int
	for _, c := range b {
		h[c]++
	}
	e, n := 0.0, float64(len(b))
	for _, c := range h {
		if c > 0 {
			p := float64(c) / n
			e -= p * math.Log2(p)
		}
	}
	return e
}

// fragReader liest die zusammengesetzte Datei.
type fragReader struct {
	src Reader
	m   *fragMap
}

func (f *fragReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= f.m.size {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && off+int64(n) < f.m.size {
		pos := off + int64(n)
		i := sort.Search(len(f.m.ext), func(i int) bool { return f.m.ext[i].File+f.m.ext[i].Len > pos })
		if i == len(f.m.ext) {
			break
		}
		e := f.m.ext[i]
		k := e.File + e.Len - pos
		if r := int64(len(p) - n); k > r {
			k = r
		}
		got, err := f.src.ReadAt(p[n:n+int(k)], e.Disk+pos-e.File)
		n += got
		if err != nil && got < int(k) {
			return n, err
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// window liest sequentiell mit Puffer über einen Reader (für Prüfungen in Dateireihenfolge).
type window struct {
	r    Reader
	size int64
	base int64
	buf  []byte
}

func newWindow(r Reader, size int64) *window { return &window{r: r, size: size, base: -1} }

// at liefert n Bytes ab off (kürzer am Ende); gültig bis zum nächsten Aufruf.
func (w *window) at(off int64, n int) []byte {
	if off < 0 || off >= w.size || n <= 0 {
		return nil
	}
	if off+int64(n) > w.size {
		n = int(w.size - off)
	}
	if w.base < 0 || off < w.base || off+int64(n) > w.base+int64(len(w.buf)) {
		sz := 1 << 20
		if n > sz {
			sz = n
		}
		if off+int64(sz) > w.size {
			sz = int(w.size - off)
		}
		if cap(w.buf) < sz {
			w.buf = make([]byte, sz)
		}
		w.buf = w.buf[:sz]
		k, _ := w.r.ReadAt(w.buf, off)
		w.buf, w.base = w.buf[:k], off
		if k < n {
			return w.buf[:k]
		}
	}
	return w.buf[off-w.base : off-w.base+int64(n)]
}

// writeFragFile schreibt die zusammengesetzte Datei und liefert die SHA-256.
func writeFragFile(src Reader, m *fragMap, path string) (string, error) {
	h := sha256.New()
	err := atomicfile.StreamFest(path, 0o666, func(f *os.File) error {
		_, err := io.Copy(io.MultiWriter(f, h), io.NewSectionReader(&fragReader{src, m}, 0, m.size))
		return err
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sameMod liefert die kleinste Position ≥ from mit p ≡ ref (mod fragBlock).
func sameMod(from, ref int64) int64 {
	d := (ref - from) % fragBlock
	if d < 0 {
		d += fragBlock
	}
	return from + d
}

// fragDisk sucht Bruchstücke in einem Fenster des Datenträgers: fn bekommt jeden in Frage
// kommenden Beginn x (x ≡ ref mod fragBlock) in [from, to) und darf mit at() lesen. Gelesen
// wird blockweise; Lesezugriffe über den Block hinaus gehen direkt an src. Liefert fn true,
// endet die Suche.
func fragDisk(src Reader, devSize, from, to, ref int64, stop func() bool, fn func(x int64, at func(off int64, n int) []byte) bool) bool {
	if from < 0 {
		from = 0
	}
	if to > devSize {
		to = devSize
	}
	const chunk = 8 << 20
	const over = 256 << 10
	buf := make([]byte, chunk+over)
	var base int64
	var b []byte
	at := func(off int64, n int) []byte {
		if off >= base && off+int64(n) <= base+int64(len(b)) {
			return b[off-base : off-base+int64(n)]
		}
		return rd(src, off, n)
	}
	for c := from; c < to; c += chunk {
		if stop != nil && stop() {
			return false
		}
		n := int64(len(buf))
		if c+n > devSize {
			n = devSize - c
		}
		k, _ := src.ReadAt(buf[:n], c)
		base, b = c, buf[:k]
		end := c + chunk
		if end > to {
			end = to
		}
		for x := sameMod(c, ref); x < end; x += fragBlock {
			if fn(x, at) {
				return true
			}
		}
	}
	return false
}

// fragDiskAll ist fragDisk über den ganzen Bereich auf allen Kernen: work rechnet gleichzeitig, take bekommt die
// Ergebnisse in der Reihenfolge der Stellen.
func fragDiskAll[T any](src Reader, devSize, from, to, ref int64, stop func() bool, work func(x int64, at func(off int64, n int) []byte) T, take func(T)) {
	src = &lockedReader{r: src}
	const chunk, over = 8 << 20, 256 << 10
	buf := make([]byte, chunk+over)
	if from < 0 {
		from = 0
	}
	if to > devSize {
		to = devSize
	}
	for c := from; c < to; c += chunk {
		if stop != nil && stop() {
			return
		}
		b := buf
		if c+int64(len(b)) > devSize {
			b = b[:devSize-c]
		}
		k, _ := src.ReadAt(b, c)
		b = b[:k]
		at := func(off int64, n int) []byte {
			if off >= c && off+int64(n) <= c+int64(len(b)) {
				return b[off-c : off-c+int64(n)]
			}
			return rd(src, off, n)
		}
		end := c + chunk
		if end > to {
			end = to
		}
		first := sameMod(c, ref)
		if first >= end {
			continue
		}
		res := make([]T, (end-first+fragBlock-1)/fragBlock)
		var next atomic.Int64
		var wg sync.WaitGroup
		for w := ordered.Workers(); w > 0; w-- {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := next.Add(1) - 1; i < int64(len(res)); i = next.Add(1) - 1 {
					res[i] = work(first+i*fragBlock, at)
				}
			}()
		}
		wg.Wait()
		for _, r := range res {
			take(r)
		}
	}
}

// lockedReader: Quellen mit eigenem Puffer vertragen nur einen Leser zur selben Zeit.
type lockedReader struct {
	mu sync.Mutex
	r  Reader
}

func (l *lockedReader) ReadAt(p []byte, off int64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.r.ReadAt(p, off)
}
