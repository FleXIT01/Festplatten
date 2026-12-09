// Package imaging klont Laufwerke 1:1, erstellt (komprimierte) Images,
// stellt sie wieder her und verifiziert per SHA-256.
package imaging

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/ui"
	"github.com/flexit01/festplatten/internal/xz"
	"github.com/flexit01/festplatten/internal/zstd"
)

// Meta wird neben jedem Image als .json gespeichert.
type Meta struct {
	Tool       string    `json:"tool"`
	Created    time.Time `json:"created"`
	Source     string    `json:"source"`
	Model      string    `json:"model,omitempty"`
	Serial     string    `json:"serial,omitempty"`
	Size       int64     `json:"size"`
	SectorSize int       `json:"sector_size"`
	SHA256     string    `json:"sha256"`
	Compressed bool      `json:"compressed"`
	Encrypted  bool      `json:"encrypted,omitempty"` // LUKS2-Container; SHA-256 gilt für den entschlüsselten Inhalt
	ReadErrors int64     `json:"read_errors"`
}

// Options steuern Kopiervorgänge.
type Options struct {
	BlockSize  int
	Compress   bool
	Level      int
	Sparse     bool // Null-Blöcke im Image-Ziel nicht schreiben
	Verify     bool
	SkipErrors bool // Lesefehler mit Nullen füllen statt abzubrechen
	Size       int64
	Progress   *ui.Progress
	Stop       *int32
	// Unused: freie Bereiche der Dateisysteme (absolut, sortiert, zusammengefasst) – werden nicht
	// gelesen; im Ziel bleiben sie frei (Image: Nullen, Laufwerk: alter Inhalt). Prüfsumme und
	// Verifikation werten sie als Nullen.
	Unused [][2]int64
	// ZeroFill: freie Bereiche trotzdem als Nullen schreiben – für Ziele, deren ungeschriebene
	// Bereiche keine Nullen liefern (verschlüsselte Container)
	ZeroFill bool
}

// covered meldet, ob [off, off+n) vollständig in einem freien Bereich liegt.
func covered(rs [][2]int64, off, n int64) bool {
	i := sort.Search(len(rs), func(i int) bool { return rs[i][0]+rs[i][1] > off })
	return i < len(rs) && rs[i][0] <= off && off+n <= rs[i][0]+rs[i][1]
}

// Result eines Kopiervorgangs.
type Result struct {
	Bytes      int64         `json:"bytes"`
	SHA256     string        `json:"sha256"`
	Verified   bool          `json:"verified"`
	VerifyHash string        `json:"verify_sha256,omitempty"`
	ReadErrors int64         `json:"read_errors"`
	Skipped    int64         `json:"skipped_free_bytes,omitempty"`
	Elapsed    time.Duration `json:"elapsed"`
}

func isZero(b []byte) bool {
	for len(b) >= 8 {
		if b[0]|b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] != 0 {
			return false
		}
		b = b[8:]
	}
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func stopped(p *int32) bool { return p != nil && atomic.LoadInt32(p) != 0 }

// readBlock liest; bei Fehlern sektorweise mit Nullfüllung (falls erlaubt).
func readBlock(src disk.Device, b []byte, off int64, skip bool, errs *int64) error {
	err := disk.ReadFull(src, b, off)
	if err == nil || !skip {
		return err
	}
	ss := src.SectorSize()
	for s := 0; s < len(b); s += ss {
		e := s + ss
		if e > len(b) {
			e = len(b)
		}
		if disk.ReadFull(src, b[s:e], off+int64(s)) != nil {
			for i := s; i < e; i++ {
				b[i] = 0
			}
			*errs++
		}
	}
	return nil
}

// Clone kopiert src → dst (Gerät oder Image-Datei, roh).
func Clone(src, dst disk.Device, o Options) (*Result, error) {
	if o.BlockSize <= 0 {
		o.BlockSize = 4 << 20
	}
	size := src.Size()
	if o.Size > 0 && o.Size < size {
		size = o.Size
	}
	if dst.IsFile() {
		if err := disk.Grow(dst, size); err != nil {
			return nil, err
		}
	} else if dst.Size() < size {
		return nil, fmt.Errorf("Ziel %s (%s) ist kleiner als die Quelle (%s) – mit --size begrenzen oder größeres Ziel wählen",
			dst.Path(), ui.SI(dst.Size()), ui.SI(size))
	}
	t0 := time.Now()
	res := &Result{}
	h := sha256.New()
	// Doppelpufferung: Lesen und Schreiben überlappen
	type blk struct {
		off  int64
		b    []byte
		err  error
		skip bool // freier Bereich: nicht gelesen, nicht geschrieben
	}
	free := make(chan []byte, 3)
	for i := 0; i < 3; i++ {
		free <- disk.AlignedBuf(o.BlockSize)
	}
	ch := make(chan blk, 3)
	var errs int64
	go func() {
		defer close(ch)
		for off := int64(0); off < size; {
			if stopped(o.Stop) {
				ch <- blk{err: fmt.Errorf("abgebrochen")}
				return
			}
			n := int64(o.BlockSize)
			if size-off < n {
				n = size - off
			}
			b := (<-free)[:n]
			if covered(o.Unused, off, n) {
				for i := range b {
					b[i] = 0
				}
				ch <- blk{off: off, b: b, skip: true}
				off += n
				continue
			}
			if err := readBlock(src, b, off, o.SkipErrors, &errs); err != nil {
				ch <- blk{err: fmt.Errorf("Lesefehler bei %d: %v (Tipp: 'fpt rescue' für defekte Laufwerke oder --skip-errors)", off, err)}
				return
			}
			ch <- blk{off: off, b: b}
			off += n
		}
	}()
	// Hashen läuft in einem eigenen Strang parallel zum Schreiben desselben Blocks
	// (vorher nacheinander). Die Blöcke kommen streng der Reihe nach an, daher ist
	// die Prüfsumme dieselbe; der Puffer wird erst frei, wenn beides fertig ist.
	hashIn := make(chan []byte)
	hashed := make(chan struct{}, 1)
	defer close(hashIn)
	go func() {
		for b := range hashIn {
			h.Write(b)
			hashed <- struct{}{}
		}
	}()
	for k := range ch {
		if k.err != nil {
			return nil, k.err
		}
		hashIn <- k.b
		if k.skip && !o.ZeroFill {
			res.Skipped += int64(len(k.b))
		} else if k.skip {
			res.Skipped += int64(len(k.b))
			if _, err := dst.WriteAt(k.b, k.off); err != nil {
				return nil, fmt.Errorf("Schreibfehler bei %d: %v", k.off, err)
			}
		} else if !(o.Sparse && dst.IsFile() && isZero(k.b)) {
			if _, err := dst.WriteAt(k.b, k.off); err != nil {
				return nil, fmt.Errorf("Schreibfehler bei %d: %v", k.off, err)
			}
		}
		<-hashed // Hash dieses Blocks fertig – erst dann darf der Puffer wiederverwendet werden
		res.Bytes += int64(len(k.b))
		if o.Progress != nil {
			o.Progress.Set(res.Bytes)
		}
		free <- k.b[:cap(k.b)]
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.ReadErrors = errs
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	if o.Verify {
		if err := disk.FlushCache(dst); err != nil {
			return res, fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
		}
		if o.Progress != nil {
			o.Progress.Reset("Verifikation", size)
		}
		vh, err := hashDevice(dst, size, o.BlockSize, o.Progress, o.Unused)
		if err != nil {
			return res, fmt.Errorf("Verifikation: %v", err)
		}
		res.VerifyHash = vh
		res.Verified = vh == res.SHA256
		if !res.Verified {
			return res, fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN: Quelle %s ≠ Ziel %s", res.SHA256, vh)
		}
	}
	res.Elapsed = time.Since(t0)
	return res, nil
}

// HashDevice berechnet SHA-256 über die ersten size Bytes.
func HashDevice(d disk.Device, size int64, bs int, p *ui.Progress) (string, error) {
	return hashDevice(d, size, bs, p, nil)
}

// hashDevice wie HashDevice; Blöcke ganz in freien Bereichen zählen als Nullen.
// Lesen und Hashen überlappen (ein Lese-Strang, Doppelpufferung); die Blöcke
// werden streng der Reihe nach gehasht, das Ergebnis ist dasselbe.
func hashDevice(d disk.Device, size int64, bs int, p *ui.Progress, unused [][2]int64) (string, error) {
	if bs <= 0 {
		bs = 4 << 20
	}
	type blk struct {
		b   []byte
		err error
	}
	free := make(chan []byte, 3)
	for i := 0; i < 3; i++ {
		free <- disk.AlignedBuf(bs)
	}
	ch := make(chan blk, 3)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(ch)
		for off := int64(0); off < size; {
			n := int64(bs)
			if size-off < n {
				n = size - off
			}
			var b []byte
			select {
			case b = <-free:
			case <-stop:
				return
			}
			b = b[:n]
			if covered(unused, off, n) {
				for i := range b {
					b[i] = 0
				}
			} else if err := disk.ReadFull(d, b, off); err != nil {
				select {
				case ch <- blk{err: err}:
				case <-stop:
				}
				return
			}
			select {
			case ch <- blk{b: b}:
			case <-stop:
				return
			}
			off += n
		}
	}()
	h := sha256.New()
	var done int64
	for k := range ch {
		if k.err != nil {
			return "", k.err
		}
		h.Write(k.b)
		done += int64(len(k.b))
		if p != nil {
			p.Set(done)
		}
		free <- k.b[:cap(k.b)]
	}
	if p != nil {
		p.Finish()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---------- komprimierte Images (parallel, gzip-Multi-Member) ----------

// CreateImage schreibt src als (komprimiertes) Image nach path. Geschrieben wird in eine Zwischendatei
// neben dem Ziel; erst wenn alles (samt Verifikation) geklappt hat, ersetzt sie das Ziel. Eine vorhandene
// Datei gleichen Namens – oder die Quelle selbst – wird so nie vorzeitig gekürzt.
func CreateImage(src disk.Device, path string, o Options, meta *Meta) (*Result, error) {
	if st, err := os.Stat(path); err == nil && !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s ist keine normale Datei – Images werden nur als Datei angelegt", path)
	}
	if ss, err := os.Stat(src.Path()); err == nil {
		if ds, err := os.Stat(path); err == nil && os.SameFile(ss, ds) {
			return nil, fmt.Errorf("Quelle und Ziel sind dieselbe Datei")
		}
	}
	tmp := path + ".fpt-neu"
	_ = os.Remove(tmp)
	res, err := createImageTo(src, tmp, o)
	if err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return res, err
	}
	if meta != nil {
		meta.SHA256, meta.ReadErrors, meta.Size, meta.Compressed = res.SHA256, res.ReadErrors, res.Bytes, o.Compress
		writeMeta(path, meta)
	}
	return res, nil
}

func createImageTo(src disk.Device, path string, o Options) (*Result, error) {
	if !o.Compress {
		dst, err := disk.Open(path, disk.OpenOptions{Write: true, Create: true})
		if err != nil {
			return nil, err
		}
		o.Sparse = true
		res, err := Clone(src, dst, o)
		if cerr := dst.Close(); err == nil && cerr != nil {
			err = cerr
		}
		return res, err
	}
	if o.BlockSize <= 0 {
		o.BlockSize = 4 << 20
	}
	if o.Level == 0 {
		o.Level = gzip.DefaultCompression
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	bw := bufio.NewWriterSize(f, 4<<20)
	size := src.Size()
	if o.Size > 0 && o.Size < size {
		size = o.Size
	}
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	type job struct {
		idx int64
		raw []byte
		out chan []byte
	}
	jobs := make(chan job, workers*2)
	order := make(chan chan []byte, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf bytes.Buffer
			for j := range jobs {
				buf.Reset()
				zw, _ := gzip.NewWriterLevel(&buf, o.Level)
				zw.Write(j.raw)
				zw.Close()
				out := make([]byte, buf.Len())
				copy(out, buf.Bytes())
				j.out <- out
			}
		}()
	}
	h := sha256.New()
	var errs, skipped int64
	var readErr error
	go func() {
		defer close(order)
		defer close(jobs)
		for off := int64(0); off < size; {
			if stopped(o.Stop) {
				readErr = fmt.Errorf("abgebrochen")
				return
			}
			n := int64(o.BlockSize)
			if size-off < n {
				n = size - off
			}
			b := disk.AlignedBuf(int(n))
			if covered(o.Unused, off, n) {
				skipped += n // freier Bereich: Nullen statt Lesen
			} else if err := readBlock(src, b, off, o.SkipErrors, &errs); err != nil {
				readErr = fmt.Errorf("Lesefehler bei %d: %v", off, err)
				return
			}
			h.Write(b)
			out := make(chan []byte, 1)
			order <- out
			jobs <- job{idx: off, raw: b, out: out}
			off += n
		}
	}()
	t0 := time.Now()
	res := &Result{}
	var written int64
	for out := range order {
		z := <-out
		if _, err := bw.Write(z); err != nil {
			return nil, err
		}
		written += int64(o.BlockSize)
		if written > size {
			written = size
		}
		if o.Progress != nil {
			o.Progress.Set(written)
			o.Progress.SetExtra(fmt.Sprintf(" | Image %s", ui.SI(fileSize(f)+int64(bw.Buffered()))))
		}
	}
	wg.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if err := bw.Flush(); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res.Bytes = size
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	res.ReadErrors = errs
	res.Skipped = skipped
	res.Elapsed = time.Since(t0)
	if o.Verify {
		if o.Progress != nil {
			o.Progress.Reset("Image-Verifikation", size)
		}
		vh, n, err := HashImage(path, o.Progress)
		if err != nil {
			return res, err
		}
		res.VerifyHash, res.Verified = vh, vh == res.SHA256 && n == size
		if !res.Verified {
			return res, fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN")
		}
	}
	return res, nil
}

func fileSize(f *os.File) int64 {
	st, err := f.Stat()
	if err != nil {
		return 0
	}
	return st.Size()
}

// WriteMeta speichert die Metadaten neben dem Image (DATEI.json).
func WriteMeta(path string, m *Meta) { writeMeta(path, m) }

func writeMeta(path string, m *Meta) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.WriteFile(path+".json", b, 0o644)
}

// ReadMeta lädt Metadaten eines Images.
func ReadMeta(path string) *Meta {
	b, err := os.ReadFile(path + ".json")
	if err != nil {
		return nil
	}
	var m Meta
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

// OpenImageStream öffnet ein Image als Datenstrom (gzip, xz, zstd und bzip2 werden am
// Inhalt erkannt und beim Lesen entpackt – auch Abbilder größer als der Arbeitsspeicher).
func OpenImageStream(path string) (io.ReadCloser, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	r, kind, err := Decompress(f)
	if err != nil {
		f.Close()
		return nil, kind != "", err
	}
	return r, kind != "", nil
}

// Decompress erkennt die Kompression am Anfang von src (gzip, xz, zstd, bzip2) und liefert
// den entpackten Strom; kind ist dann "gz", "xz", "zst" bzw. "bz2", sonst leer (Daten
// unverändert). Close schließt auch src, falls es ein io.Closer ist.
func Decompress(src io.Reader) (io.ReadCloser, string, error) {
	br := bufio.NewReaderSize(src, 4<<20)
	magic, _ := br.Peek(6)
	closeSrc := func() error {
		if c, ok := src.(io.Closer); ok {
			return c.Close()
		}
		return nil
	}
	type rc struct {
		io.Reader
		io.Closer
	}
	switch kind := CompressionKind(magic); kind {
	case "gz":
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, kind, err
		}
		zr.Multistream(true)
		return rc{zr, closerFunc(closeSrc)}, kind, nil
	case "xz":
		xr := xz.NewReader(br)
		return rc{xr, closerFunc(func() error { xr.Close(); return closeSrc() })}, kind, nil
	case "zst":
		zr := zstd.NewReader(br)
		return rc{zr, closerFunc(func() error { zr.Close(); return closeSrc() })}, kind, nil
	case "bz2":
		return rc{bzip2.NewReader(br), closerFunc(closeSrc)}, kind, nil
	}
	return rc{br, closerFunc(closeSrc)}, "", nil
}

// CompressionKind ordnet die ersten Bytes einer Datei einer Kompression zu ("" = keine).
func CompressionKind(magic []byte) string {
	switch {
	case len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return "gz"
	case len(magic) >= 6 && bytes.Equal(magic[:6], []byte{0xFD, '7', 'z', 'X', 'Z', 0}):
		return "xz"
	case len(magic) >= 4 && bytes.Equal(magic[:4], []byte{0x28, 0xB5, 0x2F, 0xFD}):
		return "zst"
	case len(magic) >= 4 && magic[0] == 'B' && magic[1] == 'Z' && magic[2] == 'h' && magic[3] >= '1' && magic[3] <= '9':
		return "bz2"
	}
	return ""
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// UncompressedSize liefert die Größe des entpackten Inhalts, wenn sie ohne Entpacken sicher
// bekannt ist (unkomprimiert: Dateigröße; xz: aus dem Index). ok=false: unbekannt.
func UncompressedSize(path string) (int64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, false
	}
	var magic [6]byte
	n, _ := io.ReadFull(f, magic[:])
	switch CompressionKind(magic[:n]) {
	case "":
		return st.Size(), true
	case "xz":
		if sz, err := xz.Size(f, st.Size()); err == nil {
			return sz, true
		}
	}
	return 0, false
}

// HashImage hasht den (entpackten) Inhalt eines Images.
func HashImage(path string, p *ui.Progress) (string, int64, error) {
	r, _, err := OpenImageStream(path)
	if err != nil {
		return "", 0, err
	}
	defer r.Close()
	h := sha256.New()
	n, err := copyProgress(h, r, p)
	if p != nil {
		p.Finish()
	}
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func copyProgress(w io.Writer, r io.Reader, p *ui.Progress) (int64, error) {
	buf := make([]byte, 4<<20)
	var n int64
	for {
		k, err := io.ReadFull(r, buf)
		if k > 0 {
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
			if p != nil {
				p.Set(n)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}

// Restore schreibt ein Image auf ein Gerät/eine Datei.
func Restore(path string, dst disk.Device, o Options) (*Result, error) {
	r, _, err := OpenImageStream(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	size := int64(-1)
	if m := ReadMeta(path); m != nil {
		size = m.Size
	} else if sz, ok := UncompressedSize(path); ok {
		size = sz
	}
	if size > 0 && !dst.IsFile() && dst.Size() < size {
		return nil, fmt.Errorf("Ziel (%s) kleiner als Image (%s)", ui.SI(dst.Size()), ui.SI(size))
	}
	if size > 0 && dst.IsFile() {
		_ = disk.Grow(dst, size)
	}
	if o.BlockSize <= 0 {
		o.BlockSize = 4 << 20
	}
	if o.Progress != nil && size > 0 {
		o.Progress.Reset("Wiederherstellung", size)
	}
	t0 := time.Now()
	h := sha256.New()
	buf := disk.AlignedBuf(o.BlockSize)
	ss := dst.SectorSize()
	var off int64
	for {
		if stopped(o.Stop) {
			return nil, fmt.Errorf("abgebrochen")
		}
		k, rerr := io.ReadFull(r, buf)
		if k > 0 {
			h.Write(buf[:k])
			w := k
			if !dst.IsFile() && w%ss != 0 {
				w = (w + ss - 1) / ss * ss
				for i := k; i < w; i++ {
					buf[i] = 0
				}
			}
			if _, err := dst.WriteAt(buf[:w], off); err != nil {
				return nil, fmt.Errorf("Schreibfehler bei %d: %v", off, err)
			}
			off += int64(k)
			if o.Progress != nil {
				o.Progress.Set(off)
			}
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("Image lesen: %v", rerr)
		}
	}
	if err := dst.Sync(); err != nil {
		return nil, err
	}
	if o.Progress != nil {
		o.Progress.Finish()
	}
	res := &Result{Bytes: off, SHA256: hex.EncodeToString(h.Sum(nil)), Elapsed: time.Since(t0)}
	if m := ReadMeta(path); m != nil && m.SHA256 != "" && !strings.EqualFold(m.SHA256, res.SHA256) {
		return res, fmt.Errorf("Image beschädigt: Prüfsumme %s ≠ erwartet %s", res.SHA256, m.SHA256)
	}
	if o.Verify {
		if err := disk.FlushCache(dst); err != nil {
			return res, fmt.Errorf("Cache vor der Verifikation nicht geleert (%v) – die Verifikation wäre nicht aussagekräftig", err)
		}
		if o.Progress != nil {
			o.Progress.Reset("Verifikation", off)
		}
		vh, err := HashDevice(dst, off, o.BlockSize, o.Progress)
		if err != nil {
			return res, err
		}
		res.VerifyHash, res.Verified = vh, vh == res.SHA256
		if !res.Verified {
			return res, fmt.Errorf("VERIFIKATION FEHLGESCHLAGEN")
		}
	}
	return res, nil
}

var _ hash.Hash = sha256.New()
